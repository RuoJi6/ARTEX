package agent

// Kernel-confined re-implementations of norma's filesystem tools (Read, Write,
// Edit, MultiEdit, LS, Glob, Grep) used for sandbox / task workspaces.
//
// Why: the control plane runs these tools on the HOST view of a workspace that a
// sandbox container can write to. norma's versions call os.* on plain paths, so
// (a) Grep's directory walk follows a planted file symlink (`k -> /app/jwt.key`)
// and returns its content, and (b) Read/Write/Edit are racy — the sandbox can
// swap a checked directory for a symlink between ResolveConfined and the open.
// Every operation here goes through an os.Root opened on the workspace, so path
// resolution (including symlinks) can never leave it, regardless of timing.
//
// Output text and error messages intentionally mirror norma v0.4.3 so the model
// sees identical results; ripgrep is never used (it walks plain paths).

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	actool "github.com/Autumn-27/norma/tool"
)

const (
	confinedMaxLineLen      = 2000
	confinedReadOutputBonus = 1000
	confinedDefaultMaxOut   = 30000
)

var confinedSkipDirs = map[string]bool{".git": true, "node_modules": true, "vendor": true}

// confinedFS maps absolute host paths under the workspace to os.Root-relative paths.
type confinedFS struct {
	root      *os.Root
	rootReal  string
	rootClean string
}

func openConfinedFS(hostRoot string) (*confinedFS, error) {
	clean := filepath.Clean(hostRoot)
	real, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return nil, err
	}
	r, err := os.OpenRoot(real)
	if err != nil {
		return nil, err
	}
	return &confinedFS{root: r, rootReal: real, rootClean: clean}, nil
}

func (c *confinedFS) Close() { _ = c.root.Close() }

// rel converts an absolute host path into a root-relative path ("." for the root).
func (c *confinedFS) rel(p string) (string, error) {
	p = filepath.Clean(p)
	for _, base := range []string{c.rootReal, c.rootClean} {
		r, err := filepath.Rel(base, p)
		if err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)) {
			return r, nil
		}
	}
	return "", fmt.Errorf("path %q is outside the workspace", p)
}

func (c *confinedFS) call(name string, in json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
	switch name {
	case "Read":
		return c.read(in, tc)
	case "Write":
		return c.write(in)
	case "Edit":
		return c.edit(in)
	case "MultiEdit":
		return c.multiEdit(in)
	case "LS":
		return c.ls(in, tc)
	case "Glob":
		return c.glob(in, tc)
	case "Grep":
		return c.grep(in, tc)
	}
	return actool.Errorf("Error: unsupported confined tool " + name), nil
}

func workDir(tc *actool.ToolContext) string {
	if tc == nil {
		return ""
	}
	return tc.WorkingDir
}

func resolveAgainst(tc *actool.ToolContext, p string) string {
	if filepath.IsAbs(p) || workDir(tc) == "" {
		return p
	}
	return filepath.Join(workDir(tc), p)
}

func confinedMaxOut(tc *actool.ToolContext) int {
	if tc != nil && tc.MaxOutputChars > 0 {
		return tc.MaxOutputChars
	}
	return confinedDefaultMaxOut
}

func confinedIsBinary(data []byte) bool {
	n := len(data)
	if n > 8000 {
		n = 8000
	}
	for i := 0; i < n; i++ {
		if data[i] == 0 {
			return true
		}
	}
	return false
}

// readRegular reads rel only if it is a regular file (never blocks on a FIFO/device).
func (c *confinedFS) readRegular(rel string) ([]byte, error) {
	fi, err := c.root.Stat(rel)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	return c.root.ReadFile(rel)
}

