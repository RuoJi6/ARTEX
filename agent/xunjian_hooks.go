package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Autumn-27/norma/harness"
	"github.com/Autumn-27/norma/llm"
)

// xunjianChatHooks wraps the guard's hook runner for a chat session and adds
// the xunjian lifecycle hooks:
//   - UserPromptSubmit → the original hook_inject.py (mode detection, session
//     state, Turn 1 setup / Turn 2+ status line + action queue + inbox harvest
//     + seed scan + watchdog checkpoints + SKILL.md refresh).
//   - PreToolUse → delivers pending messages from subagents (SendMessage /
//     completion notifications) by blocking the next tool call with the message,
//     mirroring Claude Code's teammate message delivery.
//   - SessionStart / SessionEnd / SubagentStart → forwarded to the inner runner.
type xunjianChatHooks struct {
	xs    *XunjianSession
	inner harness.HookRunner
}

func (h *xunjianChatHooks) PreToolUse(ctx context.Context, name string, input []byte) (bool, string, []byte) {
	if msgs := h.xs.DrainParentInbox(); len(msgs) > 0 {
		return true, "【xunjian 消息】\n" + strings.Join(msgs, "\n\n") +
			"\n（这是子 agent / 定时任务发给 team-lead 的消息；本次工具调用未执行，请先处理消息。）", nil
	}
	if h.inner != nil {
		return h.inner.PreToolUse(ctx, name, input)
	}
	return false, "", nil
}

func (h *xunjianChatHooks) PostToolUse(ctx context.Context, name string, input, result []byte, isErr bool) {
	if h.inner != nil {
		h.inner.PostToolUse(ctx, name, input, result, isErr)
	}
}

func (h *xunjianChatHooks) Stop(ctx context.Context, messages []llm.Message) (bool, []string, string) {
	if h.inner != nil {
		return h.inner.Stop(ctx, messages)
	}
	return false, nil, ""
}

func (h *xunjianChatHooks) FireSessionStart(ctx context.Context) {
	if f, ok := h.inner.(interface{ FireSessionStart(context.Context) }); ok {
		f.FireSessionStart(ctx)
	}
}

func (h *xunjianChatHooks) FireSessionEnd(ctx context.Context) {
	if f, ok := h.inner.(interface{ FireSessionEnd(context.Context) }); ok {
		f.FireSessionEnd(ctx)
	}
}

func (h *xunjianChatHooks) FireSubagentStart(ctx context.Context, agentType string) {
	if f, ok := h.inner.(interface {
		FireSubagentStart(context.Context, string)
	}); ok {
		f.FireSubagentStart(ctx, agentType)
	}
}

// FireUserPromptSubmit is called by agentcore.Session.Prompt on every chat
// turn. It runs the original hook_inject.py and returns its systemMessage as
// additional context, then appends any pending subagent messages.
func (h *xunjianChatHooks) FireUserPromptSubmit(ctx context.Context, prompt string) string {
	var parts []string
	if extra := h.xs.runUserPromptHook(ctx, prompt); extra != "" {
		parts = append(parts, extra)
	}
	if msgs := h.xs.DrainParentInbox(); len(msgs) > 0 {
		parts = append(parts, "【xunjian 子 agent 消息】\n"+strings.Join(msgs, "\n\n"))
	}
	return strings.Join(parts, "\n\n")
}

// xunjianSubagentHooks is the hook runner for a subagent session: it applies
// the guard hooks plus the subagent's own mailbox. It deliberately does NOT
// implement FireUserPromptSubmit/FireSessionStart, so agentcore does not run
// the team-lead's UserPromptSubmit hook against subagent prompts (matching
// Claude Code, where UserPromptSubmit is for user prompts only).
type xunjianSubagentHooks struct {
	inner harness.HookRunner
	sub   *XunjianSubagent
}

