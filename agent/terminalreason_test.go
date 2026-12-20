package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/agentcore"
	"github.com/Autumn-27/norma/harness"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/permission"
	"github.com/Autumn-27/norma/tool"
)

func TestReasonHintCoversEveryTerminalReason(t *testing.T) {
	all := []harness.TerminalReason{
		harness.ReasonCompleted, harness.ReasonBlockingLimit, harness.ReasonImageError,
		harness.ReasonModelError, harness.ReasonAbortedStreaming, harness.ReasonAbortedTools,
		harness.ReasonPromptTooLong, harness.ReasonStopHookPrevented, harness.ReasonHookStopped,
		harness.ReasonMaxTurns, harness.ReasonTimeout,
	}
	for _, reason := range all {
		if strings.TrimSpace(reasonHint[reason]) == "" {
			t.Errorf("terminal reason %q has no explanation", reason)
		}
	}
}

func TestAbortCausePropagatesThroughRunContextChain(t *testing.T) {
	type key struct{}
	execCtx, cancelExec := context.WithCancelCause(context.Background())
	workCtx, cancelWork := context.WithCancelCause(execCtx)
	defer cancelWork(nil)
	valued := context.WithValue(workCtx, key{}, "task-1")
	runCtx, cancelRun := context.WithTimeoutCause(valued, time.Hour, AbortRunHardTimeout)
	defer cancelRun()

	cancelExec(AbortPausedByUser)
	code, _, text, ok := AbortReason(runCtx)
	if !ok || code != "paused_by_user" {
		t.Fatalf("code=%q ok=%v, want paused_by_user", code, ok)
	}
	if !strings.Contains(text, "frontier") {
		t.Fatalf("cause detail did not propagate: %q", text)
	}
}

func TestAbortReasonFallbacks(t *testing.T) {
	if _, _, _, ok := AbortReason(context.Background()); ok {
		t.Fatal("live context must not report an abort reason")
	}
	plain, cancel := context.WithCancel(context.Background())
	cancel()
	if code, _, _, ok := AbortReason(plain); !ok || code != "canceled_no_cause" {
		t.Fatalf("code=%q ok=%v, want canceled_no_cause", code, ok)
	}
	timed, cancelTimed := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancelTimed()
	<-timed.Done()
	if code, _, _, _ := AbortReason(timed); code != "deadline_exceeded" {
		t.Fatalf("code=%q, want deadline_exceeded", code)
	}
}

func TestTerminalTextAbortedNamesCauseAndHangingTool(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(AbortKilledByPlanner)
	trace := &runTrace{startedAt: time.Now().Add(-90 * time.Second)}
	trace.start("tu_1", "Bash", `{"command":"nmap -p- 10.0.0.1"}`)
	term := &harness.Terminal{
		Reason: harness.ReasonAbortedTools,
		Err:    context.Canceled,
		Turns:  7,
		Usage:  llm.Usage{InputTokens: 1200, OutputTokens: 340},
	}
	summary, detail := terminalText(ctx, term, trace)
	if !strings.Contains(summary, "规划者") || strings.Contains(summary, "\n") {
		t.Fatalf("unexpected summary: %q", summary)
	}
	for _, want := range []string{"killed_by_planner", "aborted_tools", "7 轮", "Bash", "未返回结果", "1200"} {
		if !strings.Contains(detail, want) {
			t.Errorf("detail missing %q:\n%s", want, detail)
		}
	}
}

func TestTerminalTextDirectContextCancellationKeepsCause(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(AbortChatStoppedByUser)
	summary, detail := terminalText(ctx, &harness.Terminal{Err: context.Canceled}, &runTrace{startedAt: time.Now()})
	if !strings.Contains(summary, "用户停止") || !strings.Contains(detail, "chat_stopped_by_user") {
		t.Fatalf("direct context cancellation lost cause: %q\n%s", summary, detail)
	}
	if !strings.Contains(detail, "context_canceled") {
		t.Fatalf("missing synthesized terminal label: %s", detail)
	}
}

func TestTerminalTextAbortedPreservesPartialOutput(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(AbortPausedByUser)
	summary, detail := terminalText(ctx, &harness.Terminal{
		Reason: harness.ReasonAbortedStreaming,
		Text:   "已经生成的半段回答",
	}, &runTrace{startedAt: time.Now()})
	if !strings.Contains(summary, "用户暂停") {
		t.Fatalf("abort summary lost cause: %q", summary)
	}
	if !strings.Contains(detail, "已经生成的半段回答") {
		t.Fatalf("abort detail lost partial output: %s", detail)
	}
}

