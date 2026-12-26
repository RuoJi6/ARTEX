package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Autumn-27/artex/internal/sandbox"
)

// The xunjian skill files are kept byte-identical to the original skill. This
// file adapts the ARTEX environment to the paths the unmodified scripts expect:
//
//   - hook_inject.py resolves BASE_DIR from /root/.claude/skills/xunjian (a
//     symlink to /app/skills/xunjian created in the image) and stores session
//     state under /tmp/xj_sessions/<conv_id[:8]>. We symlink that path to the
//     ARTEX session workspace so the hook and the agent (in the sandbox) see the
//     same files.
//   - agent_slots.py counts live subagents from
//     /root/.claude/projects/<slug(sdir)>/<sid>/subagents/agent-*.meta.json.
//     The runtime writes those files under <workspace>/pipeline/.subagents and
//     symlinks the expected paths to it (in the control plane and, via docker
//     exec, inside the sandbox container).
//   - xj_init.sh checks for the `claude` CLI and registers a cron entry; the
//     images ship tiny `claude` / `crontab` shims so the unmodified script
//     succeeds, and a Go supervisor plays the watchdog.sh role.
//   - queue_daemon.py's argparse requires --sdir/--skill-dir while SKILL.md's
//     nohup snippet omits them; a sitecustomize.py shim in the images fills the
//     defaults from XJ_SDIR/SKILL_DIR.

const xjHookSessionsDir = "/tmp/xj_sessions"
const xjClaudeProjectsDir = "/root/.claude/projects"
const xjSkillLinkPath = "/root/.claude/skills/xunjian"

// xjShortID derives the 8-char conv id hook_inject.py uses for its session dir
// (conv_id[:8]). It is deterministic per ARTEX session, so the same session
// keeps the same directory across turns.
func xjShortID(sessionID string) string {
	sum := sha256.Sum256([]byte(sessionID))
	return "xj" + hex.EncodeToString(sum[:])[:6]
}

// xjSlug mirrors agent_slots.py's _slug(): every non-alphanumeric character is
// replaced with "-" (individually, not collapsed).
func xjSlug(p string) string {
	p = strings.TrimRight(p, "/")
	if p == "" {
		p = "/"
	}
	var b strings.Builder
	for _, r := range p {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

// xjEnsureHookSymlink points /tmp/xj_sessions/<short> at the ARTEX session
// workspace, so the unmodified hook_inject.py reads/writes the workspace.
func xjEnsureHookSymlink(short, hostRoot string) error {
	if err := os.MkdirAll(xjHookSessionsDir, 0o777); err != nil {
		return err
	}
	link := filepath.Join(xjHookSessionsDir, short)
	if fi, err := os.Lstat(link); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			if target, rerr := os.Readlink(link); rerr == nil && target == hostRoot {
				return nil
			}
			_ = os.Remove(link)
		} else {
			// A real directory from an earlier run: replace it with the symlink.
			_ = os.RemoveAll(link)
		}
	}
	return os.Symlink(hostRoot, link)
}

// xjWipeWorkspace clears the xunjian session files in the workspace while
// keeping user uploads and the skill copy (.xunjian). It mirrors the original
// hook's shutil.rmtree(sdir) on a new /xunjian trigger or /xunjian stop.
func xjWipeWorkspace(hostRoot string) {
	entries, err := os.ReadDir(hostRoot)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if name == "uploads" || name == ".xunjian" {
			continue
		}
		_ = os.RemoveAll(filepath.Join(hostRoot, name))
	}
}

