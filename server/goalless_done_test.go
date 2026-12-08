package server

import (
	"testing"

	"github.com/Autumn-27/artex/db"
)

// A reload used to close any task that had no open goal and nothing in flight,
// including a task that had never run a single intent: goals agent still working,
// or every goal abandoned by the operator. The task was marked finished without
// having done anything, and the operator saw a "done" task with no findings.
func TestGoallessDoneRequiresAFinishedRun(t *testing.T) {
	cases := []struct {
		name                     string
		openGoal, active, ever   bool
		want                     bool
	}{
		{"never planned", false, false, false, false},
		{"planned and drained", false, false, true, true},
		{"goal still open", true, false, true, false},
		{"intent still running", false, true, true, false},
		{"goal open and intent running", true, true, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := goallessDone(tc.openGoal, tc.active, tc.ever); got != tc.want {
				t.Fatalf("goallessDone(%v, %v, %v) = %v, want %v", tc.openGoal, tc.active, tc.ever, got, tc.want)
			}
		})
	}
}

// HasAnyIntent is the store side of that decision.
func TestHasAnyIntent(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable (%v)", err)
	}
	defer m.Close()
	task, err := m.CreateTask("has any intent", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	id := mustTaskID(t, task.ID)
	t.Cleanup(func() { _ = m.pg.DeleteTask(id) })
	stored, err := m.pg.GetTask(id)
	if err != nil {
		t.Fatal(err)
	}
	store := m.pg.Exploration(stored.ExplorationID)
	if any, err := store.HasAnyIntent(); err != nil || any {
		t.Fatalf("fresh task reports intents: %v %v", any, err)
	}
	if _, err := store.AddNode(db.KindIntent, map[string]any{"summary": "do the thing"}, 0, "done", "planner", nil); err != nil {
		t.Fatal(err)
	}
	if any, err := store.HasAnyIntent(); err != nil || !any {
		t.Fatalf("task with a finished intent still reports none: %v %v", any, err)
	}
}