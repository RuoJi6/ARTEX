package sandbox

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ResolveConfined maps candidate (which may be relative to root, relative to
// defaultSubdir, or rooted at ContainerWorkDir "/workspace") to an absolute
// path inside root, verifying that neither lexical traversal ("..") nor any
// existing symlink component escapes root.
func ResolveConfined(root, defaultSubdir, candidate string) (string, bool) {
	rootClean := filepath.Clean(root)
	if rootClean == "" || rootClean == "." {
		return "", false
	}
	rootReal, err := evalDeepest(rootClean)
	if err != nil {
		return "", false
	}

	raw := strings.TrimSpace(candidate)
	var joined string
	switch {
	case raw == "" || raw == ".":
		if defaultSubdir != "" {
			joined = filepath.Join(rootClean, defaultSubdir)
		} else {
			joined = rootClean
		}
	case raw == ContainerWorkDir || strings.HasPrefix(raw, ContainerWorkDir+"/"):
		rel := strings.TrimPrefix(raw, ContainerWorkDir)
		rel = strings.TrimPrefix(rel, "/")
		joined = filepath.Join(rootClean, filepath.FromSlash(rel))
	case filepath.IsAbs(raw):
		cleaned := filepath.Clean(raw)
		if !isWithin(rootClean, cleaned) && !isWithin(rootReal, cleaned) {
			return "", false
		}
		joined = cleaned
	default:
		if defaultSubdir != "" {
			joined = filepath.Join(rootClean, defaultSubdir, filepath.FromSlash(raw))
		} else {
			joined = filepath.Join(rootClean, filepath.FromSlash(raw))
		}
	}

	joined = filepath.Clean(joined)
	if !isWithin(rootClean, joined) && !isWithin(rootReal, joined) {
		return "", false
	}

	resolved, err := evalDeepest(joined)
	if err != nil {
		return "", false
	}
	if !isWithin(rootReal, resolved) {
		return "", false
	}
	return resolved, true
}

// CheckPathWithinRoot verifies an already-resolved host path stays within root
// after resolving symlinks (blocking symlink escape attacks from sandbox containers).
func CheckPathWithinRoot(root, candidate string) (string, bool) {
	rootClean := filepath.Clean(root)
	rootReal, err := evalDeepest(rootClean)
	if err != nil {
		return "", false
	}
	resolved, err := evalDeepest(filepath.Clean(candidate))
	if err != nil {
		return "", false
	}
	if !isWithin(rootReal, resolved) {
		return "", false
	}
	return resolved, true
}

// HostToContainerPath maps a host path under targetRoot to its container-visible
// "/workspace/..." path. Returns ContainerWorkDir if hostPath equals targetRoot.
func HostToContainerPath(targetRoot, hostPath string) string {
	rootClean := filepath.Clean(targetRoot)
	hostClean := filepath.Clean(hostPath)
	rel, err := filepath.Rel(rootClean, hostClean)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return ContainerWorkDir
	}
	return ContainerWorkDir + "/" + filepath.ToSlash(rel)
}

// MapDataPathToHost translates a path inside artex's local DataDir to the
// corresponding host filesystem path for Docker bind mounts.
func (c Config) MapDataPathToHost(localPath string) string {
	localClean := filepath.Clean(localPath)
	dataClean := filepath.Clean(c.DataDir)
	hostClean := filepath.Clean(c.HostDataDir)
	if dataClean == hostClean {
		return localClean
	}
	if localClean == dataClean {
		return hostClean
	}
	rel, err := filepath.Rel(dataClean, localClean)
	if err != nil || strings.HasPrefix(rel, "..") {
		return localClean
	}
	return filepath.Join(hostClean, rel)
}

// LocalRootFor returns the local filesystem directory backing a Target inside DataDir.
func (c Config) LocalRootFor(t Target) string {
	switch t.Scope {
	case ScopeTask:
		return filepath.Join(c.DataDir, "tasks", t.OwnerID)
	case ScopeSession:
		return filepath.Join(c.DataDir, "sessions", t.OwnerID)
	case ScopeEphemeral:
		return filepath.Join(c.DataDir, "ephemeral", sanitizeToken(t.OwnerID))
	default:
		return filepath.Join(c.DataDir, "ephemeral", sanitizeToken(t.OwnerID))
	}
}

