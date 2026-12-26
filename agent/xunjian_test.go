package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/sandbox"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/transcript"
)

type xjFakeProvider struct {
	reply string
	calls int
}

func (p *xjFakeProvider) Stream(ctx context.Context, _ llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		p.calls++
		if !yield(llm.StreamEvent{Type: llm.SEMessageStart}, nil) {
			return
		}
		if !yield(llm.StreamEvent{Type: llm.SETextDelta, Text: p.reply}, nil) {
			return
		}
		if !yield(llm.StreamEvent{Type: llm.SEMessageDelta, StopReason: "end_turn"}, nil) {
			return
		}
		yield(llm.StreamEvent{Type: llm.SEMessageStop}, nil)
	}
}

func (p *xjFakeProvider) Complete(ctx context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	acc := llm.NewAccumulator()
	for ev, err := range p.Stream(ctx, req) {
		if err != nil {
			return llm.Message{}, "", llm.Usage{}, err
		}
		acc.Add(ev)
	}
	return acc.Message(), acc.StopReason, acc.Usage, nil
}

func xjTestSkillDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "skills", "xunjian"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "SKILL.md")); err != nil {
		t.Skipf("xunjian skill not present at %s", dir)
	}
	return dir
}

func TestXunjianLoadAgentDef(t *testing.T) {
	old := XunjianSkillDir
	XunjianSkillDir = xjTestSkillDir(t)
	defer func() { XunjianSkillDir = old }()

	def, err := LoadXunjianAgentDef("attacker")
	if err != nil {
		t.Fatal(err)
	}
	if def.Name != "attacker" {
		t.Fatalf("name=%q", def.Name)
	}
	if !strings.Contains(def.Body, "攻击手（Attacker）") {
		t.Fatalf("body missing role header: %.80q", def.Body)
	}
	if strings.HasPrefix(def.Body, "---") {
		t.Fatalf("frontmatter not stripped")
	}
	if _, err := LoadXunjianAgentDef("no-such-role"); err == nil {
		t.Fatal("expected error for unknown role")
	}
	if got := NormalizeXunjianRole("vanguard-apk"); got != "vanguard" {
		t.Fatalf("alias: %q", got)
	}
	types := XunjianAgentTypes()
	if len(types) < 8 {
		t.Fatalf("expected >=8 agent types, got %d", len(types))
	}
}

func TestXunjianBootstrapWorkspace(t *testing.T) {
	old := XunjianSkillDir
	XunjianSkillDir = xjTestSkillDir(t)
	defer func() { XunjianSkillDir = old }()

	ws := t.TempDir()
	if err := xunjianBootstrapWorkspace(ws); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{
		".xunjian/SKILL.md", ".xunjian/MINDSET.md", ".xunjian/REF_RECON.md",
		".xunjian/hook_inject.py", ".xunjian/agents/attacker.md",
		"bin/board_add.py", "bin/agent_slots.py", "bin/ceiling_check.sh",
		"agents/dispatcher.md",
		"pipeline/chase_queue/pending", "pipeline/msg_wal/team-lead/pending",
		"pipeline/.subagents", "findings/inbox", "reports/CRITICAL",
	} {
		if _, err := os.Stat(filepath.Join(ws, filepath.FromSlash(p))); err != nil {
			t.Errorf("missing %s: %v", p, err)
		}
	}
	// Second call must be a no-op (marker).
	if err := xunjianBootstrapWorkspace(ws); err != nil {
		t.Fatal(err)
	}
	// After a workspace reset (bin/ and agents/ removed, .xunjian kept), the
	// bootstrap must restore the mirrors even though the sync marker matches.
	if err := os.RemoveAll(filepath.Join(ws, "bin")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(ws, "agents")); err != nil {
		t.Fatal(err)
	}
	if err := xunjianBootstrapWorkspace(ws); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"bin/agent_slots.py", "agents/attacker.md"} {
		if _, err := os.Stat(filepath.Join(ws, filepath.FromSlash(p))); err != nil {
			t.Errorf("not restored after reset: %s: %v", p, err)
		}
	}
}

