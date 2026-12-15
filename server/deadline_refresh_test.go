package server

import (
	"testing"
	"time"
)

// An operator sets a deadline, then the stamp that runs when the task first plans
// overwrote it with first_run + timeout: the task was cut short by a number
// nobody asked for. The computed deadline must never shorten a pinned one.
func TestStampFirstRunKeepsALongerPinnedDeadline(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable (%v)", err)
	}
	defer m.Close()
	task, err := m.CreateTask("pinned deadline", "goal", nil, 60, 0)
	if err != nil {
		t.Fatal(err)
	}
	id := mustTaskID(t, task.ID)
	t.Cleanup(func() { _ = m.pg.DeleteTask(id) })

	pinned := time.Now().Add(10 * time.Hour).Truncate(time.Second)
	if _, err := m.pg.Exec("UPDATE tasks SET deadline_at=$2 WHERE id=$1", id, pinned); err != nil {
		t.Fatal(err)
	}
	dl, err := m.pg.StampFirstRun(id, 60)
	if err != nil {
		t.Fatal(err)
	}
	if dl == nil {
		t.Fatal("deadline disappeared after the stamp")
	}
	if dl.Before(pinned.Add(-time.Minute)) {
		t.Fatalf("stamp shortened the pinned deadline to %s (pinned %s)", dl, pinned)
	}
}

// And a deadline changed while the task runs must be seen without a restart.
func TestRefreshDeadlinePicksUpAChangeWhileRunning(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable (%v)", err)
	}
	defer m.Close()
	task, err := m.CreateTask("refresh deadline", "goal", nil, 60, 0)
	if err != nil {
		t.Fatal(err)
	}
	id := mustTaskID(t, task.ID)
	t.Cleanup(func() { _ = m.pg.DeleteTask(id) })
	loaded, ok := m.Task(task.ID)
	if !ok || loaded == nil {
		t.Fatalf("task %s is not loaded", task.ID)
	}

	e := NewEngine(m)
	e.refreshDeadline(loaded)
	before := e.taskDeadline(loaded)

	extended := time.Now().Add(12 * time.Hour).Truncate(time.Second)
	if _, err := m.pg.Exec("UPDATE tasks SET deadline_at=$2 WHERE id=$1", id, extended); err != nil {
		t.Fatal(err)
	}
	e.refreshDeadline(loaded)
	after := e.taskDeadline(loaded)
	if after != extended.Unix() {
		t.Fatalf("cached deadline %d, want %d (before %d): a change while running is ignored", after, extended.Unix(), before)
	}
}