package agent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// Xunjian integration: the xunjian skill (SKILL.md + REF_*.md + agents/*.md +
// bin/* scripts + hook_inject.py) is shipped under skills/xunjian and loaded by
// the normal skill system. This file holds the runtime-side helpers: locating
// the skill directory, parsing agents/<role>.md role definitions, and copying
// the skill's docs/scripts into a session workspace so the agent (whose Bash
// and file tools are confined to /workspace in sandbox mode) can read them and
// run the pipeline scripts.

// XunjianSkillDir is the control-plane path of the xunjian skill directory
// (e.g. /app/skills/xunjian). Set by the server at startup.
var XunjianSkillDir string

// XunjianDataDir is the ARTEX data root (e.g. /app/data). Set by the server.
var XunjianDataDir string

// XunjianEnabledFor reports whether an agent key should get the xunjian
// runtime (tools + hooks). Wired by the server from agent_skill_visibility.
var XunjianEnabledFor func(agentKey string) bool

// XunjianLimits returns the configured xunjian concurrency limits (scout,
// attacker). Wired by the server from the settings page; defaults 10 / 30.
var XunjianLimits func() (scout, attacker int)

// XunjianCriticalLimit returns the extra attacker allowance for CRITICAL/P0
// clues (critical_bypass), on top of the regular attacker limit. Default 30.
var XunjianCriticalLimit func() int

func xunjianLimitsOrDefault() (int, int) {
	if XunjianLimits != nil {
		if s, a := XunjianLimits(); s > 0 && a > 0 {
			return s, a
		}
	}
	return 10, 30
}

func xunjianCriticalLimitOrDefault() int {
	if XunjianCriticalLimit != nil {
		if v := XunjianCriticalLimit(); v > 0 {
			return v
		}
	}
	return 30
}

func xunjianLimitEnv() []string {
	s, a := xunjianLimitsOrDefault()
	return []string{
		fmt.Sprintf("XJ_SCOUT_LIMIT=%d", s),
		fmt.Sprintf("XJ_ATTACKER_LIMIT=%d", a),
		fmt.Sprintf("XJ_CRITICAL_ATTACKER_LIMIT=%d", xunjianCriticalLimitOrDefault()),
	}
}

// xunjianClaimShim is written to <workspace>/bin/claim_with_slotcheck.py. It
// applies XJ_SCOUT_LIMIT / XJ_ATTACKER_LIMIT to the original script's constants
// at runtime, leaving the skill file (.xunjian/bin/claim_with_slotcheck.py)
// untouched.
const xunjianClaimShim = `#!/usr/bin/env python3
# ARTEX xunjian runtime shim: applies XJ_SCOUT_LIMIT / XJ_ATTACKER_LIMIT to the
# original claim_with_slotcheck.py (skill file is not modified).
import os, sys
_here = os.path.dirname(os.path.abspath(__file__))
_orig = os.path.join(os.path.dirname(_here), ".xunjian", "bin", "claim_with_slotcheck.py")
if not os.path.exists(_orig):
    _orig = os.path.join(_here, "claim_with_slotcheck.py")
_src = open(_orig, encoding="utf-8").read()
_s = os.environ.get("XJ_SCOUT_LIMIT")
_a = os.environ.get("XJ_ATTACKER_LIMIT")
_c = os.environ.get("XJ_CRITICAL_ATTACKER_LIMIT") or "30"
if _s:
    _src = _src.replace("SCOUT_LIMIT = 10", "SCOUT_LIMIT = %d" % int(_s))
if _a:
    _src = _src.replace("ATTACKER_LIMIT = 30", "ATTACKER_LIMIT = %d" % int(_a))
# Critical/P0 bypass allowance: cap the exempt attackers at CRITICAL_LIMIT in
# addition to the regular attacker limit (the original bypass is unlimited).
_src = _src.replace("ATTACKER_LIMIT = %d" % int(_a or 30), "ATTACKER_LIMIT = %d" % int(_a or 30) + "\nCRITICAL_LIMIT = %d" % int(_c), 1)
_cap = """        if kind == "attacker" and critical:
            _cresv = 0
            for _p in glob.glob(os.path.join(pdir, "*.spawn.json")):
                _b = os.path.basename(_p)
                if _b.startswith("scout_"):
                    continue
                try:
                    if now - os.path.getmtime(_p) >= RESV_AGE:
                        continue
                    _sj = json.load(open(_p))
                    _tf = os.path.basename(str(_sj.get("task_file") or ""))
                    if _sj.get("critical_bypass") or _tf.startswith("P0_"):
                        _cresv += 1
                except Exception:
                    pass
            if exempt + _cresv >= CRITICAL_LIMIT:
                print(f"blocked(critical cap): attacker exempt={exempt} resv={_cresv} limit={CRITICAL_LIMIT}")
                _audit(sdir, "DENY", src, active, resv, limit - active_eff - resv_eff)
                return 1
"""
if "        free = limit - active_eff - resv_eff" in _src:
    _src = _src.replace("        free = limit - active_eff - resv_eff", _cap + "        free = limit - active_eff - resv_eff", 1)
_g = {"__name__": "__main__", "__file__": _orig, "__package__": None, "__spec__": None}
exec(compile(_src, _orig, "exec"), _g)
`