func TestXunjianPathHelpers(t *testing.T) {
	if got := xjSlug("/app/data/sessions/conv-1"); got != "-app-data-sessions-conv-1" {
		t.Fatalf("slug=%q", got)
	}
	if got := xjSlug("/workspace/"); got != "-workspace" {
		t.Fatalf("slug=%q", got)
	}
	if len(xjShortID("conv-1")) != 8 || xjShortID("conv-1") != xjShortID("conv-1") {
		t.Fatalf("short id unstable: %q", xjShortID("conv-1"))
	}
	if xjShortID("conv-1") == xjShortID("conv-2") {
		t.Fatal("short id collision")
	}
	cases := []struct {
		prompt       string
		wantNew, stop bool
	}{
		{"/xunjian full example.com", true, false},
		{"/xunjian", true, false},
		{"/xunjian apk foo.apk", true, false},
		{"/xunjian stop", false, true},
		{"/xunjian refresh", false, false},
		{"继续", false, false},
	}
	for _, c := range cases {
		n, s := xjDetectPrompt(c.prompt)
		if n != c.wantNew || s != c.stop {
			t.Errorf("%q: new=%v stop=%v, want %v %v", c.prompt, n, s, c.wantNew, c.stop)
		}
	}
}

func TestXunjianHookTurn1(t *testing.T) {
	old := XunjianSkillDir
	XunjianSkillDir = xjTestSkillDir(t)
	defer func() { XunjianSkillDir = old }()

	base := t.TempDir()
	sessionID := "conv-test-" + time.Now().Format("150405.000")
	hostRoot := filepath.Join(base, "sessions", sessionID)
	if err := os.MkdirAll(hostRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	xs := GetXunjianSession(sessionID)
	defer DropXunjianSession(sessionID)
	xs.Configure("xunjian", 0, hostRoot, "/workspace", XunjianSkillDir, false, sandbox.Target{}, &xjFakeProvider{}, "m", nil, nil, WebSearchOpts{}, "", "", nil, nil, 0, nil, 0, 0)
	defer os.Remove(filepath.Join(xjHookSessionsDir, xjShortID(sessionID)))

	out := xs.runUserPromptHook(context.Background(), "/xunjian full example.com")
	if !strings.Contains(out, "Turn 1 初始化") {
		t.Fatalf("turn 1 setup missing: %.200q", out)
	}
	if !strings.Contains(out, "/workspace") {
		t.Fatalf("paths not translated to /workspace: %.200q", out)
	}
	if strings.Contains(out, hostRoot) {
		t.Fatalf("host path leaked: %.200q", out)
	}
	if _, err := os.Stat(filepath.Join(hostRoot, "session.json")); err != nil {
		t.Fatalf("session.json not created: %v", err)
	}
	// Turn 2+ should inject the status line.
	out2 := xs.runUserPromptHook(context.Background(), "继续")
	if !strings.Contains(out2, "[XJ:full T:2") {
		t.Fatalf("turn 2 status line missing: %.200q", out2)
	}
	// Stop wipes the workspace and removes the symlink.
	_ = xs.runUserPromptHook(context.Background(), "/xunjian stop")
	if _, err := os.Stat(filepath.Join(hostRoot, "session.json")); err == nil {
		t.Fatal("session.json should be removed on stop")
	}
	if _, err := os.Lstat(filepath.Join(xjHookSessionsDir, xjShortID(sessionID))); err == nil {
		t.Fatal("hook symlink should be removed on stop")
	}
}

func TestXunjianTasksAndCrons(t *testing.T) {
	ws := t.TempDir()
	xs := GetXunjianSession("conv-tasks-" + time.Now().Format("150405.000"))
	defer DropXunjianSession(xs.SessionID)
	xs.Configure("xunjian", 0, ws, ws, "", false, sandbox.Target{}, nil, "", nil, nil, WebSearchOpts{}, "", "", nil, nil, 0, nil, 0, 0)

	task := xs.TaskCreate("recon example.com", "spawn 45 scouts", "reconning")
	if task.ID != "1" {
		t.Fatalf("task id=%q", task.ID)
	}
	if _, ok := xs.TaskUpdate("1", map[string]any{"status": "in_progress", "owner": "team-lead"}); !ok {
		t.Fatal("update failed")
	}
	list := xs.TaskList()
	if len(list) != 1 || list[0].Status != "in_progress" || list[0].Owner != "team-lead" {
		t.Fatalf("list=%+v", list)
	}
	if _, ok := xs.TaskUpdate("1", map[string]any{"status": "deleted"}); !ok {
		t.Fatal("delete failed")
	}
	if len(xs.TaskList()) != 0 {
		t.Fatal("task not deleted")
	}

	if _, err := parseCronExpr("bad"); err == nil {
		t.Fatal("expected cron parse error")
	}
	ce, err := parseCronExpr("2-59/2 * * * *")
	if err != nil {
		t.Fatal(err)
	}
	if !ce.match(time.Date(2026, 1, 1, 10, 2, 0, 0, time.UTC)) {
		t.Fatal("minute 2 should match")
	}
	if ce.match(time.Date(2026, 1, 1, 10, 3, 0, 0, time.UTC)) {
		t.Fatal("minute 3 should not match")
	}
	c, err := xs.CronCreate("2-59/2 * * * *", "守夜人查岗", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(xs.CronList()) != 1 {
		t.Fatal("cron not stored")
	}
	if !xs.CronDelete(c.ID) || len(xs.CronList()) != 0 {
		t.Fatal("cron delete failed")
	}
}

func TestXunjianSendMessageParentAndWAL(t *testing.T) {
	ws := t.TempDir()
	xs := GetXunjianSession("conv-msg-" + time.Now().Format("150405.000"))
	defer DropXunjianSession(xs.SessionID)
	xs.Configure("xunjian", 0, ws, ws, "", false, sandbox.Target{}, nil, "", nil, nil, WebSearchOpts{}, "", "", nil, nil, 0, nil, 0, 0)

	tool := xs.toolSendMessage()
	in, _ := json.Marshal(map[string]any{"to": "team-lead", "message": "hello"})
	res, err := tool.Call(context.Background(), in, nil)
	if err != nil || res.IsError {
		t.Fatalf("call: %v %v", err, res.IsError)
	}
	if got := xs.DrainParentInbox(); len(got) != 1 || !strings.Contains(got[0], "hello") {
		t.Fatalf("parent inbox=%v", got)
	}
	in, _ = json.Marshal(map[string]any{"to": "dispatcher", "message": map[string]any{"type": "dimension_complete"}})
	res, err = tool.Call(context.Background(), in, nil)
	if err != nil || res.IsError {
		t.Fatalf("call: %v %v", err, res.IsError)
	}
	matches, _ := filepath.Glob(filepath.Join(ws, "pipeline", "msg_wal", "dispatcher", "pending", "direct_*.json"))
	if len(matches) != 1 {
		t.Fatalf("WAL files=%v", matches)
	}
}

func TestXunjianAgentToolSyncSubagent(t *testing.T) {
	old := XunjianSkillDir
	XunjianSkillDir = xjTestSkillDir(t)
	defer func() { XunjianSkillDir = old }()

	ws := t.TempDir()
	if err := xunjianBootstrapWorkspace(ws); err != nil {
		t.Fatal(err)
	}
	prov := &xjFakeProvider{reply: "subagent done: 42"}
	xs := GetXunjianSession("conv-agent-" + time.Now().Format("150405.000"))
	defer DropXunjianSession(xs.SessionID)
	xs.Configure("xunjian", 0, ws, ws, XunjianSkillDir, false, sandbox.Target{}, prov, "m", xs.XunjianTools(), nil, WebSearchOpts{}, "", "", nil, nil, 0, nil, 0, 0)

	tool := xs.toolAgent()
	in, _ := json.Marshal(map[string]any{
		"subagent_type": "attacker",
		"prompt":        "SDIR: " + ws + "\nTASK_FILE: " + filepath.Join(ws, "pipeline", "chase_queue", "processing", "x.queue.json"),
		"description":   "test attacker",
	})
	res, err := tool.Call(withXunjianRole(context.Background(), "scout"), in, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("agent tool error: %s", res.Flatten())
	}
	if !strings.Contains(res.Flatten(), "subagent done: 42") {
		t.Fatalf("unexpected result: %.200q", res.Flatten())
	}
	if prov.calls == 0 {
		t.Fatal("provider not called")
	}
	// Result file written; meta removed after completion.
	results, _ := filepath.Glob(filepath.Join(ws, "pipeline", "subagent_results", "*.json"))
	if len(results) != 1 {
		t.Fatalf("result files=%v", results)
	}
	metas, _ := filepath.Glob(filepath.Join(ws, "pipeline", ".subagents", "*.meta.json"))
	if len(metas) != 0 {
		t.Fatalf("meta should be removed after completion: %v", metas)
	}
}

func TestXunjianAgentToolBackground(t *testing.T) {
	old := XunjianSkillDir
	XunjianSkillDir = xjTestSkillDir(t)
	defer func() { XunjianSkillDir = old }()

	ws := t.TempDir()
	if err := xunjianBootstrapWorkspace(ws); err != nil {
		t.Fatal(err)
	}
	prov := &xjFakeProvider{reply: "bg done"}
	xs := GetXunjianSession("conv-bg-" + time.Now().Format("150405.000"))
	defer DropXunjianSession(xs.SessionID)
	xs.Configure("xunjian", 0, ws, ws, XunjianSkillDir, false, sandbox.Target{}, prov, "m", xs.XunjianTools(), nil, WebSearchOpts{}, "", "", nil, nil, 0, nil, 0, 0)

	tool := xs.toolAgent()
	in, _ := json.Marshal(map[string]any{
		"subagent_type": "scout",
		"prompt":        "SDIR: " + ws,
		"name":          "scout-test",
	})
	res, err := tool.Call(context.Background(), in, nil)
	if err != nil || res.IsError {
		t.Fatalf("agent tool: %v %v %s", err, res.IsError, res.Flatten())
	}
	if !strings.Contains(res.Flatten(), "background") {
		t.Fatalf("expected background spawn message: %.200q", res.Flatten())
	}
	// Wait for the goroutine to finish and deliver a completion message.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if msgs := xs.DrainParentInbox(); len(msgs) > 0 {
			found := false
			for _, m := range msgs {
				if strings.Contains(m, "bg done") || strings.Contains(m, "子agent完成") {
					found = true
				}
			}
			if found {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("background completion notification not delivered")
}

type xjScriptedProvider struct {
	mu    sync.Mutex
	steps []llm.Message
	calls int
	reqs  []llm.CompletionRequest
}

func (p *xjScriptedProvider) next(req llm.CompletionRequest) (llm.Message, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reqs = append(p.reqs, req)
	isSub := false
	for _, sys := range req.System {
		if strings.Contains(sys, "攻击手（Attacker）") {
			isSub = true
		}
	}
	if isSub {
		return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{llm.TextBlock("subagent finished")}}, "end_turn"
	}
	i := p.calls
	p.calls++
	if i < len(p.steps) {
		msg := p.steps[i]
		stop := "end_turn"
		if len(msg.ToolUses()) > 0 {
			stop = "tool_use"
		}
		return msg, stop
	}
	return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{llm.TextBlock("done")}}, "end_turn"
}

func (p *xjScriptedProvider) Stream(ctx context.Context, req llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		msg, stop := p.next(req)
		if !yield(llm.StreamEvent{Type: llm.SEMessageStart}, nil) {
			return
		}
		for _, b := range msg.Content {
			switch b.Type {
			case llm.BlockToolUse:
				if !yield(llm.StreamEvent{Type: llm.SEToolUseStart, ToolID: b.ID, ToolName: b.Name}, nil) {
					return
				}
				if !yield(llm.StreamEvent{Type: llm.SEToolInputJSON, Text: string(b.Input)}, nil) {
					return
				}
			default:
				if !yield(llm.StreamEvent{Type: llm.SETextDelta, Text: b.Text}, nil) {
					return
				}
			}
		}
		if !yield(llm.StreamEvent{Type: llm.SEMessageDelta, StopReason: stop}, nil) {
			return
		}
		yield(llm.StreamEvent{Type: llm.SEMessageStop}, nil)
	}
}

