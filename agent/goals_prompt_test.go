package agent

import (
	"strings"
	"testing"
)

// The decomposer used to return meta text ("decomposition finished") and the
// operator objective copied back, because the rules against it lived in the
// editable prompt body on one deployment and nowhere else. They are code-owned
// now: editing the prompt cannot drop them.
func TestGoalsSystemPromptCarriesTheQualityRules(t *testing.T) {
	rules := []string{
		"HARD RULES",
		"decomposition itself",
		"OUTCOME with a checkable condition",
		"Never echo the operator objective",
	}
	for _, withScope := range []bool{false, true} {
		sys := goalsSystemPrompt("/tmp", withScope)
		for _, want := range rules {
			if !strings.Contains(sys, want) {
				t.Fatalf("scope=%v: prompt is missing %q", withScope, want)
			}
		}
	}
}

// The scope tail must only appear when there is a store and a task to write to:
// the prompt must never name a tool that was not wired.
func TestGoalsSystemPromptOmitsScopeTailWithoutAStore(t *testing.T) {
	if strings.Contains(goalsSystemPrompt("/tmp", false), "add_task_scope") {
		t.Fatal("scope tail added without an asset store")
	}
	if !strings.Contains(goalsSystemPrompt("/tmp", true), "add_task_scope") {
		t.Fatal("scope tail missing with an asset store")
	}
}