func (c *confinedFS) read(input json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
	var in struct {
		FilePath string `json:"file_path"`
		Offset   int    `json:"offset"`
		Limit    int    `json:"limit"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return actool.Result{}, err
	}
	rel, err := c.rel(resolveAgainst(tc, in.FilePath))
	if err != nil {
		return actool.Errorf(fmt.Sprintf("Error reading %s: %v", in.FilePath, err)), nil
	}
	info, err := c.root.Stat(rel)
	if err != nil {
		return actool.Errorf(fmt.Sprintf("Error reading %s: %v", in.FilePath, err)), nil
	}
	if info.IsDir() {
		return actool.Errorf(fmt.Sprintf("Error: %s is a directory, not a file. Use LS or Glob to list its contents.", in.FilePath)), nil
	}
	data, err := c.readRegular(rel)
	if err != nil {
		return actool.Errorf(fmt.Sprintf("Error reading %s: %v", in.FilePath, err)), nil
	}
	if confinedIsBinary(data) {
		return actool.Text(fmt.Sprintf("[binary file %s not shown — %d bytes]", in.FilePath, len(data))), nil
	}
	lines := strings.Split(string(data), "\n")
	start := 0
	if in.Offset > 0 {
		start = in.Offset - 1
	}
	if start > len(lines) {
		start = len(lines)
	}
	limit := in.Limit
	if limit <= 0 {
		limit = 2000
	}
	end := start + limit
	if end > len(lines) {
		end = len(lines)
	}
	var b strings.Builder
	for i := start; i < end; i++ {
		line := lines[i]
		if len(line) > confinedMaxLineLen {
			line = line[:confinedMaxLineLen] + "… [line truncated]"
		}
		fmt.Fprintf(&b, "%6d\t%s\n", i+1, line)
	}
	if b.Len() == 0 {
		if len(data) == 0 {
			return actool.Text("(file is empty)"), nil
		}
		return actool.Text("(no lines in the requested range)"), nil
	}
	return actool.Text(confinedReadCapture(tc, b.String(), start)), nil
}

func confinedReadCapture(tc *actool.ToolContext, s string, start int) string {
	max := confinedMaxOut(tc) + confinedReadOutputBonus
	if len(s) <= max {
		return s
	}
	cut := strings.LastIndexByte(s[:max], '\n')
	head, headLines := s[:max], 0
	if cut >= 0 {
		head = s[:cut+1]
		headLines = strings.Count(head, "\n")
	}
	return head + fmt.Sprintf(
		"\n... [Read truncated to fit the output limit. Continue reading the file with Read offset=%d (and an optional limit), or narrow with Grep/`sed -n`.] ...",
		start+headLines+1)
}

func (c *confinedFS) write(input json.RawMessage) (actool.Result, error) {
	var in struct {
		FilePath string `json:"file_path"`
		Content  string `json:"content"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return actool.Result{}, err
	}
	rel, err := c.rel(in.FilePath)
	if err != nil {
		return actool.Errorf(fmt.Sprintf("Error writing %s: %v", in.FilePath, err)), nil
	}
	existed := false
	if info, err := c.root.Stat(rel); err == nil {
		if info.IsDir() {
			return actool.Errorf(fmt.Sprintf("Error: %s is an existing directory, not a file.", in.FilePath)), nil
		}
		if !info.Mode().IsRegular() {
			return actool.Errorf(fmt.Sprintf("Error writing %s: not a regular file", in.FilePath)), nil
		}
		existed = true
	}
	if dir := filepath.Dir(rel); dir != "." {
		if err := c.root.MkdirAll(dir, 0o755); err != nil {
			return actool.Errorf(fmt.Sprintf("Error creating directory: %v", err)), nil
		}
	}
	if err := c.root.WriteFile(rel, []byte(in.Content), 0o644); err != nil {
		return actool.Errorf(fmt.Sprintf("Error writing %s: %v", in.FilePath, err)), nil
	}
	verb := "Created"
	if existed {
		verb = "Overwrote"
	}
	return actool.Text(fmt.Sprintf("%s %s (%d bytes)", verb, in.FilePath, len(in.Content))), nil
}