// xjEnsureSubagentDirs writes pipeline/.session_id and creates the
// /root/.claude/projects/<slug>/<sid>/subagents symlinks agent_slots.py reads.
// The sandbox container gets its own symlink via docker exec because it only
// mounts the workspace.
func (xs *XunjianSession) xjEnsureSubagentDirs(short string) {
	hostRoot, displayRoot := xs.HostRoot, xs.DisplayRoot
	if hostRoot == "" {
		return
	}
	subDir := filepath.Join(hostRoot, "pipeline", ".subagents")
	_ = os.MkdirAll(subDir, 0o755)
	_ = os.WriteFile(filepath.Join(hostRoot, "pipeline", ".session_id"), []byte(short), 0o644)

	// Control-plane paths: the hook's sdir (/tmp/xj_sessions/<short>), the host
	// workspace path, and the display path (local mode).
	cands := []string{
		filepath.Join(xjHookSessionsDir, short),
		hostRoot,
		displayRoot,
	}
	for _, sdir := range cands {
		if sdir == "" {
			continue
		}
		dir := filepath.Join(xjClaudeProjectsDir, xjSlug(sdir), short)
		if err := os.MkdirAll(dir, 0o777); err != nil {
			continue
		}
		link := filepath.Join(dir, "subagents")
		_ = os.Remove(link)
		_ = os.Symlink(subDir, link)
	}

	// Sandbox container: /workspace is the agent-visible SDIR.
	if xs.SandboxActive && xs.SandboxTarget.Valid() {
		mgr := sandbox.Default()
		if mgr == nil || !mgr.Enabled() {
			return
		}
		cmd := fmt.Sprintf("mkdir -p /root/.claude/projects/-workspace/%s && ln -sfn /workspace/pipeline/.subagents /root/.claude/projects/-workspace/%s/subagents",
			short, short)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		res := mgr.Exec(ctx, xs.SandboxTarget, sandbox.ExecSpec{
			Cmd: []string{"bash", "-c", cmd}, WorkDir: sandbox.ContainerWorkDir,
			Timeout: 8 * time.Second, MaxOutput: 4096,
		})
		if res.Err != nil {
			xjSandboxWarnOnce.Do(func() {
				log.Printf("[xunjian] sandbox subagent-dir setup failed: %v %s", res.Err, strings.TrimSpace(res.Output))
			})
		}
	}
}

var xjSandboxWarnOnce sync.Once

// xjStartDaemon ensures queue_daemon.py is running for an active session. It
// replaces the cron watchdog.sh (xj_init.sh registers a cron entry, but the
// container has no cron daemon). The daemon itself holds a flock, so a duplicate
// start exits harmlessly.
func (xs *XunjianSession) xjEnsureDaemon() {
	hostRoot := xs.HostRoot
	if hostRoot == "" {
		return
	}
	xs.mu.Lock()
	stopped := xs.stopped
	xs.mu.Unlock()
	if stopped {
		return
	}
	if _, err := os.Stat(filepath.Join(hostRoot, "session.json")); err != nil {
		return
	}
	if _, err := os.Stat(filepath.Join(hostRoot, "bin", "queue_daemon.py")); err != nil {
		return
	}
	// Fresh heartbeat → daemon alive (it writes every 30s).
	hb := filepath.Join(hostRoot, "daemon_heartbeat")
	if fi, err := os.Stat(hb); err == nil && time.Since(fi.ModTime()) < 300*time.Second {
		return
	}
	if xs.SandboxActive && xs.SandboxTarget.Valid() {
		mgr := sandbox.Default()
		if mgr == nil || !mgr.Enabled() {
			return
		}
		cmd := "cd /workspace && nohup python3 bin/queue_daemon.py --sdir /workspace --skill-dir /workspace/.xunjian >> pipeline/daemon.log 2>&1 &"
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		res := mgr.Exec(ctx, xs.SandboxTarget, sandbox.ExecSpec{
			Cmd: []string{"bash", "-c", cmd}, WorkDir: sandbox.ContainerWorkDir,
			Env: xunjianLimitEnv(), Timeout: 10 * time.Second, MaxOutput: 4096,
		})
		if res.Err != nil {
			log.Printf("[xunjian] daemon start (sandbox) failed: %v %s", res.Err, strings.TrimSpace(res.Output))
		}
		return
	}
	// Local mode: start in the control-plane process environment.
	cmd := exec.Command("bash", "-c",
		fmt.Sprintf("cd %q && nohup python3 bin/queue_daemon.py --sdir %q --skill-dir %q >> pipeline/daemon.log 2>&1 &",
			hostRoot, hostRoot, filepath.Join(hostRoot, ".xunjian")))
	cmd.Env = append(os.Environ(), xunjianLimitEnv()...)
	if err := cmd.Start(); err != nil {
		log.Printf("[xunjian] daemon start (local) failed: %v", err)
		return
	}
	go func() { _ = cmd.Wait() }()
}

