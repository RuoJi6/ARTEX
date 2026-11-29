package agent

import (
	"strings"
	"testing"
)

// TestModeratePromptContents guards the moderate variant against silent regression:
// every candidate key must carry the engagement frame and the three discipline
// sub-blocks, and must still contain the unchanged functional body underneath.
func TestModeratePromptContents(t *testing.T) {
	required := []string{
		"SEC-2026-0417",   // engagement id (intent prefix uses it)
		"用词纪律",          // terminology table
		"术语不等于降级",       // prevents downgrading verification to read-only review
		"术语只作用于文字产出",    // prevents abandoning concrete tool calls
		"证据三件套",         // payload externalization contract
		"意图授权前缀",        // per-intent authorization header
	}
	keys := ModeratePromptKeys()
	if len(keys) == 0 {
		t.Fatal("ModeratePromptKeys is empty")
	}
	for _, key := range keys {
		body := ModeratePrompt(key)
		if strings.TrimSpace(body) == "" {
			t.Fatalf("%s: empty moderate body", key)
		}
		for _, want := range required {
			if !strings.Contains(body, want) {
				t.Errorf("%s: moderate body missing %q", key, want)
			}
		}
		base := strings.TrimSpace(AggressivePrompt(key))
		if base == "" {
			t.Fatalf("%s: empty aggressive body", key)
		}
		head := base
		if len(head) > 60 {
			head = head[:60]
		}
		if !strings.Contains(body, head) {
			t.Errorf("%s: moderate body does not contain the functional body", key)
		}
	}
}

// TestModeratePromptScopeExcludesNonScopingAgents keeps the switch off the agents
// that summarize evidence instead of deciding what to test.
func TestModeratePromptScopeExcludesNonScopingAgents(t *testing.T) {
	for _, key := range []string{"reporter", "asset_mapper", "mainagent", ""} {
		if got := ModeratePrompt(key); got != "" {
			t.Errorf("%s: expected no moderate variant, got %d chars", key, len(got))
		}
	}
}
