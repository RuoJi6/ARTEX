package server

import (
	"context"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/internal/sandbox"
)

// TestBrowserSlotKeySeparatesMainFromWorkers covers #289: the main agent and the
// workers of one task must not compete for the same browser-MCP slots.
func TestBrowserSlotKeySeparatesMainFromWorkers(t *testing.T) {
	target := sandbox.Target{Scope: sandbox.ScopeTask, OwnerID: "118"}
	mainCtx := agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: 118})
	plannerCtx := agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: 118})
	workerCtx := agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: 118, IntentID: 2603})
	chatCtx := agent.WithRunInfo(context.Background(), agent.RunInfo{SessionID: "s-1"})
	bareCtx := context.Background()

	if got, want := browserSlotKey(mainCtx, target), "task:118:main"; got != want {
		t.Fatalf("main key = %q, want %q", got, want)
	}
	if got, want := browserSlotKey(plannerCtx, target), "task:118:main"; got != want {
		t.Fatalf("planner key = %q, want %q", got, want)
	}
	if got, want := browserSlotKey(workerCtx, target), "task:118:worker"; got != want {
		t.Fatalf("worker key = %q, want %q", got, want)
	}
	if got, want := browserSlotKey(chatCtx, target), "task:118:chat"; got != want {
		t.Fatalf("chat key = %q, want %q", got, want)
	}
	if got, want := browserSlotKey(bareCtx, target), "task:118:worker"; got != want {
		t.Fatalf("unattributed key = %q, want %q", got, want)
	}
}

// TestBrowserSlotPoolsAreIndependent verifies that two saturated worker slots do
// not block the main agent, which previously shared the same 2-slot pool.
func TestBrowserSlotPoolsAreIndependent(t *testing.T) {
	target := sandbox.Target{Scope: sandbox.ScopeTask, OwnerID: "118"}
	mainCtx := agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: 118})
	workerCtx := agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: 118, IntentID: 7})

	var releases []func()
	defer func() {
		for _, rel := range releases {
			rel()
		}
	}()
	// Fill the worker pool to its cap.
	for i := 0; i < maxSandboxBrowserMCPPerTarget; i++ {
		rel, err := acquireSandboxBrowserSlot(workerCtx, browserSlotKey(workerCtx, target))
		if err != nil {
			t.Fatalf("worker slot %d: %v", i, err)
		}
		releases = append(releases, rel)
	}
	// A further worker acquisition must block...
	blockedCtx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	if _, err := acquireSandboxBrowserSlot(blockedCtx, browserSlotKey(workerCtx, target)); err == nil {
		t.Fatal("expected the worker pool to be full")
	}
	// ...while the main agent still gets a slot immediately.
	mainCtxTimeout, cancelMain := context.WithTimeout(context.Background(), time.Second)
	defer cancelMain()
	relMain, err := acquireSandboxBrowserSlot(mainCtxTimeout, browserSlotKey(mainCtx, target))
	if err != nil {
		t.Fatalf("main agent must not be starved by workers: %v", err)
	}
	relMain()
}

// TestBrowserMCPPerTargetEnvOverride checks the cap is configurable.
func TestBrowserMCPPerTargetEnvOverride(t *testing.T) {
	if got := envIntDefault("ARTEX_BROWSER_MCP_PER_TARGET_UNSET_FOR_TEST", 2); got != 2 {
		t.Fatalf("default = %d, want 2", got)
	}
	t.Setenv("ARTEX_BROWSER_MCP_PER_TARGET_TEST", "5")
	if got := envIntDefault("ARTEX_BROWSER_MCP_PER_TARGET_TEST", 2); got != 5 {
		t.Fatalf("override = %d, want 5", got)
	}
	t.Setenv("ARTEX_BROWSER_MCP_PER_TARGET_TEST", "not-a-number")
	if got := envIntDefault("ARTEX_BROWSER_MCP_PER_TARGET_TEST", 2); got != 2 {
		t.Fatalf("invalid override fell back to %d, want 2", got)
	}
	t.Setenv("ARTEX_BROWSER_MCP_PER_TARGET_TEST", "0")
	if got := envIntDefault("ARTEX_BROWSER_MCP_PER_TARGET_TEST", 2); got != 2 {
		t.Fatalf("zero override fell back to %d, want 2", got)
	}
}
