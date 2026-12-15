package server

import (
	"context"
	"testing"

	"github.com/Autumn-27/artex/db"
)

// The reporter is told to write the report for a finding id. The panel shows the
// findings row id while the write was keyed by exploration node id, and a miss
// returned nil: the report was dropped with no error, so the finding stayed
// undocumented and nobody saw a failure.
func TestFindingReportAcceptsRowIDAsWellAsNodeID(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable (%v)", err)
	}
	defer m.Close()
	task, err := m.CreateTask("finding report id", "goal", nil, 0, 0)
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
	nodeID, err := store.AddNode(db.KindFinding, map[string]any{"summary": "report by row id"}, 0, "confirmed", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	rowID, err := store.AddStandaloneFinding(id, nodeID, "IDOR", "report by row id", "low", "summary", "evidence", "test", nil)
	if err != nil {
		t.Fatal(err)
	}

	// Guard against leftovers from earlier runs in a shared test database: the
	// scenario only means something if no finding is already keyed by this node id.
	var clashes int
	if err := m.pg.QueryRow("SELECT count(*) FROM findings WHERE node_id=$1", rowID).Scan(&clashes); err != nil {
		t.Fatal(err)
	}
	if clashes != 0 {
		t.Skipf("finding row id %d is already a node id in this database", rowID)
	}

	// Write with the row id: what the operator sees in the panel.
	n, err := m.pg.SetFindingReportVersionByNodeID(context.Background(), rowID, "# report written with the row id", nil)
	if err != nil {
		t.Fatalf("write rejected: %v", err)
	}
	if n != 1 {
		t.Fatalf("report matched %d rows, want 1 (it was dropped silently)", n)
	}
	var report string
	if err := m.pg.QueryRow("SELECT report FROM findings WHERE id=$1", rowID).Scan(&report); err != nil {
		t.Fatal(err)
	}
	if report == "" {
		t.Fatal("report is still empty")
	}

	// The node id must keep working, and an unknown id must be an error.
	if _, err := m.pg.SetFindingReportVersionByNodeID(context.Background(), nodeID, "# by node id", nil); err != nil {
		t.Fatalf("node id write failed: %v", err)
	}
	if _, err := m.pg.SetFindingReportVersionByNodeID(context.Background(), 999999999, "# nowhere", nil); err == nil {
		t.Fatal("unknown id must fail instead of silently doing nothing")
	}
}