func (c *confinedFS) edit(input json.RawMessage) (actool.Result, error) {
	var in struct {
		FilePath   string `json:"file_path"`
		OldString  string `json:"old_string"`
		NewString  string `json:"new_string"`
		ReplaceAll bool   `json:"replace_all"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return actool.Result{}, err
	}
	if in.OldString == in.NewString {
		return actool.Errorf("Error: old_string and new_string are identical"), nil
	}
	rel, err := c.rel(in.FilePath)
	if err != nil {
		return actool.Errorf(fmt.Sprintf("Error reading %s: %v", in.FilePath, err)), nil
	}
	data, err := c.readRegular(rel)
	if err != nil {
		return actool.Errorf(fmt.Sprintf("Error reading %s: %v", in.FilePath, err)), nil
	}
	content := string(data)
	count := strings.Count(content, in.OldString)
	if count == 0 {
		return actool.Errorf(fmt.Sprintf("Error: old_string not found in %s", in.FilePath)), nil
	}
	if count > 1 && !in.ReplaceAll {
		return actool.Errorf(fmt.Sprintf("Error: old_string is not unique in %s (%d matches); add context or set replace_all", in.FilePath, count)), nil
	}
	var updated string
	if in.ReplaceAll {
		updated = strings.ReplaceAll(content, in.OldString, in.NewString)
	} else {
		updated = strings.Replace(content, in.OldString, in.NewString, 1)
	}
	if err := c.root.WriteFile(rel, []byte(updated), 0o644); err != nil {
		return actool.Errorf(fmt.Sprintf("Error writing %s: %v", in.FilePath, err)), nil
	}
	return actool.Text(fmt.Sprintf("Edited %s (%d replacement(s))", in.FilePath, count)), nil
}

func (c *confinedFS) multiEdit(input json.RawMessage) (actool.Result, error) {
	var in struct {
		FilePath string `json:"file_path"`
		Edits    []struct {
			OldString  string `json:"old_string"`
			NewString  string `json:"new_string"`
			ReplaceAll bool   `json:"replace_all"`
		} `json:"edits"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return actool.Result{}, err
	}
	if len(in.Edits) == 0 {
		return actool.Errorf("Error: no edits provided"), nil
	}
	rel, err := c.rel(in.FilePath)
	if err != nil {
		return actool.Errorf(fmt.Sprintf("Error reading %s: %v", in.FilePath, err)), nil
	}
	data, err := c.readRegular(rel)
	if err != nil {
		return actool.Errorf(fmt.Sprintf("Error reading %s: %v", in.FilePath, err)), nil
	}
	content := string(data)
	total := 0
	for i, e := range in.Edits {
		if e.OldString == e.NewString {
			return actool.Errorf(fmt.Sprintf("Error in edit %d: old_string and new_string are identical", i+1)), nil
		}
		count := strings.Count(content, e.OldString)
		if count == 0 {
			return actool.Errorf(fmt.Sprintf("Error in edit %d: old_string not found", i+1)), nil
		}
		if count > 1 && !e.ReplaceAll {
			return actool.Errorf(fmt.Sprintf("Error in edit %d: old_string is not unique (%d matches); add context or set replace_all", i+1, count)), nil
		}
		if e.ReplaceAll {
			content = strings.ReplaceAll(content, e.OldString, e.NewString)
		} else {
			content = strings.Replace(content, e.OldString, e.NewString, 1)
		}
		total += count
	}
	if err := c.root.WriteFile(rel, []byte(content), 0o644); err != nil {
		return actool.Errorf(fmt.Sprintf("Error writing %s: %v", in.FilePath, err)), nil
	}
	return actool.Text(fmt.Sprintf("Applied %d edits to %s (%d replacement(s))", len(in.Edits), in.FilePath, total)), nil
}