func writeXunjianClaimShim(hostRoot string) {
	bin := filepath.Join(hostRoot, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		return
	}
	path := filepath.Join(bin, "claim_with_slotcheck.py")
	if b, err := os.ReadFile(path); err == nil && string(b) == xunjianClaimShim {
		return
	}
	_ = os.WriteFile(path, []byte(xunjianClaimShim), 0o755)
}

// XunjianWakeConversation asks the server to start a new turn for an idle
// conversation (used when a background subagent sends a message). Returns true
// when a new turn was started; false when the conversation is busy (the message
// is then delivered by the running turn's PreToolUse hook).
var XunjianWakeConversation func(convID int64) bool

// XunjianWakeTask asks the server to start a new main-agent turn for an idle
// xunjian task (task-mode equivalent of XunjianWakeConversation).
var XunjianWakeTask func(taskID string)

type xunjianAgentDef struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	Model       string `yaml:"model"`
	Tools       string `yaml:"tools"`
	Body        string `yaml:"-"`
}

var xunjianRoleRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// xunjianRoleAlias maps Claude Code subagent_type spellings used in xunjian
// docs onto the agents/<name>.md files.
var xunjianRoleAlias = map[string]string{
	"vanguard-apk": "vanguard",
	"collector":    "report-collector",
	"report_collector": "report-collector",
	"slot_filler":  "slot-filler",
	"team-lead":    "team-lead",
}

// NormalizeXunjianRole resolves an agent_type/subagent_type spelling to the
// canonical agents/<role>.md basename.
func NormalizeXunjianRole(role string) string {
	r := strings.ToLower(strings.TrimSpace(role))
	if a, ok := xunjianRoleAlias[r]; ok {
		return a
	}
	return r
}

type xunjianDefCacheEntry struct {
	mod time.Time
	def xunjianAgentDef
}

var xunjianDefCache struct {
	mu sync.Mutex
	m  map[string]xunjianDefCacheEntry
}

// LoadXunjianAgentDef reads agents/<role>.md from the skill directory and
// splits the YAML frontmatter from the prompt body (the body is the subagent's
// system prompt, exactly as Claude Code's ~/.claude/agents/*.md definitions).
func LoadXunjianAgentDef(role string) (xunjianAgentDef, error) {
	role = NormalizeXunjianRole(role)
	if role == "" || !xunjianRoleRe.MatchString(role) {
		return xunjianAgentDef{}, fmt.Errorf("invalid xunjian role %q", role)
	}
	if XunjianSkillDir == "" {
		return xunjianAgentDef{}, errors.New("xunjian skill dir is not configured")
	}
	path := filepath.Join(XunjianSkillDir, "agents", role+".md")
	st, err := os.Stat(path)
	if err != nil {
		return xunjianAgentDef{}, fmt.Errorf("unknown xunjian agent_type %q (no %s)", role, path)
	}
	xunjianDefCache.mu.Lock()
	if xunjianDefCache.m == nil {
		xunjianDefCache.m = map[string]xunjianDefCacheEntry{}
	}
	if e, ok := xunjianDefCache.m[role]; ok && e.mod.Equal(st.ModTime()) {
		xunjianDefCache.mu.Unlock()
		return e.def, nil
	}
	xunjianDefCache.mu.Unlock()

	data, err := os.ReadFile(path)
	if err != nil {
		return xunjianAgentDef{}, err
	}
	def := parseXunjianAgentFile(string(data))
	if def.Name == "" {
		def.Name = role
	}
	xunjianDefCache.mu.Lock()
	if xunjianDefCache.m == nil {
		xunjianDefCache.m = map[string]xunjianDefCacheEntry{}
	}
	xunjianDefCache.m[role] = xunjianDefCacheEntry{mod: st.ModTime(), def: def}
	xunjianDefCache.mu.Unlock()
	return def, nil
}