// xjStopDaemon kills the per-session daemon on /xunjian stop.
func (xs *XunjianSession) xjStopDaemon() {
	hostRoot := xs.HostRoot
	if hostRoot == "" {
		return
	}
	if xs.SandboxActive && xs.SandboxTarget.Valid() {
		if mgr := sandbox.Default(); mgr != nil && mgr.Enabled() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = mgr.Exec(ctx, xs.SandboxTarget, sandbox.ExecSpec{
				Cmd: []string{"bash", "-c", "pkill -f queue_daemon.py || true"}, WorkDir: sandbox.ContainerWorkDir,
				Timeout: 5 * time.Second, MaxOutput: 1024,
			})
		}
		return
	}
	if b, err := os.ReadFile(filepath.Join(hostRoot, "daemon.pid")); err == nil {
		pid := strings.TrimSpace(string(b))
		if pid != "" {
			_ = exec.Command("kill", pid).Run()
		}
	}
}

// xjWakeIfPendingWAL wakes an idle conversation when the team-lead's WAL has
// unprocessed messages (e.g. dispatcher_down / slot_free / spawn_exec written by
// the daemon). When the team-lead is already running its WAL watch loop this is
// a no-op (the wake callback sees the conversation busy).
func (xs *XunjianSession) xjWakeIfPendingWAL() {
	hostRoot := xs.HostRoot
	if hostRoot == "" {
		return
	}
	xs.mu.Lock()
	stopped := xs.stopped
	xs.mu.Unlock()
	if stopped {
		return
	}
	if _, err := os.Stat(filepath.Join(hostRoot, "session.json")); err != nil {
		return
	}
	pending, _ := filepath.Glob(filepath.Join(hostRoot, "pipeline", "msg_wal", "team-lead", "pending", "*.json"))
	if len(pending) == 0 {
		return
	}
	fp := strings.Join(pending, "|")
	xs.mu.Lock()
	convID := xs.ConvID
	if fp == xs.lastWALFp && time.Since(xs.lastWALWake) < 2*time.Minute {
		xs.mu.Unlock()
		return
	}
	xs.lastWALFp = fp
	xs.lastWALWake = time.Now()
	xs.mu.Unlock()
	if convID > 0 && XunjianWakeConversation != nil {
		XunjianWakeConversation(convID)
	}
}

// xjSubagentIsCritical mirrors agent_slots.atk_exempt for one running
// subagent: TASK_FILE basename starts with P0_ or the referenced queue file's
// severity is critical.
func (xs *XunjianSession) xjSubagentIsCritical(sub *XunjianSubagent) bool {
	idx := strings.Index(sub.Prompt, "TASK_FILE:")
	if idx < 0 {
		return false
	}
	rest := sub.Prompt[idx+len("TASK_FILE:"):]
	line := rest
	if nl := strings.IndexAny(rest, "\r\n"); nl >= 0 {
		line = rest[:nl]
	}
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return false
	}
	base := filepath.Base(fields[0])
	if strings.HasPrefix(base, "P0_") {
		return true
	}
	for _, stage := range []string{"processing", "pending", "done"} {
		q := filepath.Join(xs.HostRoot, "pipeline", "chase_queue", stage, base)
		if b, err := os.ReadFile(q); err == nil {
			var doc struct {
				Severity string `json:"severity"`
			}
			if json.Unmarshal(b, &doc) == nil && strings.EqualFold(doc.Severity, "critical") {
				return true
			}
		}
	}
	for _, stage := range []string{"processing", "done"} {
		matches, _ := filepath.Glob(filepath.Join(xs.HostRoot, "pipeline", "spawn_requests", stage, "*.spawn.json"))
		for _, m := range matches {
			b, err := os.ReadFile(m)
			if err != nil {
				continue
			}
			var doc struct {
				TaskFile string `json:"task_file"`
				Severity string `json:"severity"`
			}
			if json.Unmarshal(b, &doc) == nil && filepath.Base(doc.TaskFile) == base && strings.EqualFold(doc.Severity, "critical") {
				return true
			}
		}
	}
	return false
}

