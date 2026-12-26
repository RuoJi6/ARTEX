package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/llmrec"
	"github.com/Autumn-27/norma/agentcore"
	"github.com/Autumn-27/norma/harness"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
	"github.com/Autumn-27/norma/transcript"
)

// XunjianSubagent is one spawned subagent (attacker / scout / dispatcher /
// slot-filler / watchdog / vanguard / emulator / fuzzer). It runs an
// agentcore.Session with the role's agents/<role>.md body as its system prompt
// and the same tool surface as the parent, mirroring Claude Code's Agent tool.
type XunjianSubagent struct {
	xs *XunjianSession

	ID          string
	Name        string
	Role        string
	Description string
	Prompt      string
	Background  bool

	Status    string // running | completed | failed | killed
	FinalText string
	Err       string
	StartTime time.Time
	EndTime   time.Time
	Reason    harness.TerminalReason

	mu      sync.Mutex
	mailbox []string
	cancel  context.CancelFunc
	done    chan struct{}

	metaPath   string
	jsonlPath  string
	resultPath string
}

func (s *XunjianSubagent) Enqueue(msg string) {
	if strings.TrimSpace(msg) == "" {
		return
	}
	s.mu.Lock()
	s.mailbox = append(s.mailbox, msg)
	s.mu.Unlock()
}

func (s *XunjianSubagent) DrainMailbox() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.mailbox) == 0 {
		return nil
	}
	out := s.mailbox
	s.mailbox = nil
	return out
}

func (s *XunjianSubagent) Stop() {
	s.mu.Lock()
	cancel := s.cancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *XunjianSubagent) touch() {
	if s.jsonlPath != "" {
		now := time.Now()
		_ = os.Chtimes(s.jsonlPath, now, now)
	}
}

// xjAgentInput is the parsed Agent tool input.
type xjAgentInput struct {
	Description     string `json:"description"`
	Prompt          string `json:"prompt"`
	SubagentType    string `json:"subagent_type"`
	AgentType       string `json:"agent_type"`
	Model           string `json:"model"`
	Name            string `json:"name"`
	RunInBackground bool   `json:"run_in_background"`
	Resume          string `json:"resume"`
}

