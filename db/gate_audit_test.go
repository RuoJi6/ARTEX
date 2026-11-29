package db

import (
	"testing"
)

func TestGateAuditAndProgress(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()

	expID, err := d.CreateExploration("gate progress fixture", "verify audit and progress")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Exec(`DELETE FROM explorations WHERE id=$1`, expID)
	if _, err := d.Exploration(expID).AddIntent(map[string]any{"summary": "progress fixture"}, 0, nil, "human"); err != nil {
		t.Fatal(err)
	}
	taskID := -expID
	defer d.Exec(`DELETE FROM gate_audit WHERE task_id=$1`, taskID)
	defer d.Exec(`DELETE FROM exploration_progress WHERE task_id=$1`, taskID)
	id, err := d.RecordGateAudit(taskID, "planner", "material_intent_dropped", "intent-1", map[string]any{"match": "材料"}, "drop", "material gate")
	if err != nil {
		t.Fatal(err)
	}
	if id == 0 {
		t.Fatal("audit id should be returned")
	}
	audits, err := d.ListGateAudits(taskID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(audits) != 1 || audits[0].Decision != "drop" || audits[0].Detail["match"] != "材料" {
		t.Fatalf("unexpected audit %+v", audits)
	}
	// 计数按「不同意图」推进（审核 P2-5）：同一意图重复写空 fact 不推进 streak，
	// 三个不同意图在同一结构键上连续无进展才触发。
	streakIntents := make([]int64, 0, 3)
	for i := 0; i < 3; i++ {
		id, err := d.Exploration(expID).AddIntent(map[string]any{"summary": "streak fixture"}, 0, nil, "planner")
		if err != nil {
			t.Fatal(err)
		}
		streakIntents = append(streakIntents, id)
	}
	for i := 0; i < 2; i++ { // 同一意图写两条 → 不推进
		got, err := d.UpdateExplorationProgress(taskID, "asset:1|entry:/login|vuln:idor", "same", streakIntents[0], 3)
		if err != nil {
			t.Fatal(err)
		}
		if got.Streak != 1 || got.Trip {
			t.Fatalf("same intent repeat %d: %+v", i+1, got)
		}
	}
	for i, intent := range streakIntents[1:] {
		got, err := d.UpdateExplorationProgress(taskID, "asset:1|entry:/login|vuln:idor", "same", intent, 3)
		if err != nil {
			t.Fatal(err)
		}
		want := i + 2
		if got.Streak != want || got.Trip != (want == 3) {
			t.Fatalf("distinct intent %d: got %+v want streak=%d", i+2, got, want)
		}
	}
	if err := d.ResetExplorationProgress(taskID, "asset:1|entry:/login|vuln:idor"); err != nil {
		t.Fatal(err)
	}
}
