package db

import (
	"strconv"
	"testing"
)

func TestConversationSandboxBindingAndFindingFallback(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()

	taskA, err := d.CreateTask("sandbox-fallback-a", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	taskB, err := d.CreateTask("sandbox-fallback-b", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	reporter, err := d.CreateConversation("reporter", "single-task report", nil)
	if err != nil {
		t.Fatal(err)
	}
	mixed, err := d.CreateConversation("reporter", "mixed-task report", nil)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := d.CreateConversation("auto", "plain chat", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM findings WHERE task_id IN ($1,$2)`, taskA.ID, taskB.ID)
		_, _ = d.Exec(`DELETE FROM conversations WHERE id IN ($1,$2,$3)`, reporter.ID, mixed.ID, plain.ID)
		_ = d.DeleteTask(taskA.ID)
		_ = d.DeleteTask(taskB.ID)
	})

	if reporter.SandboxScope != "" || reporter.SandboxOwnerID != "" {
		t.Fatalf("new conversation should not have a sandbox binding: %+v", reporter)
	}
	if err := d.SetConversationSandbox(plain.ID, "session", "conv-"+strconv.FormatInt(plain.ID, 10)); err != nil {
		t.Fatal(err)
	}
	got, err := d.GetConversation(plain.ID)
	if err != nil || got == nil {
		t.Fatal(err)
	}
	if got.SandboxScope != "session" || got.SandboxOwnerID != "conv-"+strconv.FormatInt(plain.ID, 10) {
		t.Fatalf("stored session binding = %+v", got)
	}

	add := func(taskID, convID int64) {
		t.Helper()
		fid, err := d.AddFinding(taskID, 0, "xss", "name", "high", "summary", "evidence", "worker", nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := d.SetFindingReportConversationID(fid, convID); err != nil {
			t.Fatal(err)
		}
	}
	add(taskA.ID, reporter.ID)
	add(taskA.ID, reporter.ID)
	add(taskA.ID, mixed.ID)
	add(taskB.ID, mixed.ID)

	fallbacks, err := d.ReportTaskSandboxFallbacks([]int64{reporter.ID, mixed.ID, plain.ID})
	if err != nil {
		t.Fatal(err)
	}
	if fallbacks[reporter.ID] != taskA.ID {
		t.Fatalf("single-task report fallback = %d, want %d", fallbacks[reporter.ID], taskA.ID)
	}
	if _, ok := fallbacks[mixed.ID]; ok {
		t.Fatalf("mixed tasks must not bind to one task: %+v", fallbacks)
	}
	if _, ok := fallbacks[plain.ID]; ok {
		t.Fatalf("conversation without findings must not fall back: %+v", fallbacks)
	}

	nullConv, err := d.CreateConversation("reporter", "null-task report", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM conversations WHERE id=$1`, nullConv.ID) })
	fid, err := d.AddFinding(0, 0, "xss", "name", "low", "summary", "evidence", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.DeleteFinding(fid) })
	if err := d.SetFindingReportConversationID(fid, nullConv.ID); err != nil {
		t.Fatal(err)
	}
	fallbacks, err = d.ReportTaskSandboxFallbacks([]int64{nullConv.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := fallbacks[nullConv.ID]; ok {
		t.Fatalf("null task_id must not fall back: %+v", fallbacks)
	}
}
