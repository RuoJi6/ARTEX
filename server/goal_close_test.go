package server

import (
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

// A task that finishes because every goal was met must produce a closing report.
// With the old message the agent only ever saw "goal met" and answered per goal,
// so a task could end with no summary of what it found and what it left undone.
func TestGoalFireContextAsksForClosingReportWhenTaskIsDone(t *testing.T) {
	done := goalFireContext(db.TaskEvent{TaskID: 7, Summary: "map the surface", TaskStatus: "done"})
	if !strings.Contains(done, "任务已结束") || !strings.Contains(done, "收尾报告") {
		t.Fatalf("done context does not ask for a closing report: %q", done)
	}
	if !strings.Contains(done, "map the surface") {
		t.Fatalf("done context lost the goal text: %q", done)
	}

	running := goalFireContext(db.TaskEvent{TaskID: 7, Summary: "map the surface", TaskStatus: "running"})
	if strings.Contains(running, "收尾报告") {
		t.Fatalf("running context must not ask for a closing report: %q", running)
	}
	if !strings.Contains(running, "达成目标") {
		t.Fatalf("running context lost the goal wording: %q", running)
	}
}

// The scheduler can only tell the two cases apart if MetGoals reports the task
// status, so pin that too.
func TestMetGoalsReportsTaskStatus(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	task, err := m.CreateTask("met goals status", "goal", nil, 0, 0)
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
	goalID, err := store.AddNode(db.KindGoal, map[string]any{"text": "close the task"}, 0, "open", "planner", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetNodeState(goalID, "met"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.pg.Exec("UPDATE tasks SET status=$2 WHERE id=$1", id, "done"); err != nil {
		t.Fatal(err)
	}
	events, err := m.pg.MetGoals()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if e.TaskID != id {
			continue
		}
		if e.TaskStatus != "done" {
			t.Fatalf("MetGoals reported task_status %q, want done", e.TaskStatus)
		}
		return
	}
	t.Fatalf("goal %d of task %d not reported by MetGoals", goalID, id)
}