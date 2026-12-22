package db

import (
	"strings"
	"testing"
)

// Task deletion deletes exploration_nodes, whose ON DELETE SET NULL / CASCADE
// children are looked up by node_id alone. These indexes keep that cascade from
// seq-scanning activity/findings/task_intelligence once per node.
func TestTaskDeleteNodeLookupIndexes(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()

	for _, tc := range []struct {
		table, index string
	}{
		{"activity", "idx_activity_node"},
		{"findings", "idx_findings_node"},
		{"task_intelligence", "idx_task_intel_node"},
	} {
		var def string
		err := d.QueryRow(`
SELECT indexdef FROM pg_indexes
 WHERE schemaname = current_schema() AND tablename = $1 AND indexname = $2`,
			tc.table, tc.index).Scan(&def)
		if err != nil {
			t.Fatalf("%s.%s missing: %v", tc.table, tc.index, err)
		}
		const want = "USING btree (node_id) WHERE (node_id IS NOT NULL)"
		if !strings.Contains(def, want) {
			t.Fatalf("%s.%s has unexpected definition %q", tc.table, tc.index, def)
		}
	}
}