func (c *confinedFS) ls(input json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
	var in struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return actool.Result{}, err
	}
	dir := workDir(tc)
	if in.Path != "" {
		dir = resolveAgainst(tc, in.Path)
	}
	rel, err := c.rel(dir)
	if err != nil {
		return actool.Errorf(fmt.Sprintf("Error listing %s: %v", in.Path, err)), nil
	}
	f, err := c.root.Open(rel)
	if err != nil {
		return actool.Errorf(fmt.Sprintf("Error listing %s: %v", in.Path, err)), nil
	}
	entries, err := f.ReadDir(-1)
	f.Close()
	if err != nil {
		return actool.Errorf(fmt.Sprintf("Error listing %s: %v", in.Path, err)), nil
	}
	if len(entries) == 0 {
		return actool.Text("(empty directory)"), nil
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir() != entries[j].IsDir() {
			return entries[i].IsDir()
		}
		return entries[i].Name() < entries[j].Name()
	})
	var b strings.Builder
	for _, e := range entries {
		if e.IsDir() {
			fmt.Fprintf(&b, "%s/\n", e.Name())
			continue
		}
		var size int64
		if info, err := e.Info(); err == nil {
			size = info.Size()
		}
		fmt.Fprintf(&b, "%s\t%d bytes\n", e.Name(), size)
	}
	return actool.Text(actool.Capture(tc, b.String())), nil
}

// fsPath converts a root-relative OS path to an io/fs path.
func fsPath(rel string) string {
	if rel == "." || rel == "" {
		return "."
	}
	return filepath.ToSlash(rel)
}