func (h *xunjianSubagentHooks) PreToolUse(ctx context.Context, name string, input []byte) (bool, string, []byte) {
	if msgs := h.sub.DrainMailbox(); len(msgs) > 0 {
		return true, "【xunjian 消息】\n" + strings.Join(msgs, "\n\n") +
			"\n（这是其他 agent 发给你的消息；本次工具调用未执行，请先处理消息。）", nil
	}
	if h.inner != nil {
		return h.inner.PreToolUse(ctx, name, input)
	}
	return false, "", nil
}

func (h *xunjianSubagentHooks) PostToolUse(ctx context.Context, name string, input, result []byte, isErr bool) {
	if h.inner != nil {
		h.inner.PostToolUse(ctx, name, input, result, isErr)
	}
}

func (h *xunjianSubagentHooks) Stop(ctx context.Context, messages []llm.Message) (bool, []string, string) {
	if h.inner != nil {
		return h.inner.Stop(ctx, messages)
	}
	return false, nil, ""
}

var xjTriggerRe = regexp.MustCompile(`(?i)/xunjian(?:\s+(.+))?`)

// xjDetectPrompt mirrors hook_inject.py's detect_trigger for the cases that
// need workspace handling in Go: a new session trigger (which resets the
// session dir in the original) and /xunjian stop.
func xjDetectPrompt(prompt string) (isNew, isStop bool) {
	m := xjTriggerRe.FindStringSubmatch(prompt)
	if m == nil {
		return false, false
	}
	arg := strings.ToLower(strings.TrimSpace(m[1]))
	if arg == "" {
		return true, false
	}
	if arg == "stop" || strings.HasPrefix(arg, "stop ") {
		return false, true
	}
	if arg == "refresh" {
		return false, false
	}
	return true, false
}

// runUserPromptHook executes the original hook_inject.py with the Claude Code
// hook JSON contract and returns its systemMessage, path-translated for the
// agent's workspace view. It is a no-op unless the prompt triggers /xunjian or
// the session is already active.
func (xs *XunjianSession) runUserPromptHook(ctx context.Context, prompt string) string {
	if xs.SkillDir == "" || xs.HostRoot == "" {
		return ""
	}
	active := false
	if _, err := os.Stat(filepath.Join(xs.HostRoot, "session.json")); err == nil {
		active = true
	}
	isNew, isStop := xjDetectPrompt(prompt)
	// The dedicated xunjian agent defaults to xunjian mode: a first message that
	// looks like a task (target domain/IP or recon keywords) auto-triggers
	// `/xunjian full <message>` even without the explicit /xunjian prefix.
	autoTrigger := false
	if !active && !isNew && !isStop && xs.AgentKey == "xunjian" && xunjianLooksLikeTask(prompt) {
		autoTrigger = true
		isNew = true
	}
	if !active && !isNew && !isStop {
		return ""
	}
	short := xjShortID(xs.SessionID)
	hookSDIR := filepath.Join(xjHookSessionsDir, short)

	xs.mu.Lock()
	firstHook := !xs.hookStarted
	xs.hookStarted = true
	xs.mu.Unlock()
	if isNew {
		// The original hook calls shutil.rmtree(sdir) on a new trigger; sdir is a
		// symlink to the workspace here, so rmtree is a silent no-op — do the
		// reset ourselves (keeping uploads and the skill copy).
		xjWipeWorkspace(xs.HostRoot)
	} else if active && firstHook {
		xs.markRestartIfNeeded()
	}
	_ = xunjianBootstrapWorkspace(xs.HostRoot)
	_ = xjEnsureHookSymlink(short, xs.HostRoot)
	xs.xjEnsureSubagentDirs(short)

	script := filepath.Join(xs.SkillDir, "hook_inject.py")
	hookPrompt := prompt
	if autoTrigger {
		hookPrompt = "/xunjian full " + prompt
	}
	payload := map[string]any{
		"hook_event_name": "UserPromptSubmit",
		"prompt":          hookPrompt,
		"session_id":      short,
	}
	raw := runXunjianPython(script, payload, nil, 60*time.Second)
	text := parseXunjianHookOutput(raw)

	if isStop {
		xs.StopAllSubagents()
		xs.mu.Lock()
		xs.stopped = true
		xs.parentInbox = nil
		xs.mu.Unlock()
		xs.xjStopDaemon()
		xjWipeWorkspace(xs.HostRoot)
		_ = os.Remove(hookSDIR)
	}
	if text == "" {
		return ""
	}
	_ = xunjianBootstrapWorkspace(xs.HostRoot)
	text = translateXunjianPaths(text, xs.HostRoot, xs.DisplayRoot, xs.SkillDir, hookSDIR)
	return rewriteXunjianSlots(text)
}