func parseXunjianAgentFile(raw string) xunjianAgentDef {
	def := xunjianAgentDef{Body: strings.TrimSpace(raw)}
	if !strings.HasPrefix(raw, "---") {
		return def
	}
	rest := strings.TrimLeft(strings.TrimPrefix(raw, "---"), "\r\n")
	i := strings.Index(rest, "\n---")
	if i < 0 {
		return def
	}
	head := rest[:i]
	body := strings.TrimLeft(rest[i+len("\n---"):], "-\r\n")
	var fm struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
		Model       string `yaml:"model"`
		Tools       string `yaml:"tools"`
	}
	if err := yaml.Unmarshal([]byte(head), &fm); err == nil {
		def.Name, def.Description, def.Model, def.Tools = fm.Name, fm.Description, fm.Model, fm.Tools
	}
	def.Body = strings.TrimSpace(body)
	return def
}

// XunjianAgentTypes returns the available agents/<role>.md definitions in a
// stable order (used for the Agent tool's prompt listing).
func XunjianAgentTypes() []xunjianAgentDef {
	if XunjianSkillDir == "" {
		return nil
	}
	entries, err := os.ReadDir(filepath.Join(XunjianSkillDir, "agents"))
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		names = append(names, strings.TrimSuffix(e.Name(), ".md"))
	}
	sort.Strings(names)
	var out []xunjianAgentDef
	for _, n := range names {
		if d, err := LoadXunjianAgentDef(n); err == nil {
			out = append(out, d)
		}
	}
	return out
}

// xunjianWorkspaceDirs mirrors the directory tree xj_init.sh creates, so the
// scripts and hook find their expected locations on first use.
var xunjianWorkspaceDirs = []string{
	"findings/inbox",
	"reports/CRITICAL", "reports/HIGH", "reports/MEDIUM", "reports/LOW", "reports/CEILING",
	"pipeline/chase_queue/pending", "pipeline/chase_queue/processing", "pipeline/chase_queue/done",
	"pipeline/scout_queue/pending", "pipeline/scout_queue/processing", "pipeline/scout_queue/done",
	"pipeline/spawn_requests/pending", "pipeline/spawn_requests/processing", "pipeline/spawn_requests/done",
	"pipeline/harvest_wal",
	"pipeline/msg_wal/dispatcher/pending", "pipeline/msg_wal/dispatcher/processing", "pipeline/msg_wal/dispatcher/done",
	"pipeline/msg_wal/team-lead/pending", "pipeline/msg_wal/team-lead/processing", "pipeline/msg_wal/team-lead/done",
	"pipeline/dispatch_log",
	"pipeline/.subagents",
	"pipeline/subagent_results",
	"evidence", "poc", "recon/assets", "progress", "bin", "samples", "archive",
}

// xunjianSkillDocs are the top-level docs copied into <workspace>/.xunjian.
var xunjianSkillDocs = []string{
	"SKILL.md", "MINDSET.md", "FLOW.md", "README.md", "DEPLOY.md",
	"REF_APK.md", "REF_ATTACKS.md", "REF_AUDIT.md", "REF_CLOUD.md", "REF_PROTOCOLS.md",
	"REF_RCE.md", "REF_RECON.md", "REF_REPORT.md", "REF_WEBAPP.md",
	"hook_inject.py", "deploy.sh",
}