// spawnSubagent creates and starts (or runs) a subagent. background=true runs
// it in a goroutine and returns immediately; background=false runs it to
// completion and returns the final assistant text.
func (xs *XunjianSession) spawnSubagent(parentCtx context.Context, in xjAgentInput, background bool) (*XunjianSubagent, string, error) {
	role := NormalizeXunjianRole(in.SubagentType)
	if role == "" {
		role = NormalizeXunjianRole(in.AgentType)
	}
	if role == "" {
		return nil, "", fmt.Errorf("subagent_type is required (available: %s)", xunjianRoleList())
	}
	def, err := LoadXunjianAgentDef(role)
	if err != nil {
		return nil, "", err
	}
	hostRoot, displayRoot, _, _, prov, model, tools, guard, ws, wfProxy, wfCA, bashEnv, tx, window, emit, _, _ := xs.configSnapshot()
	if prov == nil {
		return nil, "", fmt.Errorf("xunjian runtime has no LLM provider configured")
	}
	if strings.TrimSpace(in.Prompt) == "" {
		return nil, "", fmt.Errorf("prompt is required")
	}

	xs.mu.Lock()
	xs.subSeq++
	seq := xs.subSeq
	xs.mu.Unlock()
	id := fmt.Sprintf("agent-%d-%s", seq, randomHex(3))
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = fmt.Sprintf("%s-%d", role, seq)
	}

	sub := &XunjianSubagent{
		xs: xs, ID: id, Name: name, Role: role, Description: in.Description,
		Prompt: in.Prompt, Background: background, Status: "running",
		StartTime: time.Now(), done: make(chan struct{}),
	}
	subDir := filepath.Join(hostRoot, "pipeline", ".subagents")
	_ = os.MkdirAll(subDir, 0o755)
	sub.metaPath = filepath.Join(subDir, "agent-"+id+".meta.json")
	sub.jsonlPath = filepath.Join(subDir, "agent-"+id+".jsonl")
	_ = os.MkdirAll(filepath.Join(hostRoot, "pipeline", "subagent_results"), 0o755)
	sub.resultPath = filepath.Join(hostRoot, "pipeline", "subagent_results", id+".json")

	meta := map[string]any{
		"agentType": role, "customAgentType": role,
		"name": name, "description": in.Description,
		"startedAt": sub.StartTime.UTC().Format(time.RFC3339),
	}
	if b, err := json.Marshal(meta); err == nil {
		_ = os.WriteFile(sub.metaPath, b, 0o644)
	}
	firstLine, _ := json.Marshal(map[string]any{
		"type": "user",
		"message": map[string]any{
			"content": []map[string]any{{"type": "text", "text": in.Prompt}},
		},
	})
	_ = os.WriteFile(sub.jsonlPath, append(firstLine, '\n'), 0o644)

	xs.addSubagent(sub)
	go sub.touchLoop()

	sysPrompt := def.Body
	if strings.TrimSpace(sysPrompt) == "" {
		sysPrompt = "你是 xunjian 系统的 " + role + " agent。"
	}
	sysPrompt += fmt.Sprintf("\n\n---\n[xunjian runtime] 角色: %s；你的名称: %s；工作目录(SDIR): %s；SKILL_DIR: %s；会话 ID: %s。",
		role, name, displayRoot, filepath.Join(displayRoot, ".xunjian"), xs.SessionID)
	// Platform-level safety tail (same blocks renderSystem appends to every
	// ARTEX agent prompt). The CN/HK/MO red line is always-on.
	sysPrompt += "\n\n" + cnHkMoRedLineBlock
	if ProhibitedTargetsEnabled == nil || ProhibitedTargetsEnabled() {
		sysPrompt += "\n\n" + prohibitedTargetsPromptBlock
	}
	if OpsecEnabled != nil && OpsecEnabled() {
		sysPrompt += "\n\n" + opsecPromptBlock
	}

	runCtx := parentCtx
	if background {
		// Background agents outlive the chat turn that spawned them: detach from
		// the turn's cancellation while keeping its values (sandbox target, conv
		// id, RunInfo).
		runCtx = context.WithoutCancel(parentCtx)
	}
	runCtx = withXunjianRole(runCtx, role)
	runCtx, cancel := context.WithCancel(runCtx)
	sub.mu.Lock()
	sub.cancel = cancel
	sub.mu.Unlock()

	run := func() {
		defer cancel()
		defer close(sub.done)
		sub.run(runCtx, def, sysPrompt, prov, model, tools, guard, ws, wfProxy, wfCA, bashEnv, tx, window, emit, hostRoot)
	}

	if background {
		go run()
		return sub, fmt.Sprintf("Agent spawned in background: name=%s id=%s role=%s\nUse SendMessage(to='%s', message=...) to communicate; you will be notified when it completes.", name, id, role, name), nil
	}
	run()
	sub.mu.Lock()
	text, st, errStr := sub.FinalText, sub.Status, sub.Err
	sub.mu.Unlock()
	if st == "failed" && errStr != "" {
		return sub, text, fmt.Errorf("subagent %s failed: %s", name, errStr)
	}
	return sub, text, nil
}

func (s *XunjianSubagent) touchLoop() {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-t.C:
			s.touch()
		}
	}
}