func TestTerminalTextCompletedToolNotBlamed(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(AbortShutdown)
	trace := &runTrace{startedAt: time.Now()}
	trace.start("tu_1", "Read", `{"path":"/etc/hosts"}`)
	trace.done("tu_1")
	_, detail := terminalText(ctx, &harness.Terminal{Reason: harness.ReasonAbortedStreaming}, trace)
	if strings.Contains(detail, "未返回结果") || !strings.Contains(detail, "已正常返回") {
		t.Fatalf("completed tool was blamed:\n%s", detail)
	}
}

func TestTerminalTextSyntheticInterruptedToolNotMarkedNormal(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(AbortPausedByProxy)
	trace := &runTrace{startedAt: time.Now().Add(-10 * time.Second)}
	trace.start("tu_1", "Bash", `{"command":"nuclei -u https://target"}`)
	trace.interrupt("tu_1")

	_, detail := terminalText(ctx, &harness.Terminal{
		Reason: harness.ReasonAbortedTools,
		Err:    context.Canceled,
		Turns:  5,
	}, trace)
	if strings.Contains(detail, "已正常返回") {
		t.Fatalf("interrupted tool must not render as 已正常返回:\n%s", detail)
	}
	for _, want := range []string{"Bash", "执行被中断，未正常完成", "nuclei -u https://target"} {
		if !strings.Contains(detail, want) {
			t.Errorf("detail missing %q:\n%s", want, detail)
		}
	}

	// Parallel tools: tu_2 finishes normally while tu_1 is interrupted.
	par := &runTrace{startedAt: time.Now().Add(-5 * time.Second)}
	par.start("tu_1", "Bash", `{"command":"sleep 60"}`)
	par.start("tu_2", "Read", `{"path":"/etc/hosts"}`)
	par.done("tu_2")
	par.interrupt("tu_1")
	_, parDetail := terminalText(ctx, &harness.Terminal{Reason: harness.ReasonAbortedTools, Err: context.Canceled}, par)
	if strings.Contains(parDetail, "已正常返回") || !strings.Contains(parDetail, "Bash") || !strings.Contains(parDetail, "执行被中断，未正常完成") {
		t.Fatalf("parallel interrupted tool was misreported:\n%s", parDetail)
	}
}

