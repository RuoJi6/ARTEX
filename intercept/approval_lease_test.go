package intercept

import (
	"testing"
	"time"
)

func TestApprovalLeaseIsTaskRuleAndToolLocal(t *testing.T) {
	i := &Interceptor{leases: make(map[approvalLeaseKey]time.Time)}
	i.grantLease("task-1", "Bash", 7)
	if !i.leaseActive("task-1", "Bash", 7) {
		t.Fatal("granted lease is not active")
	}
	for _, tc := range []struct {
		task string
		tool string
		rule int64
	}{
		{"task-2", "Bash", 7},
		{"task-1", "WebFetch", 7},
		{"task-1", "Bash", 8},
	} {
		if i.leaseActive(tc.task, tc.tool, tc.rule) {
			t.Fatalf("lease crossed boundary for task=%q tool=%q rule=%d", tc.task, tc.tool, tc.rule)
		}
	}
}

func TestApprovalLeaseExpires(t *testing.T) {
	i := &Interceptor{leases: map[approvalLeaseKey]time.Time{
		{taskID: "task-1", tool: "Bash", ruleID: 7}: time.Now().Add(-time.Second),
	}}
	if i.leaseActive("task-1", "Bash", 7) {
		t.Fatal("expired lease is active")
	}
}