// xunjianBootstrapWorkspace ensures the session workspace contains the xunjian
// skill docs (in .xunjian/), the pipeline scripts (in bin/ and .xunjian/bin/)
// and the role definitions (in agents/ and .xunjian/agents/), plus the standard
// pipeline directory tree. It is idempotent and cheap when already in sync.
func xunjianBootstrapWorkspace(hostRoot string) error {
	if XunjianSkillDir == "" || strings.TrimSpace(hostRoot) == "" {
		return nil
	}
	if fi, err := os.Stat(XunjianSkillDir); err != nil || !fi.IsDir() {
		return nil
	}
	for _, d := range xunjianWorkspaceDirs {
		_ = os.MkdirAll(filepath.Join(hostRoot, filepath.FromSlash(d)), 0o755)
	}
	// Sync key: max mtime across the skill files we copy. When unchanged, skip
	// the copy (the workspace copy is already current).
	key := xunjianSkillSyncKey()
	marker := filepath.Join(hostRoot, ".xunjian", ".artex-sync")
	if b, err := os.ReadFile(marker); err == nil && strings.TrimSpace(string(b)) == key {
		// The workspace reset on a new /xunjian trigger preserves .xunjian but
		// removes bin/ and agents/; re-copy when those mirrors are missing.
		if fileExists(filepath.Join(hostRoot, "bin", "agent_slots.py")) &&
			fileExists(filepath.Join(hostRoot, "agents", "attacker.md")) &&
			fileExists(filepath.Join(hostRoot, ".xunjian", "SKILL.md")) {
			writeXunjianClaimShim(hostRoot)
			return nil
		}
	}
	xjDir := filepath.Join(hostRoot, ".xunjian")
	if err := os.MkdirAll(filepath.Join(xjDir, "agents"), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(xjDir, "bin"), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(xjDir, "deploy"), 0o755); err != nil {
		return err
	}
	_ = os.MkdirAll(filepath.Join(hostRoot, "bin"), 0o755)
	_ = os.MkdirAll(filepath.Join(hostRoot, "agents"), 0o755)

	for _, name := range xunjianSkillDocs {
		src := filepath.Join(XunjianSkillDir, name)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		if err := copyFileIfChanged(src, filepath.Join(xjDir, name)); err != nil {
			return err
		}
	}
	for _, sub := range []struct{ src, dst1, dst2 string }{
		{filepath.Join(XunjianSkillDir, "agents"), filepath.Join(xjDir, "agents"), filepath.Join(hostRoot, "agents")},
		{filepath.Join(XunjianSkillDir, "bin"), filepath.Join(xjDir, "bin"), filepath.Join(hostRoot, "bin")},
		{filepath.Join(XunjianSkillDir, "deploy"), filepath.Join(xjDir, "deploy"), ""},
	} {
		entries, err := os.ReadDir(sub.src)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			if strings.HasSuffix(name, ".bak") || strings.HasPrefix(name, ".") && !strings.HasPrefix(name, ".geocheck") {
				continue
			}
			src := filepath.Join(sub.src, name)
			if err := copyFileIfChanged(src, filepath.Join(sub.dst1, name)); err != nil {
				return err
			}
			if sub.dst2 != "" {
				if err := copyFileIfChanged(src, filepath.Join(sub.dst2, name)); err != nil {
					return err
				}
			}
		}
	}
	writeXunjianClaimShim(hostRoot)
	_ = os.WriteFile(marker, []byte(key), 0o644)
	return nil
}

func xunjianSkillSyncKey() string {
	var maxMod int64
	var count int
	consider := func(path string) {
		if fi, err := os.Stat(path); err == nil {
			if m := fi.ModTime().UnixNano(); m > maxMod {
				maxMod = m
			}
			count++
		}
	}
	for _, n := range xunjianSkillDocs {
		consider(filepath.Join(XunjianSkillDir, n))
	}
	for _, d := range []string{"agents", "bin", "deploy"} {
		entries, _ := os.ReadDir(filepath.Join(XunjianSkillDir, d))
		for _, e := range entries {
			if !e.IsDir() {
				consider(filepath.Join(XunjianSkillDir, d, e.Name()))
			}
		}
	}
	return fmt.Sprintf("v1-%d-%d", maxMod, count)
}

func copyFileIfChanged(src, dst string) error {
	sfi, err := os.Stat(src)
	if err != nil {
		return err
	}
	if dfi, err := os.Stat(dst); err == nil && dfi.Size() == sfi.Size() && !dfi.ModTime().Before(sfi.ModTime()) {
		return nil
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	mode := sfi.Mode().Perm()
	if mode == 0 {
		mode = 0o644
	}
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
