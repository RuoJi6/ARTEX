package server

import (
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
)

// The panel shows when each trigger last ran. Interval triggers record it, but
// event triggers (finding, goal met, timeout, tool call, task create) never did,
// so an agent with a full history of fires still showed "last fire: never" and
// the operator had no way to tell whether the trigger was alive.
func TestEventTriggerRecordsLastFire(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	task, err := m.CreateTask("trigger last fire", "goal", nil, 0, 0)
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
	if _, err := store.AddNode(db.KindFinding, map[string]any{
		"summary": "last fire probe", "vulnclass": "IDOR", "severity": "medium",
	}, 0, "confirmed", "worker", nil); err != nil {
		t.Fatal(err)
	}
	tr, err := m.pg.CreateTrigger(&db.AgentTrigger{
		AgentKey: "trigger-last-fire-test", Enabled: true, OnFinding: true,
		FindingMessage: "write the report",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.pg.DeleteTrigger(tr.ID) })
	if err := m.pg.SetSchedState(schedKeyLastFinding, "0"); err != nil {
		t.Fatal(err)
	}

	// A bare Server keeps StartTriggeredRun a no-op: no LLM, no queue, no agent.
	sc := &Scheduler{s: &Server{m: &Manager{}}, pg: m.pg, tick: time.Second, startedAt: time.Now()}
	sc.fireFindings([]*db.AgentTrigger{tr})

	list, err := m.pg.ListEnabledTriggers()
	if err != nil {
		t.Fatal(err)
	}
	for _, got := range list {
		if got.ID != tr.ID {
			continue
		}
		if got.LastFire == nil {
			t.Fatal("event trigger fired but last_fire stayed empty")
		}
		if time.Since(*got.LastFire) > time.Minute {
			t.Fatalf("last_fire is not the fire we just made: %s", got.LastFire)
		}
		return
	}
	t.Fatalf("trigger %d disappeared from the list", tr.ID)
}
