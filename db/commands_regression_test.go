package db

import (
	"testing"
	"time"
)

func TestCommandHistoryScopesResultsAndPages(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	first, err := d.CreateExploration("command regression", "first task")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Exec("DELETE FROM explorations WHERE id=$1", first)
	second, err := d.CreateExploration("command regression", "second task")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Exec("DELETE FROM explorations WHERE id=$1", second)
	appendRow := func(exp int64, a Activity) int64 {
		t.Helper()
		id, err := d.Exploration(exp).AppendActivity(a)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	old := appendRow(first, Activity{Kind: "tool_use", Tool: "cache-test", ToolUseID: "shared", Detail: "older command"})
	appendRow(first, Activity{Kind: "tool_result", Tool: "cache-test", ToolUseID: "shared", Detail: "superseded", IsError: true})
	appendRow(first, Activity{Kind: "tool_result", Tool: "cache-test", ToolUseID: "shared", Detail: "correct output"})
	appendRow(second, Activity{Kind: "tool_use", Tool: "cache-test", ToolUseID: "shared", Detail: "foreign command"})
	appendRow(second, Activity{Kind: "tool_result", Tool: "cache-test", ToolUseID: "shared", Detail: "foreign output", IsError: true})
	newest := appendRow(first, Activity{Kind: "tool_use", Tool: "cache-test", ToolUseID: "new", Detail: "new command"})

	page, total, err := d.ListCommands(&first, "", 0, 1)
	if err != nil || total != 2 || len(page) != 1 || page[0].ID != newest {
		t.Fatalf("first page=%+v total=%d err=%v", page, total, err)
	}
	page, total, err = d.ListCommands(&first, "", 1, 1)
	if err != nil || total != 2 || len(page) != 1 || page[0].ID != old ||
		page[0].Output != "correct output" || page[0].IsError {
		t.Fatalf("second page=%+v total=%d err=%v", page, total, err)
	}
	page, total, err = d.ListCommands(&first, "older", 0, 50)
	if err != nil || total != 1 || len(page) != 1 || page[0].ID != old {
		t.Fatalf("search=%+v total=%d err=%v", page, total, err)
	}
	page, _, err = d.ListCommands(&first, "", 99, 50)
	if err != nil || len(page) != 0 {
		t.Fatalf("empty page=%+v err=%v", page, err)
	}
	stats, err := d.ToolStats(&first, "")
	if err != nil || len(stats) != 1 || stats[0].Total != 2 || stats[0].Errors != 0 {
		t.Fatalf("stats=%+v err=%v", stats, err)
	}

	// Expiration must expose writes that arrived during the count cache TTL.
	appendRow(first, Activity{Kind: "tool_use", Tool: "cache-test", ToolUseID: "later"})
	key := commandCountKey{ExplorationID: first, Filtered: true}
	entry := d.commandCounts[key]
	entry.mu.Lock()
	entry.until = time.Time{}
	entry.mu.Unlock()
	_, total, err = d.ListCommands(&first, "", 0, 50)
	if err != nil || total != 3 {
		t.Fatalf("refreshed total=%d err=%v", total, err)
	}
}