func TestCaptureRunSyntheticToolInterruptDisplay(t *testing.T) {
	for _, tc := range []struct {
		name               string
		ignoreCtxUntilDone bool
	}{
		// Tool stays blocked past cancel so norma's drainSynthetic emits
		// "tool execution interrupted" (IsError: true).
		{name: "drain_synthetic", ignoreCtxUntilDone: true},
		// Tool returns context.Canceled itself on cancel.
		{name: "tool_returns_canceled", ignoreCtxUntilDone: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			toolStarted := make(chan struct{})
			unblockTool := make(chan struct{})
			t.Cleanup(func() { close(unblockTool) })
			provider := captureUsageProvider{stream: func(_ context.Context, yield func(llm.StreamEvent, error) bool) {
				events := []llm.StreamEvent{
					{Type: llm.SEMessageStart, Usage: llm.Usage{InputTokens: 100}},
					{Type: llm.SEToolUseStart, ToolID: "tu_bash_1", ToolName: "Bash"},
					{Type: llm.SEToolInputJSON, Text: `{"command":"nmap -sV 10.0.0.1"}`},
					{Type: llm.SEMessageDelta, StopReason: "tool_use", Usage: llm.Usage{OutputTokens: 20}},
				}
				for _, ev := range events {
					if !yield(ev, nil) {
						return
					}
				}
			}}

			blockingBash := tool.Build(tool.Spec{
				Name:        "Bash",
				Description: "blocking test tool",
				Schema:      map[string]any{"type": "object", "properties": map[string]any{"command": map[string]any{"type": "string"}}},
				Run: func(ctx context.Context, _ json.RawMessage, _ *tool.ToolContext) (tool.Result, error) {
					close(toolStarted)
					if tc.ignoreCtxUntilDone {
						<-unblockTool
						return tool.Text("late"), nil
					}
					<-ctx.Done()
					return tool.Errorf("canceled"), ctx.Err()
				},
			})

			ctx, cancel := context.WithCancelCause(context.Background())
			var activities []db.Activity
			done := make(chan harness.TerminalReason, 1)
			go func() {
				_, reason, _ := captureRun(ctx, agentcore.Options{
					Provider:       provider,
					Tools:          []tool.CoreTool{blockingBash},
					PermissionMode: permission.ModeBypass,
					WorkingDir:     t.TempDir(),
					MaxTurns:       2,
				}, "scan", func(a db.Activity) {
					activities = append(activities, a)
				})
				done <- reason
			}()

			select {
			case <-toolStarted:
			case <-time.After(3 * time.Second):
				t.Fatal("blocking tool did not start")
			}
			cancel(AbortPausedByProxy)

			reason := <-done
			if reason != harness.ReasonAbortedTools {
				t.Fatalf("terminal reason = %q, want %q", reason, harness.ReasonAbortedTools)
			}

			var resultDetail string
			sawSynthetic := false
			for _, a := range activities {
				if a.Kind == "tool_result" && a.IsError && strings.TrimSpace(a.Detail) == syntheticToolInterruptText {
					sawSynthetic = true
				}
				if a.Kind == "result" {
					resultDetail = a.Detail
				}
			}
			if tc.ignoreCtxUntilDone && !sawSynthetic {
				t.Fatalf("expected synthetic %q tool_result activity", syntheticToolInterruptText)
			}
			if resultDetail == "" {
				t.Fatal("no result activity emitted")
			}
			if strings.Contains(resultDetail, "已正常返回") {
				t.Fatalf("aborted_tools result falsely reported 已正常返回:\n%s", resultDetail)
			}
			for _, want := range []string{"aborted_tools", "paused_by_proxy", "Bash", "执行被中断，未正常完成"} {
				if !strings.Contains(resultDetail, want) {
					t.Errorf("result detail missing %q:\n%s", want, resultDetail)
				}
			}
		})
	}
}

func TestTerminalTextNonAbortReasons(t *testing.T) {
	trace := &runTrace{startedAt: time.Now()}
	summary, _ := terminalText(context.Background(), &harness.Terminal{Reason: harness.ReasonMaxTurns}, trace)
	if !strings.Contains(summary, "运行预算上限") || strings.Contains(summary, "中断") {
		t.Fatalf("unexpected max_turns summary: %q", summary)
	}
	summary, detail := terminalText(context.Background(), &harness.Terminal{
		Reason: harness.ReasonModelError, Err: errors.New("429 rate limited"),
	}, trace)
	if !strings.Contains(summary, "model_error") || !strings.Contains(detail, "429 rate limited") {
		t.Fatalf("model_error detail incomplete: %q\n%s", summary, detail)
	}
}

func TestAbortCausesAreWellFormed(t *testing.T) {
	all := []*AbortCause{
		AbortPausedByUser, AbortPausedByProxy, AbortPausedByOrchestrator, AbortTaskDeleted, AbortPausedOnReload,
		AbortGoalMet, AbortSettleDrainTimeout, AbortNoResultStop, AbortKilledByPlanner, AbortWorkPausedByUser,
		AbortWorkCancelledByUser, AbortWorkFinished, AbortPausedRaceGuard,
		AbortChatStoppedByUser, AbortChatPausedWithTask, AbortChatTurnFinished,
		AbortShutdown, AbortRunHardTimeout,
	}
	seen := map[string]bool{}
	for _, abort := range all {
		switch {
		case abort.Code == "" || seen[abort.Code]:
			t.Errorf("missing or duplicate code: %q", abort.Code)
		case abort.Short == "" || utf8.RuneCountInString(abort.Short) > 40:
			t.Errorf("%s has invalid short text: %q", abort.Code, abort.Short)
		case utf8.RuneCountInString(abort.Text) <= utf8.RuneCountInString(abort.Short):
			t.Errorf("%s detail must be longer than short text", abort.Code)
		}
		seen[abort.Code] = true
	}
}

func TestFirstLineCapsByRuneNotByte(t *testing.T) {
	if got := firstLine(strings.Repeat("恢复", 10), 5); got != "恢复恢复恢…" {
		t.Fatalf("firstLine split a Unicode character: %q", got)
	}
	if got := firstLine("头\n尾", 100); got != "头" {
		t.Fatalf("firstLine did not stop at newline: %q", got)
	}
}
