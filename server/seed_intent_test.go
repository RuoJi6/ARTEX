package server

import (
	"strings"
	"testing"
)

// The seed intent is what a worker claims when a task is created with
// seed_first_intent. It used to be the objective verbatim, so the worker tried to
// complete a whole engagement in one run: it scanned, downloaded, poked at
// endpoints and reported nothing, because no step had been defined.
func TestSeedIntentAsksForAFirstStep(t *testing.T) {
	goal := "Take control of market.example.net control plane, achieve admin access to orders and billing"
	got := seedIntentSummary(goal, "complete takeover")

	if strings.HasPrefix(got, "完成任务目标") {
		t.Fatalf("seed intent still asks to complete the whole objective: %q", got)
	}
	if !strings.Contains(got, "起始侦察") {
		t.Fatalf("seed intent does not name the first step: %q", got)
	}
	if !strings.Contains(got, "不要试图在这一步完成整个目标") {
		t.Fatalf("seed intent does not bound the step: %q", got)
	}
	if !strings.Contains(got, "market.example.net") {
		t.Fatalf("seed intent lost the concrete target: %q", got)
	}
	if !strings.Contains(got, goal) {
		t.Fatalf("seed intent dropped the objective context: %q", got)
	}
}

func TestSeedTargetHintPicksTheHost(t *testing.T) {
	cases := map[string]string{
		"Assess https://portal.example.com/login and report": "portal.example.com",
		"Test example.org, all subdomains":                   "example.org",
		"no host here":                                       "目标",
	}
	for in, want := range cases {
		if got := seedTargetHint(in); got != want {
			t.Fatalf("seedTargetHint(%q) = %q, want %q", in, got, want)
		}
	}
}