var (
	xjSlotLineRe = regexp.MustCompile(`槽位 scout (\d+)/10 attacker (\d+)/30`)
	xjFreeRe     = regexp.MustCompile(`scout 空(\d+) / attacker 空(\d+)`)
)

// rewriteXunjianSlots updates hook_inject.py's hardcoded 10/30 slot numbers to
// the configured limits (the original script is untouched; the authoritative
// gate is claim_with_slotcheck.py via the workspace shim).
func rewriteXunjianSlots(text string) string {
	scoutLimit, attackerLimit := xunjianLimitsOrDefault()
	if scoutLimit == 10 && attackerLimit == 30 {
		return text
	}
	m := xjSlotLineRe.FindStringSubmatch(text)
	if m == nil {
		return text
	}
	sa, _ := strconv.Atoi(m[1])
	aa, _ := strconv.Atoi(m[2])
	text = xjSlotLineRe.ReplaceAllString(text, fmt.Sprintf("槽位 scout %d/%d attacker %d/%d", sa, scoutLimit, aa, attackerLimit))
	sf := scoutLimit - sa
	if sf < 0 {
		sf = 0
	}
	af := attackerLimit - aa
	if af < 0 {
		af = 0
	}
	text = xjFreeRe.ReplaceAllString(text, fmt.Sprintf("scout 空%d / attacker 空%d", sf, af))
	return text
}

// runSubagentStopHook fires the original SubagentStop throttle hook (which
// forwards to hook_inject.py via XJ_REAL_HOOK) when a subagent finishes.
// Returns the injected systemMessage (empty when throttled or nothing to inject).
func (xs *XunjianSession) runSubagentStopHook(sub *XunjianSubagent, finalText string) string {
	if xs.SkillDir == "" || xs.HostRoot == "" {
		return ""
	}
	throttle := filepath.Join(xs.SkillDir, "deploy", "hook_dispatch_throttle.py")
	if _, err := os.Stat(throttle); err != nil {
		return ""
	}
	short := xjShortID(xs.SessionID)
	payload := map[string]any{
		"hook_event_name":        "SubagentStop",
		"session_id":             short,
		"agent_id":               sub.ID,
		"agent_type":             sub.Role,
		"last_assistant_message": finalText,
	}
	env := []string{"XJ_REAL_HOOK=" + filepath.Join(xs.SkillDir, "hook_inject.py")}
	raw := runXunjianPython(throttle, payload, env, 60*time.Second)
	text := parseXunjianHookOutput(raw)
	if text == "" {
		return ""
	}
	hookSDIR := filepath.Join(xjHookSessionsDir, short)
	return translateXunjianPaths(text, xs.HostRoot, xs.DisplayRoot, xs.SkillDir, hookSDIR)
}

var xunjianPythonWarnOnce sync.Once

func runXunjianPython(script string, payload any, extraEnv []string, timeout time.Duration) []byte {
	if script == "" {
		return nil
	}
	if _, err := os.Stat(script); err != nil {
		return nil
	}
	in, _ := json.Marshal(payload)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "python3", script)
	cmd.Stdin = bytes.NewReader(in)
	cmd.Env = append(os.Environ(), extraEnv...)
	var out bytes.Buffer
	cmd.Stdout = &out
	var errb bytes.Buffer
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		xunjianPythonWarnOnce.Do(func() {
			log.Printf("[xunjian] hook %s failed: %v: %s", filepath.Base(script), err, strings.TrimSpace(errb.String()))
		})
		return nil
	}
	return out.Bytes()
}

