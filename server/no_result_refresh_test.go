package server

import (
	"testing"

	"github.com/Autumn-27/artex/db"
)

// The no_result_* options were read once when the task was loaded, so changing
// them while the task runs had no effect until the panel was restarted. That is
// how a live task died by inactivity right after the operator set the option to
// zero, and why the only working answer was "restart the container".
func TestNoResultOptionsRefreshWhileRunning(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	task, err := m.CreateTask("no result refresh", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	id := mustTaskID(t, task.ID)
	t.Cleanup(func() { _ = m.pg.DeleteTask(id) })

	loaded, ok := m.Task(task.ID)
	if !ok || loaded == nil {
		t.Fatalf("task %s is not loaded", task.ID)
	}
	if got := loaded.lifecycleSnapshot().NoResultSeconds; got != 0 {
		t.Fatalf("initial no_result_seconds = %d, want 0", got)
	}

	// Operator changes the option on a running task: no restart, no reload.
	if _, err := m.pg.Exec("UPDATE tasks SET no_result_seconds=45, no_result_min_findings=0 WHERE id=$1", id); err != nil {
		t.Fatal(err)
	}

	e := NewEngine(m)
	e.refreshNoResultOptions(loaded)
	state := loaded.lifecycleSnapshot()
	if state.NoResultSeconds != 45 {
		t.Fatalf("no_result_seconds = %d after refresh, want 45 (option still ignored)", state.NoResultSeconds)
	}
	if state.NoResultMinFindings != 0 {
		t.Fatalf("no_result_min_findings = %d after refresh, want 0", state.NoResultMinFindings)
	}
}

// The checkpoint decision must use the refreshed value as well, otherwise the
// countdown is recomputed from the value read at load time.
func TestNoResultCheckpointUsesRefreshedMinimum(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	task, err := m.CreateTask("no result minimum", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	id := mustTaskID(t, task.ID)
	t.Cleanup(func() { _ = m.pg.DeleteTask(id) })
	loaded, ok := m.Task(task.ID)
	if !ok || loaded == nil {
		t.Fatalf("task %s is not loaded", task.ID)
	}
	stored, err := m.pg.GetTask(id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.pg.Exploration(stored.ExplorationID).AddNode(db.KindFact, map[string]any{"summary": "no finding yet"}, 0, "confirmed", "test", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := m.pg.Exec("UPDATE tasks SET no_result_seconds=1, no_result_min_findings=0 WHERE id=$1", id); err != nil {
		t.Fatal(err)
	}
	e := NewEngine(m)
	e.refreshNoResultOptions(loaded)
	loaded.updateLifecycle(func(s *taskLifecycleState) {
		s.Status = "running"
		s.NoResultBaseSeconds = 0
		s.ActiveRunSeconds = 10
	})
	if got := loaded.lifecycleSnapshot().NoResultSeconds; got != 1 {
		t.Fatalf("no_result_seconds = %d, want 1", got)
	}
	stop, err := e.checkNoResultCheckpoint(loaded)
	if err != nil {
		t.Fatalf("checkpoint: %v", err)
	}
	if !stop {
		t.Fatal("checkpoint did not stop with no_result_seconds=1 and a zero finding floor")
	}
}