// xjSlotSnapshot counts running scouts/attackers (critical-exempt split) and
// pending spawn requests, then returns the free slots under the configured
// limits (scout / regular attacker / critical bypass).
func (xs *XunjianSession) xjSlotSnapshot() (scoutFree, regularFree, criticalFree, pending int) {
	hostRoot := xs.HostRoot
	if hostRoot == "" {
		return 0, 0, 0, 0
	}
	xs.mu.Lock()
	stopped := xs.stopped
	xs.mu.Unlock()
	if stopped {
		return 0, 0, 0, 0
	}
	if _, err := os.Stat(filepath.Join(hostRoot, "session.json")); err != nil {
		return 0, 0, 0, 0
	}
	matches, _ := filepath.Glob(filepath.Join(hostRoot, "pipeline", "spawn_requests", "pending", "*.spawn.json"))
	pending = len(matches)
	if pending == 0 {
		return 0, 0, 0, 0
	}
	scoutLimit, attackerLimit := xunjianLimitsOrDefault()
	criticalLimit := xunjianCriticalLimitOrDefault()
	var scoutActive, attackerActive, criticalActive int
	xs.mu.Lock()
	subs := make([]*XunjianSubagent, 0, len(xs.subOrder))
	for _, id := range xs.subOrder {
		if sub := xs.subagents[id]; sub != nil && sub.Status == "running" {
			subs = append(subs, sub)
		}
	}
	xs.mu.Unlock()
	for _, sub := range subs {
		switch sub.Role {
		case "scout":
			scoutActive++
		case "attacker":
			attackerActive++
			if xs.xjSubagentIsCritical(sub) {
				criticalActive++
			}
		}
	}
	scoutFree = scoutLimit - scoutActive
	if scoutFree < 0 {
		scoutFree = 0
	}
	regularFree = attackerLimit - (attackerActive - criticalActive)
	if regularFree < 0 {
		regularFree = 0
	}
	criticalFree = criticalLimit - criticalActive
	if criticalFree < 0 {
		criticalFree = 0
	}
	return scoutFree, regularFree, criticalFree, pending
}

// xjSignalSlotFree writes a slot_free WAL for the team-lead when there are
// pending spawn requests and any free slot (including the critical bypass
// allowance, which queue_daemon.py does not know about), then wakes an idle
// conversation. This complements the daemon's 5s slot watch.
func (xs *XunjianSession) xjSignalSlotFree() {
	scoutFree, regularFree, criticalFree, pending := xs.xjSlotSnapshot()
	if pending == 0 || (scoutFree == 0 && regularFree == 0 && criticalFree == 0) {
		return
	}
	hostRoot := xs.HostRoot
	dir := filepath.Join(hostRoot, "pipeline", "msg_wal", "team-lead", "pending")
	if existing, _ := filepath.Glob(filepath.Join(dir, "slot_free_*.json")); len(existing) > 0 {
		return
	}
	payload := map[string]any{
		"msg_type":             "slot_free",
		"from":                 "artex-runtime",
		"ts":                   time.Now().UTC().Format(time.RFC3339),
		"scout_free":           scoutFree,
		"attacker_free":        regularFree,
		"critical_free":        criticalFree,
		"spawn_requests_ready": pending,
		"action_required":      "空槽已出现：立刻 Agent(subagent_type='slot-filler', run_in_background=True) 填满槽位（scout≤10 / 常规 attacker≤20 / 致命线索直通≤30），补位优先于一切情报工作。",
	}
	b, _ := json.Marshal(payload)
	_ = os.MkdirAll(dir, 0o755)
	if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("slot_free_%d.json", time.Now().UnixMilli())), b, 0o644); err != nil {
		return
	}
	xs.mu.Lock()
	convID := xs.ConvID
	xs.mu.Unlock()
	if convID > 0 && XunjianWakeConversation != nil {
		XunjianWakeConversation(convID)
	}
}

var xjDaemonSupervisorOnce sync.Once

func startXunjianDaemonSupervisor() {
	xjDaemonSupervisorOnce.Do(func() {
		go func() {
			t := time.NewTicker(15 * time.Second)
			defer t.Stop()
			for range t.C {
				xjSessions.Range(func(_, v any) bool {
					xs := v.(*XunjianSession)
					xs.xjEnsureDaemon()
					xs.xjSignalSlotFree()
					xs.xjWakeIfPendingWAL()
					return true
				})
			}
		}()
	})
}
