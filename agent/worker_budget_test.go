package agent

import (
	"strings"
	"testing"
	"time"
)

// A worker that does not know its wall-clock budget spends the last turns of a run
// on a long tool, gets cut, and writes nothing back: the intent ends exhausted with
// no usable result. Half the intents of a live task ended that way.
func TestWorkerBudgetBlockStatesTheBudget(t *testing.T) {
	got := workerBudgetBlock(10 * time.Minute)
	if !strings.Contains(got, "600 seconds") {
		t.Fatalf("budget not stated in seconds: %q", got)
	}
	if !strings.Contains(got, "Write a fact") {
		t.Fatalf("budget block does not tell the worker to write back before the cut: %q", got)
	}
	if !strings.Contains(got, "budget") {
		t.Fatalf("budget block says nothing about the budget: %q", got)
	}
}

// No budget configured (0 = unlimited) must leave the prompt exactly as it was.
func TestWorkerBudgetBlockIsEmptyWithoutABudget(t *testing.T) {
	if got := workerBudgetBlock(0); got != "" {
		t.Fatalf("zero budget produced a block: %q", got)
	}
	if got := workerBudgetBlock(-1 * time.Minute); got != "" {
		t.Fatalf("negative budget produced a block: %q", got)
	}
}