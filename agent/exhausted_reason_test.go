package agent

import (
	"encoding/json"
	"testing"

	"github.com/Autumn-27/artex/db"
)

// An exhausted intent means "tried, ran out of room". The planner sees it in its
// overview and has to pick a different angle, but without the reason it cannot
// tell a step-budget stop from a wall-clock stop from a task-settling cut - and
// on a live task half the intents ended this way.
func TestCompactIntentsSurfacesExhaustedReason(t *testing.T) {
	exhausted := &db.Node{ID: 7, Kind: db.KindIntent, State: "exhausted",
		Payload: json.RawMessage(`{"summary":"scan the ports","exhausted_reason":"max_turns"}`)}
	done := &db.Node{ID: 8, Kind: db.KindIntent, State: "done",
		Payload: json.RawMessage(`{"summary":"read the headers"}`)}

	out := compactIntents([]*db.Node{exhausted, done}, nil, nil)
	if len(out) != 2 {
		t.Fatalf("got %d entries", len(out))
	}
	if got := out[0]["exhausted_reason"]; got != "max_turns" {
		t.Fatalf("exhausted reason = %v, want max_turns", got)
	}
	if _, ok := out[1]["exhausted_reason"]; ok {
		t.Fatalf("a finished intent must not carry an exhausted reason: %v", out[1])
	}
}

// The store side: the reason has to survive in the node payload.
func TestSetIntentExhaustedReasonPersists(t *testing.T) {
	d := testDB(t)
	defer d.Close()
	task, err := d.CreateTask("exhausted reason", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(task.ID)
	store := d.Exploration(task.ExplorationID)
	id, err := store.AddNode(db.KindIntent, map[string]any{"summary": "scan"}, 0, "running", "planner", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetIntentExhaustedReason(id, "timeout"); err != nil {
		t.Fatal(err)
	}
	node, err := store.GetNode(id)
	if err != nil {
		t.Fatal(err)
	}
	var p map[string]any
	if err := json.Unmarshal(node.Payload, &p); err != nil {
		t.Fatal(err)
	}
	if p["exhausted_reason"] != "timeout" {
		t.Fatalf("payload = %v, want exhausted_reason=timeout", p)
	}
	if p["summary"] != "scan" {
		t.Fatalf("the merge dropped the summary: %v", p)
	}
}