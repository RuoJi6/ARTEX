package agent

import (
	"testing"

	"github.com/Autumn-27/artex/db"
)

func TestSelectWorkerOutputFromActsSuppressesStalePriorResult(t *testing.T) {
	interruptedRes := db.Activity{
		ID: 10, Worker: "work#3", Kind: "result", IsError: true,
		Summary: "（运行被中断：后端重启；停在工具执行阶段，未完成）",
	}
	reopenedRes := db.Activity{
		ID: 15, Worker: "work#3", Kind: "result", IsError: true,
		Summary: "（达到运行预算上限(timeout)，已收尾写回事实；本次无文字总结）",
	}
	olderText := db.Activity{ID: 8, Worker: "work#3", Kind: "text", Summary: "旧轮输出"}
	newerTool := db.Activity{ID: 20, Worker: "work#3", Kind: "tool_use", Tool: "Bash", Summary: "Bash"}
	newerText := db.Activity{ID: 25, Worker: "work#7", Kind: "text", Summary: "本轮实时进展"}

	t.Run("open intent suppresses stale interrupted result", func(t *testing.T) {
		node := &db.Node{ID: 42, Kind: db.KindIntent, State: "open"}
		pick, msg, st := selectWorkerOutputFromActs(node, []db.Activity{olderText, interruptedRes})
		if pick != nil || st != "open" || msg == "" {
			t.Fatalf("got (%v, %q, %q), want open pending message", pick, msg, st)
		}
	})

	t.Run("running intent suppresses stale interrupted result without newer steps", func(t *testing.T) {
		node := &db.Node{ID: 42, Kind: db.KindIntent, State: "running", Owner: "work#3"}
		pick, msg, st := selectWorkerOutputFromActs(node, []db.Activity{olderText, interruptedRes})
		if pick != nil || st != "running" || msg == "" {
			t.Fatalf("got (%v, %q, %q), want running pending message", pick, msg, st)
		}
	})

	t.Run("running intent suppresses stale result when owner changed", func(t *testing.T) {
		node := &db.Node{ID: 42, Kind: db.KindIntent, State: "running", Owner: "work#7"}
		pick, msg, st := selectWorkerOutputFromActs(node, []db.Activity{olderText, reopenedRes})
		if pick != nil || st != "running" || msg == "" {
			t.Fatalf("got (%v, %q, %q), want running pending message on owner change", pick, msg, st)
		}
	})

	t.Run("running intent suppresses stale result when newer tool steps exist", func(t *testing.T) {
		node := &db.Node{ID: 42, Kind: db.KindIntent, State: "running", Owner: "work#3"}
		pick, msg, st := selectWorkerOutputFromActs(node, []db.Activity{olderText, reopenedRes, newerTool})
		if pick != nil || st != "running" || msg == "" {
			t.Fatalf("got (%v, %q, %q), want running pending message when newer steps exist", pick, msg, st)
		}
	})

	t.Run("running intent returns newer live text over stale prior result", func(t *testing.T) {
		node := &db.Node{ID: 42, Kind: db.KindIntent, State: "running", Owner: "work#7"}
		pick, msg, st := selectWorkerOutputFromActs(node, []db.Activity{olderText, interruptedRes, newerTool, newerText})
		if pick == nil || pick.ID != newerText.ID || msg != "" || st != "running" {
			t.Fatalf("got (%v, %q, %q), want newerText with state=running", pick, msg, st)
		}
	})

	t.Run("terminal intent keeps final result unchanged", func(t *testing.T) {
		node := &db.Node{ID: 42, Kind: db.KindIntent, State: "done", Owner: "work#7"}
		pick, msg, st := selectWorkerOutputFromActs(node, []db.Activity{olderText, reopenedRes, newerText})
		if pick == nil || pick.ID != reopenedRes.ID || msg != "" || st != "" {
			t.Fatalf("got (%v, %q, %q), want reopenedRes unchanged for terminal intent", pick, msg, st)
		}
	})
}
