package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

// The goals agent is told not to echo the operator objective and does it anyway:
// on a live panel the same objective came back as three goal nodes. Every copy
// then needs its own proof before the task can close, so the echo is not cosmetic.
func TestSetGoalsRejectsTheOperatorObjectiveVerbatim(t *testing.T) {
	d := testDB(t)
	defer d.Close()
	task, err := d.CreateTask("echo guard", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(task.ID)
	store := d.Exploration(task.ExplorationID)
	tools := NewToolSet(store, "goals")
	tools.SetTaskID(task.ID)
	const objective = "Take control of market.example.net control plane and reach billing"
	const desc = "complete takeover"
	tools.operatorGoal = objective
	tools.operatorDesc = desc
	tool := tools.setGoals()

	call := func(in string) string {
		t.Helper()
		res, err := tool.Call(context.Background(), json.RawMessage(in), nil)
		if err != nil {
			t.Fatalf("set_goals: %v", err)
		}
		return res.Flatten()
	}

	out := call("{\"text\":\"" + objective + "\"}")
	if !strings.Contains(out, "copied back") {
		t.Fatalf("verbatim objective was accepted as a goal: %s", out)
	}
	out = call(`{"text":"  take CONTROL of market.example.net   control plane and reach billing "}`)
	if !strings.Contains(out, "copied back") {
		t.Fatalf("objective with different spacing/case was accepted: %s", out)
	}

	goals, err := store.ListByKind(db.KindGoal, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(goals) != 0 {
		t.Fatalf("rejected goals were stored anyway: %d", len(goals))
	}

	// A rewritten, checkable outcome is accepted.
	out = call(`{"text":"document which admin endpoints answer without a session, with request and response evidence"}`)
	if strings.Contains(out, "copied back") {
		t.Fatalf("a real goal was rejected: %s", out)
	}
	goals, err = store.ListByKind(db.KindGoal, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(goals) != 1 {
		t.Fatalf("expected one stored goal, got %d", len(goals))
	}
}