// CopyRegularFileSafe copies a regular file (refusing symlinks, sockets, FIFOs,
// and directories) from srcPath (confined to srcRoot) into dstDir under dstRoot,
// choosing a unique non-clobbering filename. Returns the relative path inside dstRoot.
//
// Both sides go through os.Root, so a sandbox that can write under srcRoot or
// dstRoot (e.g. replacing "uploads" with a symlink) cannot redirect the
// control plane's read or write outside those roots, even by racing the checks.
func CopyRegularFileSafe(srcRoot, srcPath, dstRoot, dstSubdir string) (string, error) {
	resolvedSrc, ok := ResolveConfined(srcRoot, "", srcPath)
	if !ok {
		return "", errors.New("source path escapes allowed root")
	}
	in, err := OpenRegularInRoot(srcRoot, resolvedSrc)
	if err != nil {
		return "", err
	}
	defer in.Close()

	// dstRoot itself is a control-plane path (e.g. data/tasks/<id>) that may not
	// exist yet for a just-created task; everything below it goes through os.Root.
	if err := os.MkdirAll(filepath.Clean(dstRoot), 0o777); err != nil {
		return "", err
	}
	dst, err := os.OpenRoot(filepath.Clean(dstRoot))
	if err != nil {
		return "", err
	}
	defer dst.Close()
	sub := filepath.Clean(dstSubdir)
	if sub == "." || sub == "" || filepath.IsAbs(sub) || sub == ".." || strings.HasPrefix(sub, ".."+string(filepath.Separator)) {
		return "", errors.New("destination escapes allowed root")
	}
	if err := dst.MkdirAll(sub, 0o777); err != nil {
		return "", err
	}
	if fi, err := dst.Lstat(sub); err != nil || !fi.IsDir() {
		return "", errors.New("destination escapes allowed root")
	}

	base := filepath.Base(resolvedSrc)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	name := base
	var out *os.File
	for i := 1; i < 10000; i++ {
		out, err = dst.OpenFile(filepath.Join(sub, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o666)
		if err == nil || !errors.Is(err, fs.ErrExist) {
			break
		}
		name = fmt.Sprintf("%s-%d%s", stem, i, ext)
	}
	if err != nil {
		return "", err
	}
	relDst := filepath.Join(sub, name)
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = dst.Remove(relDst)
		return "", err
	}
	if err := out.Close(); err != nil {
		_ = dst.Remove(relDst)
		return "", err
	}
	return filepath.ToSlash(relDst), nil
}

// OpenRegularInRoot opens absPath (which must lie under root) through os.Root,
// refusing anything that is not a regular file. Symlinks are only followed if
// they stay inside root; the check is done on the opened descriptor, so it is
// not subject to a check-then-open race.
func OpenRegularInRoot(root, absPath string) (*os.File, error) {
	rootReal, err := filepath.EvalSymlinks(filepath.Clean(root))
	if err != nil {
		return nil, err
	}
	rel := ""
	for _, base := range []string{rootReal, filepath.Clean(root)} {
		if r, err := filepath.Rel(base, filepath.Clean(absPath)); err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)) {
			rel = r
			break
		}
	}
	if rel == "" {
		return nil, errors.New("path escapes allowed root")
	}
	r, err := os.OpenRoot(rootReal)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	if fi, err := r.Lstat(rel); err != nil {
		return nil, err
	} else if !fi.Mode().IsRegular() {
		// Refuse symlinks/FIFOs/devices before open (opening a FIFO would block).
		return nil, fmt.Errorf("refusing non-regular file: %s", filepath.Base(rel))
	}
	f, err := r.Open(rel)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		f.Close()
		return nil, fmt.Errorf("refusing non-regular file: %s", filepath.Base(rel))
	}
	return f, nil
}

// evalDeepest resolves symlinks for the deepest existing ancestor of p and
// re-attaches any non-existent trailing path components.
func evalDeepest(p string) (string, error) {
	p = filepath.Clean(p)
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real, nil
	}
	var tail []string
	cur := p
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return p, nil
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			parts := append([]string{real}, tail...)
			return filepath.Clean(filepath.Join(parts...)), nil
		}
	}
}

func isWithin(root, candidate string) bool {
	if candidate == root {
		return true
	}
	sep := string(os.PathSeparator)
	if strings.HasSuffix(root, sep) {
		return strings.HasPrefix(candidate, root)
	}
	return strings.HasPrefix(candidate, root+sep)
}