func (c *confinedFS) glob(input json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
	var in struct {
		Pattern string `json:"pattern"`
		Path    string `json:"path"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return actool.Result{}, err
	}
	searchHost := workDir(tc)
	if in.Path != "" {
		searchHost = resolveAgainst(tc, in.Path)
	}
	rel, err := c.rel(searchHost)
	if err != nil {
		return actool.Text("No files found"), nil
	}
	type match struct {
		path string
		mod  int64
	}
	var matches []match
	start := fsPath(rel)
	_ = fs.WalkDir(c.root.FS(), start, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if confinedSkipDirs[d.Name()] {
				return fs.SkipDir
			}
			return nil
		}
		sub := relUnder(start, p)
		if confinedMatchGlob(in.Pattern, sub) {
			var mod int64
			if info, e := d.Info(); e == nil {
				mod = info.ModTime().UnixNano()
			}
			matches = append(matches, match{filepath.Join(searchHost, filepath.FromSlash(sub)), mod})
		}
		return nil
	})
	sort.Slice(matches, func(i, j int) bool { return matches[i].mod > matches[j].mod })
	if len(matches) == 0 {
		return actool.Text("No files found"), nil
	}
	var b strings.Builder
	for _, m := range matches {
		b.WriteString(m.path)
		b.WriteByte('\n')
	}
	return actool.Text(actool.Capture(tc, b.String())), nil
}

// relUnder returns io/fs path p relative to io/fs dir start.
func relUnder(start, p string) string {
	if start == "." {
		return p
	}
	return strings.TrimPrefix(strings.TrimPrefix(p, start), "/")
}

func confinedMatchGlob(pattern, p string) bool {
	pattern = filepath.ToSlash(pattern)
	p = filepath.ToSlash(p)
	if !strings.Contains(pattern, "/") {
		if ok, _ := path.Match(pattern, path.Base(p)); ok {
			return true
		}
	}
	return confinedGlobSegments(strings.Split(pattern, "/"), strings.Split(p, "/"))
}

func confinedGlobSegments(pat, name []string) bool {
	if len(pat) == 0 {
		return len(name) == 0
	}
	if pat[0] == "**" {
		for i := 0; i <= len(name); i++ {
			if confinedGlobSegments(pat[1:], name[i:]) {
				return true
			}
		}
		return false
	}
	if len(name) == 0 {
		return false
	}
	if ok, _ := path.Match(pat[0], name[0]); !ok {
		return false
	}
	return confinedGlobSegments(pat[1:], name[1:])
}

var confinedRgFileTypes = map[string][]string{
	"go": {"*.go"}, "py": {"*.py", "*.pyi"}, "python": {"*.py", "*.pyi"},
	"js": {"*.js", "*.jsx", "*.mjs", "*.cjs", "*.vue"}, "ts": {"*.ts", "*.tsx", "*.mts", "*.cts"},
	"rust": {"*.rs"}, "java": {"*.java"}, "kotlin": {"*.kt", "*.kts"}, "c": {"*.c", "*.h"},
	"cpp": {"*.cpp", "*.cc", "*.cxx", "*.hpp", "*.hh", "*.hxx", "*.h"}, "cs": {"*.cs"},
	"rb": {"*.rb"}, "ruby": {"*.rb"}, "php": {"*.php"}, "swift": {"*.swift"},
	"sh": {"*.sh", "*.bash", "*.zsh"}, "html": {"*.html", "*.htm"},
	"css": {"*.css", "*.scss", "*.sass", "*.less"}, "json": {"*.json"},
	"yaml": {"*.yaml", "*.yml"}, "toml": {"*.toml"}, "xml": {"*.xml"},
	"md": {"*.md", "*.markdown"}, "markdown": {"*.md", "*.markdown"}, "sql": {"*.sql"}, "proto": {"*.proto"},
}

func confinedTypeGlobs(t string) []string {
	if t == "" {
		return nil
	}
	if g, ok := confinedRgFileTypes[strings.ToLower(t)]; ok {
		return g
	}
	return []string{"*." + t}
}

type confinedGrepHit struct {
	path  string
	lines []string
	count int
}

func (c *confinedFS) grep(input json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
	var in struct {
		Pattern    string `json:"pattern"`
		Path       string `json:"path"`
		Glob       string `json:"glob"`
		Type       string `json:"type"`
		OutputMode string `json:"output_mode"`
		IgnoreCase bool   `json:"-i"`
		LineNums   *bool  `json:"-n"`
		After      int    `json:"-A"`
		Before     int    `json:"-B"`
		Context    int    `json:"-C"`
		Multiline  bool   `json:"multiline"`
		HeadLimit  *int   `json:"head_limit"`
		Offset     int    `json:"offset"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return actool.Result{}, err
	}
	before, after := in.Before, in.After
	if in.Context > 0 {
		before, after = in.Context, in.Context
	}
	flags := ""
	if in.IgnoreCase {
		flags += "i"
	}
	if in.Multiline {
		flags += "s"
	}
	pat := in.Pattern
	if flags != "" {
		pat = "(?" + flags + ")" + pat
	}
	re, err := regexp.Compile(pat)
	if err != nil {
		return actool.Errorf(fmt.Sprintf("Error: invalid regex: %v", err)), nil
	}
	searchHost := workDir(tc)
	if in.Path != "" {
		searchHost = resolveAgainst(tc, in.Path)
	}
	mode := in.OutputMode
	if mode == "" {
		mode = "files_with_matches"
	}
	showLines := true
	if in.LineNums != nil {
		showLines = *in.LineNums
	}
	rel, err := c.rel(searchHost)
	if err != nil {
		return actool.Errorf(fmt.Sprintf("Error: %v", err)), nil
	}
	info, err := c.root.Stat(rel)
	if err != nil {
		return actool.Errorf(fmt.Sprintf("Error: %v", err)), nil
	}
	typeGlobs := confinedTypeGlobs(in.Type)
	var results []confinedGrepHit
	scan := func(fsp, display string) {
		data, err := c.readRegular(filepath.FromSlash(fsp))
		if err != nil || confinedIsBinary(data) {
			return
		}
		if h := confinedScan(data, display, re, mode, showLines, in.Multiline, before, after); h != nil {
			results = append(results, *h)
		}
	}
	start := fsPath(rel)
	if info.IsDir() {
		_ = fs.WalkDir(c.root.FS(), start, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if confinedSkipDirs[d.Name()] {
					return fs.SkipDir
				}
				return nil
			}
			base := path.Base(p)
			if in.Glob != "" {
				if ok, _ := path.Match(in.Glob, base); !ok {
					return nil
				}
			}
			if len(typeGlobs) > 0 {
				hit := false
				for _, g := range typeGlobs {
					if ok, _ := path.Match(g, base); ok {
						hit = true
						break
					}
				}
				if !hit {
					return nil
				}
			}
			scan(p, filepath.FromSlash(relUnder(start, p)))
			return nil
		})
	} else {
		scan(start, filepath.Base(searchHost))
	}
	if len(results) == 0 {
		return actool.Text("No matches found"), nil
	}
	sort.Slice(results, func(i, j int) bool { return results[i].path < results[j].path })
	var lines []string
	switch mode {
	case "content":
		for _, r := range results {
			lines = append(lines, r.lines...)
		}
	case "count":
		for _, r := range results {
			lines = append(lines, fmt.Sprintf("%s: %d", r.path, r.count))
		}
	default:
		for _, r := range results {
			lines = append(lines, r.path)
		}
	}
	headLimit := 250
	if in.HeadLimit != nil {
		headLimit = *in.HeadLimit
	}
	kept, more := lines, 0
	if in.Offset > 0 {
		if in.Offset >= len(kept) {
			kept = nil
		} else {
			kept = kept[in.Offset:]
		}
	}
	if headLimit > 0 && len(kept) > headLimit {
		more = len(kept) - headLimit
		kept = kept[:headLimit]
	}
	out := strings.Join(kept, "\n")
	if len(kept) > 0 {
		out += "\n"
	}
	if more > 0 {
		out += fmt.Sprintf("... [%d more result(s) — page with offset=%d, or head_limit=0 for all] ...\n", more, in.Offset+len(kept))
	}
	return actool.Text(actool.Capture(tc, out)), nil
}