func (s *XunjianSubagent) run(ctx context.Context, def xunjianAgentDef, sysPrompt string,
	prov llm.Provider, model string, tools []actool.CoreTool, guard harness.HookRunner,
	ws WebSearchOpts, wfProxy, wfCA string, bashEnv []string, tx *transcript.Store, window int,
	emit func(db.Activity), hostRoot string) {

	var reason harness.TerminalReason
	var text string
	var runErr error
	defer func() {
		s.finish(text, reason, runErr)
	}()
	// Attribute this subagent's LLM calls to the owning task (token stats on the
	// task overview read llm_usage by task_id) and to the subagent lane.
	if tid := s.xs.BoundTaskID(); tid != "" {
		ctx = llmrec.WithTaskID(ctx, tid)
		ctx = llmrec.WithWorker(ctx, s.Name)
	}

	subTools := append([]actool.CoreTool(nil), tools...)
	subHooks := &xunjianSubagentHooks{inner: guard, sub: s}
	settle := wrapupSettlement("worker", []string{"Bash"})
	opts := agentcore.Options{
		Provider:        prov,
		SystemPrompt:    []string{sysPrompt},
		Tools:           subTools,
		DisallowedTools: sandboxDisallowedTools(),
		PermissionMode:  permission.ModeBypass,
		EnableWebFetch:    true,
		WebFetchProxy:     wfProxy,
		WebFetchCACert:    wfCA,
		EnableWebSearch:   ws.Enabled && ws.Backend != "deepseek",
		WebSearchBackend:  ws.Backend,
		BraveSearchAPIKey: ws.BraveKey,
		TavilySearchAPIKey: ws.TavilyKey,
		WebSearchProxy:    ws.Proxy,
		BashEnv:           bashEnv,
		WorkingDir:        hostRoot,
		MaxDuration:       0,
		Compaction:        compactionConfig(window),
		Todos:             actool.NewTodoStore(),
		ToolOutputDir:     filepath.Join(hostRoot, "cmd-output"),
		Settlement:        settle,
		Hooks:             subHooks,
		SessionID:         s.xs.SessionID + "-" + s.ID,
	}
	if tx != nil {
		opts.Transcript = tx
	}
	sess := newAgentSession(opts)
	defer sess.Close()

	emitWrap := func(r db.Activity) {
		s.touch()
		if emit != nil {
			r.Worker = s.Name
			emit(r)
		}
	}
	text, reason, runErr = captureRunSession(ctx, sess, s.Prompt, emitWrap)
}

func (s *XunjianSubagent) finish(text string, reason harness.TerminalReason, runErr error) {
	now := time.Now()
	s.mu.Lock()
	s.EndTime = now
	s.FinalText = text
	s.Reason = reason
	if runErr != nil {
		if strings.Contains(runErr.Error(), "context canceled") || strings.Contains(runErr.Error(), "context deadline exceeded") {
			s.Status = "killed"
		} else {
			s.Status = "failed"
		}
		s.Err = runErr.Error()
	} else {
		s.Status = "completed"
	}
	s.mu.Unlock()

	if s.metaPath != "" {
		_ = os.Remove(s.metaPath)
	}
	if s.resultPath != "" {
		doc := map[string]any{
			"id": s.ID, "name": s.Name, "role": s.Role, "status": s.Status,
			"final_text": text, "error": s.Err,
			"started_at": s.StartTime.UTC().Format(time.RFC3339),
			"ended_at":   now.UTC().Format(time.RFC3339),
		}
		if b, err := json.Marshal(doc); err == nil {
			tmp := s.resultPath + ".tmp"
			if os.WriteFile(tmp, b, 0o644) == nil {
				_ = os.Rename(tmp, s.resultPath)
			}
		}
	}

	// Background subagents: fire the SubagentStop hook (original throttle →
	// hook_inject.py) and notify the team-lead. Synchronous subagents fire the
	// hook in the Agent tool so its message rides on the tool result.
	if s.Background {
		if hookMsg := s.xs.runSubagentStopHook(s, text); hookMsg != "" {
			s.xs.DeliverToParent(hookMsg)
		}
		summary := text
		if len(summary) > 2000 {
			summary = summary[:2000] + "…"
		}
		if s.Status == "failed" && s.Err != "" {
			s.xs.DeliverToParent(fmt.Sprintf("[子agent完成] %s (%s) 状态=%s 错误=%s", s.Name, s.Role, s.Status, s.Err))
		} else {
			s.xs.DeliverToParent(fmt.Sprintf("[子agent完成] %s (%s) 状态=%s\n输出: %s", s.Name, s.Role, s.Status, summary))
		}
	}
	s.xs.removeSubagent(s.ID)
	// Slot freed: signal the team-lead immediately when pending spawn requests
	// are waiting (critical-aware free-slot calculation).
	go s.xs.xjSignalSlotFree()
	log.Printf("[xunjian] subagent %s (%s) finished: status=%s reason=%s", s.Name, s.Role, s.Status, reason)
}

func xunjianRoleList() string {
	defs := XunjianAgentTypes()
	if len(defs) == 0 {
		return "(none)"
	}
	names := make([]string, 0, len(defs))
	for _, d := range defs {
		names = append(names, d.Name)
	}
	return strings.Join(names, ", ")
}