func (p *xjScriptedProvider) Complete(ctx context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	msg, stop := p.next(req)
	return msg, stop, llm.Usage{}, nil
}

func TestXunjianChatAgentWiring(t *testing.T) {
	oldSkill := XunjianSkillDir
	oldEnabled := XunjianEnabledFor
	oldData := XunjianDataDir
	XunjianSkillDir = xjTestSkillDir(t)
	XunjianDataDir = t.TempDir()
	XunjianEnabledFor = func(k string) bool { return k == "xunjian" }
	defer func() {
		XunjianSkillDir = oldSkill
		XunjianEnabledFor = oldEnabled
		XunjianDataDir = oldData
	}()

	agentInput, _ := json.Marshal(map[string]any{
		"subagent_type": "attacker",
		"prompt":        "SDIR: test\n做测试",
		"description":   "test attacker",
	})
	prov := &xjScriptedProvider{steps: []llm.Message{
		{Role: llm.RoleAssistant, Content: []llm.ContentBlock{{Type: llm.BlockToolUse, ID: "tu-1", Name: "Agent", Input: agentInput}}},
		{Role: llm.RoleAssistant, Content: []llm.ContentBlock{llm.TextBlock("team-lead finished")}},
	}}
	dir := t.TempDir()
	store := transcript.NewStore(filepath.Join(dir, "transcripts"))
	chat := NewChatAgent(prov, "fixture", dir, store, 100000)
	chat.SetNonStreaming(func() bool { return true })

	sessionID := "conv-wiring-" + time.Now().Format("150405.000")
	defer DropXunjianSession(sessionID)
	var activities []db.Activity
	text, err := chat.Chat(context.Background(), "xunjian", sessionID, "/xunjian full example.com", 10, time.Minute, false, func(a db.Activity) {
		activities = append(activities, a)
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "team-lead finished") {
		t.Fatalf("final text=%q", text)
	}
	// The hook must have injected the Turn 1 setup into the first request.
	if len(prov.reqs) == 0 {
		t.Fatal("provider not called")
	}
	foundSetup := false
	for _, m := range prov.reqs[0].Messages {
		if strings.Contains(m.Text(), "Turn 1 初始化") {
			foundSetup = true
		}
	}
	if !foundSetup {
		t.Fatal("hook Turn 1 setup not injected into the model context")
	}
	// The Agent tool must have run a subagent (its result file exists). The
	// team-lead's spawn is background, so wait briefly for the goroutine.
	ws := filepath.Join(dir, "sessions", sessionID)
	deadline := time.Now().Add(5 * time.Second)
	var results []string
	for time.Now().Before(deadline) {
		results, _ = filepath.Glob(filepath.Join(ws, "pipeline", "subagent_results", "*.json"))
		if len(results) == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(results) != 1 {
		t.Fatalf("subagent result files=%v", results)
	}
	// Workspace bootstrap + hook session state.
	if _, err := os.Stat(filepath.Join(ws, "session.json")); err != nil {
		t.Fatalf("session.json missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(ws, ".xunjian", "SKILL.md")); err != nil {
		t.Fatalf("skill copy missing: %v", err)
	}
	// Tool list sent to the model must include the xunjian tools.
	toolNames := map[string]bool{}
	for _, ts := range prov.reqs[0].Tools {
		toolNames[ts.Name] = true
	}
	for _, want := range []string{"Agent", "SendMessage", "TaskCreate", "TaskList", "CronCreate"} {
		if !toolNames[want] {
			t.Errorf("tool %q not exposed to xunjian agent (tools=%v)", want, toolNames)
		}
	}
	// Clean up the hook symlink created for this session.
	_ = os.Remove(filepath.Join(xjHookSessionsDir, xjShortID(sessionID)))
}

func TestXunjianRestartDetection(t *testing.T) {
	old := XunjianSkillDir
	XunjianSkillDir = xjTestSkillDir(t)
	defer func() { XunjianSkillDir = old }()

	base := t.TempDir()
	sessionID := "conv-restart-" + time.Now().Format("150405.000")
	hostRoot := filepath.Join(base, "sessions", sessionID)
	if err := os.MkdirAll(hostRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	xs := GetXunjianSession(sessionID)
	xs.Configure("xunjian", 0, hostRoot, "/workspace", XunjianSkillDir, false, sandbox.Target{}, &xjFakeProvider{}, "m", nil, nil, WebSearchOpts{}, "", "", nil, nil, 0, nil, 0, 0)
	// Turn 1: new trigger.
	if out := xs.runUserPromptHook(context.Background(), "/xunjian full example.com"); !strings.Contains(out, "Turn 1 初始化") {
		t.Fatalf("turn1 missing: %.100q", out)
	}
	// Simulate an ARTEX process restart: drop the in-process session and start a
	// fresh one for the same workspace.
	DropXunjianSession(sessionID)
	xs2 := GetXunjianSession(sessionID)
	xs2.Configure("xunjian", 0, hostRoot, "/workspace", XunjianSkillDir, false, sandbox.Target{}, &xjFakeProvider{}, "m", nil, nil, WebSearchOpts{}, "", "", nil, nil, 0, nil, 0, 0)
	defer DropXunjianSession(sessionID)
	defer os.Remove(filepath.Join(xjHookSessionsDir, xjShortID(sessionID)))
	out := xs2.runUserPromptHook(context.Background(), "继续")
	if !strings.Contains(out, "会话重启") {
		t.Fatalf("restart message missing: %.200q", out)
	}
	// A second turn in the same process must not report a restart again.
	out2 := xs2.runUserPromptHook(context.Background(), "继续")
	if strings.Contains(out2, "会话重启") {
		t.Fatalf("unexpected restart message on turn 2: %.200q", out2)
	}
}

func TestXunjianLimitRewriteAndShim(t *testing.T) {
	old := XunjianLimits
	XunjianLimits = func() (int, int) { return 10, 20 }
	defer func() { XunjianLimits = old }()

	in := "[XJ:full T:2 FB:0F/0A/0C | ⚡x]\n槽位 scout 3/10 attacker 5/30 | 空槽催补: scout 空7 / attacker 空25"
	out := rewriteXunjianSlots(in)
	if !strings.Contains(out, "槽位 scout 3/10 attacker 5/20") {
		t.Fatalf("slot line not rewritten: %q", out)
	}
	if !strings.Contains(out, "scout 空7 / attacker 空15") {
		t.Fatalf("free numbers not rewritten: %q", out)
	}
	if env := xunjianLimitEnv(); len(env) != 3 || env[0] != "XJ_SCOUT_LIMIT=10" || env[1] != "XJ_ATTACKER_LIMIT=20" || env[2] != "XJ_CRITICAL_ATTACKER_LIMIT=30" {
		t.Fatalf("limit env=%v", env)
	}

	oldSkill := XunjianSkillDir
	XunjianSkillDir = xjTestSkillDir(t)
	defer func() { XunjianSkillDir = oldSkill }()
	ws := t.TempDir()
	if err := xunjianBootstrapWorkspace(ws); err != nil {
		t.Fatal(err)
	}
	shim, err := os.ReadFile(filepath.Join(ws, "bin", "claim_with_slotcheck.py"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(shim), "XJ_ATTACKER_LIMIT") || !strings.Contains(string(shim), "XJ_CRITICAL_ATTACKER_LIMIT") {
		t.Fatalf("claim shim missing limit override: %.100q", string(shim))
	}
	orig, err := os.ReadFile(filepath.Join(ws, ".xunjian", "bin", "claim_with_slotcheck.py"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(orig), "ATTACKER_LIMIT = 30") {
		t.Fatalf("original claim script was modified")
	}
}

func TestXunjianAutoTriggerForXunjianAgent(t *testing.T) {
	old := XunjianSkillDir
	XunjianSkillDir = xjTestSkillDir(t)
	defer func() { XunjianSkillDir = old }()

	base := t.TempDir()
	sessionID := "conv-auto-" + time.Now().Format("150405.000")
	hostRoot := filepath.Join(base, "sessions", sessionID)
	if err := os.MkdirAll(hostRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	xs := GetXunjianSession(sessionID)
	defer DropXunjianSession(sessionID)
	defer os.Remove(filepath.Join(xjHookSessionsDir, xjShortID(sessionID)))
	xs.Configure("xunjian", 0, hostRoot, "/workspace", XunjianSkillDir, false, sandbox.Target{}, &xjFakeProvider{}, "m", nil, nil, WebSearchOpts{}, "", "", nil, nil, 0, nil, 0, 0)

	// First message without /xunjian but with a target domain → auto-trigger.
	out := xs.runUserPromptHook(context.Background(), "全面评估 cambodiapost.com.kh 重点挖掘RCE漏洞")
	if !strings.Contains(out, "Turn 1 初始化") {
		t.Fatalf("auto-trigger did not inject Turn 1 setup: %.200q", out)
	}
	if _, err := os.Stat(filepath.Join(hostRoot, "user_task.txt")); err != nil {
		t.Fatalf("user_task.txt missing: %v", err)
	}
	// The saved task text must be the user's message (without the synthetic prefix).
	task, _ := os.ReadFile(filepath.Join(hostRoot, "user_task.txt"))
	if !strings.Contains(string(task), "cambodiapost.com.kh") || strings.HasPrefix(string(task), "/xunjian") {
		t.Fatalf("user_task.txt=%q", string(task))
	}

	// A non-xunjian agent key must NOT auto-trigger.
	base2 := t.TempDir()
	sid2 := "conv-auto2-" + time.Now().Format("150405.000")
	hr2 := filepath.Join(base2, "sessions", sid2)
	_ = os.MkdirAll(hr2, 0o755)
	xs2 := GetXunjianSession(sid2)
	defer DropXunjianSession(sid2)
	defer os.Remove(filepath.Join(xjHookSessionsDir, xjShortID(sid2)))
	xs2.Configure("pentest", 0, hr2, "/workspace", XunjianSkillDir, false, sandbox.Target{}, &xjFakeProvider{}, "m", nil, nil, WebSearchOpts{}, "", "", nil, nil, 0, nil, 0, 0)
	if out2 := xs2.runUserPromptHook(context.Background(), "全面评估 cambodiapost.com.kh"); out2 != "" {
		t.Fatalf("pentest agent should not auto-trigger: %.100q", out2)
	}
}

func TestXunjianSlotSnapshotAndSignal(t *testing.T) {
	oldSkill := XunjianSkillDir
	oldLimits := XunjianLimits
	oldCrit := XunjianCriticalLimit
	XunjianSkillDir = xjTestSkillDir(t)
	XunjianLimits = func() (int, int) { return 10, 20 }
	XunjianCriticalLimit = func() int { return 30 }
	defer func() {
		XunjianSkillDir = oldSkill
		XunjianLimits = oldLimits
		XunjianCriticalLimit = oldCrit
	}()

	ws := t.TempDir()
	if err := xunjianBootstrapWorkspace(ws); err != nil {
		t.Fatal(err)
	}
	// 20 regular + 25 critical running attackers, 10 scouts.
	xs := GetXunjianSession("conv-slot-" + time.Now().Format("150405.000"))
	defer DropXunjianSession(xs.SessionID)
	xs.Configure("xunjian", 0, ws, ws, XunjianSkillDir, false, sandbox.Target{}, &xjFakeProvider{}, "m", nil, nil, WebSearchOpts{}, "", "", nil, nil, 0, nil, 0, 0)
	if err := os.WriteFile(filepath.Join(ws, "session.json"), []byte(`{"mode":"full","conv_id":"x"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	xs.mu.Lock()
	for i := 0; i < 10; i++ {
		s := &XunjianSubagent{ID: fmt.Sprintf("s%d", i), Name: fmt.Sprintf("scout-%d", i), Role: "scout", Status: "running", Prompt: "TASK_FILE: /workspace/pipeline/scout_queue/processing/x.queue.json"}
		xs.subagents[s.ID] = s
		xs.subOrder = append(xs.subOrder, s.ID)
	}
	for i := 0; i < 20; i++ {
		s := &XunjianSubagent{ID: fmt.Sprintf("r%d", i), Name: fmt.Sprintf("atk-r%d", i), Role: "attacker", Status: "running", Prompt: "TASK_FILE: /workspace/pipeline/chase_queue/processing/normal.queue.json"}
		xs.subagents[s.ID] = s
		xs.subOrder = append(xs.subOrder, s.ID)
	}
	for i := 0; i < 25; i++ {
		s := &XunjianSubagent{ID: fmt.Sprintf("c%d", i), Name: fmt.Sprintf("atk-c%d", i), Role: "attacker", Status: "running", Prompt: "TASK_FILE: /workspace/pipeline/chase_queue/processing/P0_crit.queue.json"}
		xs.subagents[s.ID] = s
		xs.subOrder = append(xs.subOrder, s.ID)
	}
	xs.mu.Unlock()
	// one pending spawn request
	if err := os.WriteFile(filepath.Join(ws, "pipeline", "spawn_requests", "pending", "attacker_x.spawn.json"), []byte(`{"task_file":"/workspace/pipeline/chase_queue/processing/P0_new.queue.json","severity":"critical","critical_bypass":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	sf, rf, cf, pending := xs.xjSlotSnapshot()
	if sf != 0 || rf != 0 || cf != 5 || pending != 1 {
		t.Fatalf("snapshot scout=%d regular=%d critical=%d pending=%d, want 0/0/5/1", sf, rf, cf, pending)
	}
	xs.xjSignalSlotFree()
	files, _ := filepath.Glob(filepath.Join(ws, "pipeline", "msg_wal", "team-lead", "pending", "slot_free_*.json"))
	if len(files) != 1 {
		t.Fatalf("slot_free WAL not written: %v", files)
	}
	// Fill the critical slots → no free slot → no new signal after clearing.
	xs.mu.Lock()
	for i := 25; i < 30; i++ {
		s := &XunjianSubagent{ID: fmt.Sprintf("c%d", i), Name: fmt.Sprintf("atk-c%d", i), Role: "attacker", Status: "running", Prompt: "TASK_FILE: /workspace/pipeline/chase_queue/processing/P0_crit.queue.json"}
		xs.subagents[s.ID] = s
		xs.subOrder = append(xs.subOrder, s.ID)
	}
	xs.mu.Unlock()
	os.Remove(files[0])
	xs.xjSignalSlotFree()
	files2, _ := filepath.Glob(filepath.Join(ws, "pipeline", "msg_wal", "team-lead", "pending", "slot_free_*.json"))
	if len(files2) != 0 {
		t.Fatalf("unexpected slot_free when full: %v", files2)
	}
}

func TestXunjianStopSessionClean(t *testing.T) {
	oldSkill := XunjianSkillDir
	XunjianSkillDir = xjTestSkillDir(t)
	defer func() { XunjianSkillDir = oldSkill }()

	ws := t.TempDir()
	xs := GetXunjianSession("conv-stop-" + time.Now().Format("150405.000"))
	defer DropXunjianSession(xs.SessionID)
	xs.Configure("xunjian", 0, ws, ws, XunjianSkillDir, false, sandbox.Target{}, &xjFakeProvider{}, "m", nil, nil, WebSearchOpts{}, "", "", nil, nil, 0, nil, 0, 0)

	cancelled := false
	sub := &XunjianSubagent{ID: "a1", Name: "scout-1", Role: "scout", Status: "running", Prompt: "TASK_FILE: /workspace/pipeline/scout_queue/processing/x.queue.json"}
	sub.cancel = func() { cancelled = true }
	xs.addSubagent(sub)
	xs.EnqueueParent("pending")

	StopXunjianSession(xs.SessionID)
	if !cancelled {
		t.Fatal("running subagent was not cancelled by StopXunjianSession")
	}
	if xs.HasPendingParentMessages() {
		t.Fatal("parent inbox not cleared on stop")
	}
	xs.mu.Lock()
	stopped := xs.stopped
	xs.mu.Unlock()
	if !stopped {
		t.Fatal("session not marked stopped")
	}
	// Messages must not be delivered (or wake the conversation) while stopped.
	xs.DeliverToParent("hello")
	if xs.HasPendingParentMessages() {
		t.Fatal("DeliverToParent enqueued while stopped")
	}
	// A new turn resumes the session.
	xs.Configure("xunjian", 0, ws, ws, XunjianSkillDir, false, sandbox.Target{}, &xjFakeProvider{}, "m", nil, nil, WebSearchOpts{}, "", "", nil, nil, 0, nil, 0, 0)
	xs.mu.Lock()
	stopped = xs.stopped
	xs.mu.Unlock()
	if stopped {
		t.Fatal("Configure should resume the session")
	}
	xs.DeliverToParent("hello")
	if !xs.HasPendingParentMessages() {
		t.Fatal("DeliverToParent should work after resume")
	}
}

func TestXunjianSubagentCriticalDetection(t *testing.T) {
	ws := t.TempDir()
	xs := &XunjianSession{HostRoot: ws}
	_ = os.MkdirAll(filepath.Join(ws, "pipeline", "chase_queue", "processing"), 0o755)
	_ = os.WriteFile(filepath.Join(ws, "pipeline", "chase_queue", "processing", "crit.queue.json"), []byte(`{"severity":"critical"}`), 0o644)
	_ = os.WriteFile(filepath.Join(ws, "pipeline", "chase_queue", "processing", "norm.queue.json"), []byte(`{"severity":"high"}`), 0o644)

	cases := []struct {
		prompt string
		want   bool
	}{
		{"TASK_FILE: /workspace/pipeline/chase_queue/processing/P0_abc.queue.json", true},
		{"TASK_FILE: /workspace/pipeline/chase_queue/processing/crit.queue.json", true},
		{"TASK_FILE: /workspace/pipeline/chase_queue/processing/norm.queue.json", false},
		{"no task file", false},
	}
	for _, c := range cases {
		sub := &XunjianSubagent{Prompt: c.prompt}
		if got := xs.xjSubagentIsCritical(sub); got != c.want {
			t.Errorf("prompt %q critical=%v, want %v", c.prompt, got, c.want)
		}
	}
}