func confinedScan(data []byte, rel string, re *regexp.Regexp, mode string, showLines, multiline bool, before, after int) *confinedGrepHit {
	lines := strings.Split(string(data), "\n")
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	var matches []int
	if multiline {
		lineStart := make([]int, len(lines))
		off := 0
		for i, ln := range lines {
			lineStart[i] = off
			off += len(ln) + 1
		}
		hit := make([]bool, len(lines))
		for _, loc := range re.FindAllIndex(data, -1) {
			s, e := loc[0], loc[1]
			for i := range lines {
				ls, le := lineStart[i], lineStart[i]+len(lines[i])
				if s <= le && e > ls {
					hit[i] = true
				}
			}
		}
		for i, h := range hit {
			if h {
				matches = append(matches, i)
			}
		}
	} else {
		for i, ln := range lines {
			if re.MatchString(ln) {
				matches = append(matches, i)
			}
		}
	}
	if len(matches) == 0 {
		return nil
	}
	res := &confinedGrepHit{path: rel, count: len(matches)}
	if mode != "content" {
		return res
	}
	isMatch := make(map[int]bool, len(matches))
	for _, m := range matches {
		isMatch[m] = true
	}
	var order []int
	seen := map[int]bool{}
	for _, m := range matches {
		lo, hi := m-before, m+after
		if lo < 0 {
			lo = 0
		}
		if hi >= len(lines) {
			hi = len(lines) - 1
		}
		for j := lo; j <= hi; j++ {
			if !seen[j] {
				seen[j] = true
				order = append(order, j)
			}
		}
	}
	sort.Ints(order)
	hasContext := before > 0 || after > 0
	prev := -2
	for _, j := range order {
		if hasContext && prev >= 0 && j != prev+1 {
			res.lines = append(res.lines, "--")
		}
		sep := "-"
		if isMatch[j] {
			sep = ":"
		}
		if showLines {
			res.lines = append(res.lines, fmt.Sprintf("%s%s%d%s%s", rel, sep, j+1, sep, lines[j]))
		} else {
			res.lines = append(res.lines, fmt.Sprintf("%s%s%s", rel, sep, lines[j]))
		}
		prev = j
	}
	return res
}
