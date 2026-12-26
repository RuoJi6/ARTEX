package server

import (
	"context"
	"log"
	"strconv"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/sandbox"
	"github.com/Autumn-27/artex/llmrec"
)

const xunjianTaskModeSettingPrefix = "task_xunjian_mode_"

// taskXunjianMode reports whether a task is a xunjian task: its main-agent chat
// runs the xunjian team-lead (with the hook, Agent/SendMessage/Task*/Cron*
// tools and subagents) instead of ARTEX's planner/worker mainagent.
func (s *Server) taskXunjianMode(t *Task) bool {
	if t == nil || s == nil || s.m == nil || s.m.pg == nil {
		return false
	}
	return s.m.pg.GetBool(xunjianTaskModeSettingPrefix+t.ID, false)
}

func xunjianTaskSessionID(t *Task) string { return "task-" + t.ID }

func (s *Server) markXunjianTask(t *Task) {
	if t == nil || s.m == nil || s.m.pg == nil {
		return
	}
	_ = s.m.pg.SetBool(xunjianTaskModeSettingPrefix+t.ID, true)
}

// resumeXunjianTask clears the pause flag without launching the planner/worker
// engine (xunjian tasks are driven by the main-agent chat).
func (s *Server) resumeXunjianTask(t *Task) error {
	n, err := strconv.ParseInt(t.ID, 10, 64)
	if err != nil {
		return err
	}
	if _, err := s.m.pg.Exec(`UPDATE tasks SET paused=false, pause_reason='', schedule_paused=false WHERE id=$1`, n); err != nil {
		return err
	}
	t.updateLifecycle(func(state *taskLifecycleState) {
		state.Paused = false
		state.PauseReason = ""
	})
	return nil
}

// stopXunjianTaskRuntime stops the xunjian runtime of a task (subagents + the
// task sandbox container, which kills the daemon and project processes).
func (s *Server) stopXunjianTaskRuntime(t *Task) {
	if t == nil {
		return
	}
	agent.StopXunjianSession(xunjianTaskSessionID(t))
	if mgr := sandbox.Default(); mgr != nil && mgr.Enabled() {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			_ = mgr.Stop(ctx, sandbox.Target{Scope: sandbox.ScopeTask, OwnerID: t.ID})
		}()
	}
}

// runXunjianTaskTurn runs one xunjian team-lead turn for a task: the task's
// main-agent chat is the xunjian ChatAgent (same runtime as the chat page:
// hook_inject.py, Agent/SendMessage/Task*/Cron* tools, subagents in the task
// sandbox). The caller must have set chatBusy/chatCancel; this clears them via
// finishTaskChat.
func (s *Server) runXunjianTaskTurn(t *Task, ctx context.Context, cancel context.CancelCauseFunc, seg int, agentMessage string) {
	defer s.finishTaskChat(t.ID, cancel)
	defer func() { go s.syncXunjianTask(t) }()
	// xunjian 任务是长跑型巡查：主 Agent 每轮都可以继续对话/唤醒，不能因为
	// 之前被引擎误标 done/failed/timeout 而卡在终态（UI 会禁用操作）。
	if st := t.lifecycleSnapshot().Status; st == "created" || st == "done" || st == "failed" || st == "timeout" {
		if err := s.m.SetTaskStatus(t.ID, "running"); err != nil {
			log.Printf("[xunjian-task %s] set running (was %q): %v", t.ID, st, err)
		}
	}
	ca := s.chatAgentRef()
	if eff := s.effectiveProfileForAgent("xunjian", t.LLMProfileID); eff != nil {
		if pa := s.chatAgentForProfile(*eff); pa != nil {
			ca = pa
		}
	}
	segPtr := &seg
	if ca == nil {
		s.engine.emitActivity(t, db.Activity{Worker: "mainagent", Kind: "text", IsError: true, Summary: "LLM 未就绪：请检查 系统 → LLM 配置", MainSeg: segPtr})
		return
	}
	ctx = sandbox.WithTarget(ctx, sandbox.Target{Scope: sandbox.ScopeTask, OwnerID: t.ID})
	// Attribute xunjian team-lead LLM calls to this task so the overview's token
	// stats / llm usage ledger include xunjian spend.
	ctx = llmrec.WithTaskID(ctx, t.ID)
	ctx = llmrec.WithWorker(ctx, "xunjian")
	emit := func(rec db.Activity) {
		rec.MainSeg = segPtr
		// Parent (team-lead) activities arrive as worker "xunjian" → mainagent;
		// subagent activities keep their own name (e.g. "scout-6") so the task
		// session list shows each subagent as its own session.
		if rec.Worker == "" || rec.Worker == "xunjian" {
			rec.Worker = "mainagent"
		}
		s.engine.emitActivity(t, rec)
	}
	maxTurns := s.agentMaxTurns("xunjian")
	maxDuration := time.Duration(s.agentRunSeconds("xunjian")) * time.Second
	webSearch := false
	if a, err := s.m.pg.GetAgentByKey("xunjian"); err == nil && a != nil {
		webSearch = a.WebSearch
	}
	s.engine.BeginLLMCall(t.ID)
	_, err := ca.Chat(ctx, "xunjian", xunjianTaskSessionID(t), agentMessage, maxTurns, maxDuration, webSearch, emit)
	s.engine.EndLLMCall(t.ID)
	if err != nil && ctx.Err() == nil {
		log.Printf("[xunjian-task %s] chat: %v", t.ID, err)
		s.engine.emitActivity(t, db.Activity{Worker: "mainagent", Kind: "text", IsError: true,
			Summary: "（出错：" + err.Error() + "）", Detail: err.Error(), MainSeg: segPtr})
	}
}

// wakeXunjianTask starts a new main-agent turn for an idle xunjian task when a
// background subagent / cron / slot signal has messages for the team-lead.
func (s *Server) wakeXunjianTask(taskID string) {
	if s == nil || s.m == nil {
		return
	}
	t, ok := s.m.Task(taskID)
	if !ok || t == nil || !s.taskXunjianMode(t) || s.engine.IsDeleting(t.ID) {
		return
	}
	s.chatMu.Lock()
	if s.chatBusy[t.ID] {
		s.chatMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancelCause(s.ctx)
	s.chatBusy[t.ID] = true
	s.chatCancel[t.ID] = cancel
	s.chatMu.Unlock()
	seg, _ := t.Store.CurrentMainSeg()
	msg := "[xunjian] 收到新的子 agent 消息/完成通知，请按 xunjian 协议处理。"
	go s.runXunjianTaskTurn(t, ctx, cancel, seg, msg)
}
