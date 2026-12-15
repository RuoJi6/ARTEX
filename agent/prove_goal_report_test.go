package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

// A goal is a claim about the task, and a finding nobody has written up is a
// note, not a proof. prove_goal accepted any finding node, so a task could close
// with goals marked met while the findings behind them had no report at all.
func TestProveGoalRejectsUndocumentedFinding(t *testing.T) {
	d := testDB(t)
	defer d.Close()
	task, err := d.CreateTask("prove goal report", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(task.ID)
	store := d.Exploration(task.ExplorationID)
	tools := NewToolSet(store, "planner")
	tools.SetTaskID(task.ID)

	goalID, err := store.AddNode(db.KindGoal, map[string]any{"text": "document the finding"}, 0, "open", "planner", nil)
	if err != nil {
		t.Fatal(err)
	}
	nodeID, err := store.AddNode(db.KindFinding, map[string]any{"summary": "finding without report"}, 0, "confirmed", "planner", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddStandaloneFinding(task.ID, nodeID, "IDOR", "finding without report", "low", "summary", "evidence", "planner", nil); err != nil {
		t.Fatal(err)
	}

	in, _ := json.Marshal(map[string]any{"goal_id": goalID, "evidence_id": nodeID})
	res, err := tools.proveGoal().Call(context.Background(), json.RawMessage(in), nil)
	if err != nil {
		t.Fatalf("prove_goal: %v", err)
	}
	if !strings.Contains(res.Flatten(), "has no report") {
		t.Fatalf("prove_goal accepted a finding with no report: %s", res.Flatten())
	}

	// With the report written the same goal must be provable.
	if _, err := d.SetFindingReportByNodeID(nodeID, "# report"); err != nil {
		t.Fatal(err)
	}
	res2, err := tools.proveGoal().Call(context.Background(), json.RawMessage(in), nil)
	if err != nil {
		t.Fatalf("prove_goal: %v", err)
	}
	if strings.Contains(res2.Flatten(), "has no report") {
		t.Fatalf("prove_goal still refused a documented finding: %s", res2.Flatten())
	}
	goal, err := store.GetNode(goalID)
	if err != nil {
		t.Fatal(err)
	}
	if goal.State != "met" {
		t.Fatalf("goal state = %q, want met", goal.State)
	}
}