// parseXunjianHookOutput extracts the injected text from a Claude Code hook
// JSON output. hook_inject.py uses {"systemMessage": "..."}; we also accept
// hookSpecificOutput.additionalContext / additionalContext for compatibility.
func parseXunjianHookOutput(raw []byte) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return ""
	}
	var doc struct {
		SystemMessage string `json:"systemMessage"`
		Additional    string `json:"additionalContext"`
		Specific      struct {
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return ""
	}
	if doc.SystemMessage != "" {
		return doc.SystemMessage
	}
	if doc.Specific.AdditionalContext != "" {
		return doc.Specific.AdditionalContext
	}
	if doc.Additional != "" {
		return doc.Additional
	}
	return doc.Message
}

// translateXunjianPaths rewrites control-plane paths in hook output to the
// paths the agent sees inside its workspace (/workspace in sandbox mode).
func translateXunjianPaths(text, hostRoot, displayRoot, skillDir, hookSDIR string) string {
	if hookSDIR != "" && displayRoot != "" {
		text = strings.ReplaceAll(text, hookSDIR, displayRoot)
	}
	if hostRoot != "" && displayRoot != "" && hostRoot != displayRoot {
		text = strings.ReplaceAll(text, hostRoot, displayRoot)
	}
	// hook_inject.py hardcodes ref_base = /root/.claude/skills/xunjian; the
	// agent reads the workspace copy at <displayRoot>/.xunjian.
	if displayRoot != "" {
		wsSkill := filepath.Join(displayRoot, ".xunjian")
		text = strings.ReplaceAll(text, xjSkillLinkPath, wsSkill)
		if skillDir != "" {
			text = strings.ReplaceAll(text, skillDir, wsSkill)
		}
	}
	return text
}

// markRestartIfNeeded makes hook_inject.py emit its restart-recovery message
// on the first turn after an ARTEX process restart: the original detects a
// Claude restart by a changed conv_id, while ARTEX conversation ids are stable.
// Rewriting the stored conv_id once makes the hook see the change (its dir is
// the same /tmp/xj_sessions/<short> symlink, so no directory copy happens).
func (xs *XunjianSession) markRestartIfNeeded() {
	sf := filepath.Join(xs.HostRoot, "session.json")
	data, err := os.ReadFile(sf)
	if err != nil {
		return
	}
	var doc map[string]any
	if json.Unmarshal(data, &doc) != nil {
		return
	}
	cur, _ := doc["conv_id"].(string)
	if cur == "" || cur == xjShortID(xs.SessionID) {
		doc["conv_id"] = "prior-" + randomHex(4)
		if b, err := json.Marshal(doc); err == nil {
			_ = os.WriteFile(sf, b, 0o644)
		}
	}
}

var (
	xjDomainRe = regexp.MustCompile(`(?i)\b(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,}\b`)
	xjIPv4Re   = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}\b`)
)

// xunjianLooksLikeTask reports whether a first message to the xunjian agent
// looks like a hunt task (target domain/IP, or recon/assessment keywords). It
// is only used to auto-trigger xunjian mode for the dedicated xunjian agent.
func xunjianLooksLikeTask(prompt string) bool {
	p := strings.TrimSpace(prompt)
	if p == "" {
		return false
	}
	if xjDomainRe.MatchString(p) || xjIPv4Re.MatchString(p) {
		return true
	}
	lp := strings.ToLower(p)
	for _, kw := range []string{"评估", "渗透", "测试", "扫描", "侦察", "攻击", "资产", "漏洞", "目标", "recon", "pentest", "scan", "hunt", "audit"} {
		if strings.Contains(lp, kw) {
			return true
		}
	}
	return false
}
