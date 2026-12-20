package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type fakeAgentStore struct {
	mu            sync.Mutex
	agents        map[string]*Agent
	agentQueries  atomic.Int64
	closed        atomic.Bool
	nextAgentID   int64
	profileFormat map[int64]string
}

type fakeAgentDriver struct {
	store *fakeAgentStore
}

func (d *fakeAgentDriver) Open(_ string) (driver.Conn, error) {
	return &fakeAgentConn{store: d.store}, nil
}

type fakeAgentConn struct {
	store *fakeAgentStore
}

func (c *fakeAgentConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("Prepare not implemented")
}

func (c *fakeAgentConn) Close() error { return nil }

func (c *fakeAgentConn) Begin() (driver.Tx, error) {
	return &fakeAgentTx{}, nil
}

func (c *fakeAgentConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return &fakeAgentTx{}, nil
}

type fakeAgentTx struct{}

func (*fakeAgentTx) Commit() error   { return nil }
func (*fakeAgentTx) Rollback() error { return nil }

func (c *fakeAgentConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	q := strings.TrimSpace(query)
	switch {
	case strings.Contains(q, "FROM agents WHERE key=$1") && strings.Contains(q, "llm_profile_id"):
		c.store.agentQueries.Add(1)
		key, _ := args[0].Value.(string)
		c.store.mu.Lock()
		a := cloneAgent(c.store.agents[key])
		c.store.mu.Unlock()
		if a == nil {
			return &fakeAgentRows{}, nil
		}
		var prof any
		if a.LLMProfileID != nil {
			prof = *a.LLMProfileID
		}
		return &fakeAgentRows{
			cols: []string{
				"id", "key", "name", "description", "role", "builtin", "enabled",
				"max_turns", "run_seconds", "web_search", "interactive_shell",
				"wrapup_prompt", "wrapup_max_turns", "task_timeout_wrapup_prompt",
				"task_timeout_wrapup_max_turns", "trigger_run_mode", "trigger_merge_mode",
				"trigger_max_parallel", "llm_profile_id",
			},
			rows: [][]driver.Value{{
				a.ID, a.Key, a.Name, a.Description, a.Role, a.Builtin, a.Enabled,
				int64(a.MaxTurns), int64(a.RunSecs), a.WebSearch, a.InteractiveShell,
				a.WrapupPrompt, int64(a.WrapupMaxTurns), a.TaskTimeoutWrapupPrompt,
				int64(a.TaskTimeoutWrapupMaxTurns), a.TriggerRunMode, a.TriggerMergeMode,
				int64(a.TriggerMaxParallel), prof,
			}},
		}, nil

	case strings.Contains(q, "SELECT id FROM agents WHERE key=$1 FOR UPDATE"):
		key, _ := args[0].Value.(string)
		c.store.mu.Lock()
		a := c.store.agents[key]
		c.store.mu.Unlock()
		if a == nil {
			return &fakeAgentRows{cols: []string{"id"}}, nil
		}
		return &fakeAgentRows{cols: []string{"id"}, rows: [][]driver.Value{{a.ID}}}, nil

	case strings.Contains(q, "SELECT id FROM llm_profiles WHERE id=$1 FOR KEY SHARE"):
		id, _ := args[0].Value.(int64)
		c.store.mu.Lock()
		_, ok := c.store.profileFormat[id]
		c.store.mu.Unlock()
		if !ok {
			return &fakeAgentRows{cols: []string{"id"}}, nil
		}
		return &fakeAgentRows{cols: []string{"id"}, rows: [][]driver.Value{{id}}}, nil

	case strings.Contains(q, "SELECT format FROM llm_profiles WHERE id=$1"):
		id, _ := args[0].Value.(int64)
		c.store.mu.Lock()
		format := c.store.profileFormat[id]
		c.store.mu.Unlock()
		return &fakeAgentRows{cols: []string{"format"}, rows: [][]driver.Value{{format}}}, nil

	case strings.Contains(q, "INSERT INTO agents("):
		key, _ := args[0].Value.(string)
		name, _ := args[1].Value.(string)
		desc, _ := args[2].Value.(string)
		c.store.mu.Lock()
		c.store.nextAgentID++
		a := &Agent{
			ID: c.store.nextAgentID, Key: key, Name: name, Description: desc,
			Role: "assistant", Builtin: false, Enabled: true, RunSecs: 600,
			TriggerRunMode: "serial", TriggerMergeMode: "all", TriggerMaxParallel: 5,
		}
		c.store.agents[key] = a
		c.store.mu.Unlock()
		return &fakeAgentRows{
			cols: []string{
				"id", "key", "name", "description", "role", "builtin", "enabled",
				"max_turns", "run_seconds", "web_search", "interactive_shell",
				"wrapup_prompt", "wrapup_max_turns", "task_timeout_wrapup_prompt",
				"task_timeout_wrapup_max_turns", "trigger_run_mode", "trigger_merge_mode",
				"trigger_max_parallel", "llm_profile_id",
			},
			rows: [][]driver.Value{{
				a.ID, a.Key, a.Name, a.Description, a.Role, a.Builtin, a.Enabled,
				int64(a.MaxTurns), int64(a.RunSecs), a.WebSearch, a.InteractiveShell,
				a.WrapupPrompt, int64(a.WrapupMaxTurns), a.TaskTimeoutWrapupPrompt,
				int64(a.TaskTimeoutWrapupMaxTurns), a.TriggerRunMode, a.TriggerMergeMode,
				int64(a.TriggerMaxParallel), nil,
			}},
		}, nil
	}
	return nil, fmt.Errorf("unexpected query: %s", q)
}

func (c *fakeAgentConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	q := strings.TrimSpace(query)
	c.store.mu.Lock()
	defer c.store.mu.Unlock()
	switch {
	case strings.Contains(q, "UPDATE agents SET llm_profile_id=$1 WHERE id=$2"):
		agentID, _ := args[1].Value.(int64)
		var profID *int64
		if args[0].Value != nil {
			v := args[0].Value.(int64)
			profID = &v
		}
		for _, a := range c.store.agents {
			if a.ID == agentID {
				a.LLMProfileID = profID
			}
		}
		return driver.RowsAffected(1), nil
	case strings.Contains(q, "UPDATE agents SET max_turns=$1 WHERE key=$2"):
		maxTurns := int(args[0].Value.(int64))
		key := args[1].Value.(string)
		if a := c.store.agents[key]; a != nil {
			a.MaxTurns = maxTurns
		}
		return driver.RowsAffected(1), nil
	case strings.Contains(q, "DELETE FROM agents WHERE key=$1"):
		key := args[0].Value.(string)
		delete(c.store.agents, key)
		return driver.RowsAffected(1), nil
	}
	return nil, fmt.Errorf("unexpected exec: %s", q)
}

type fakeAgentRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *fakeAgentRows) Columns() []string { return r.cols }
func (r *fakeAgentRows) Close() error      { return nil }
func (r *fakeAgentRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

func openFakeAgentDB(t *testing.T, store *fakeAgentStore) *DB {
	t.Helper()
	sqlDB := sql.OpenDB(&fakeAgentConnector{store: store})
	d := &DB{DB: sqlDB}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

type fakeAgentConnector struct {
	store *fakeAgentStore
}

func (c *fakeAgentConnector) Connect(context.Context) (driver.Conn, error) {
	return &fakeAgentConn{store: c.store}, nil
}

func (c *fakeAgentConnector) Driver() driver.Driver {
	return &fakeAgentDriver{store: c.store}
}

func TestGetAgentByKeyCacheAndInvalidation(t *testing.T) {
	store := &fakeAgentStore{
		nextAgentID: 2,
		agents: map[string]*Agent{
			"worker": {ID: 1, Key: "worker", Name: "Worker", Role: "worker", Builtin: true, Enabled: true, MaxTurns: 20},
		},
		profileFormat: map[int64]string{42: "openai"},
	}
	d := openFakeAgentDB(t, store)

	// First read hits DB; subsequent reads serve from cache without hitting DB.
	for range 10 {
		a, err := d.GetAgentByKey("worker")
		if err != nil || a == nil {
			t.Fatalf("GetAgentByKey(worker) = %+v, %v", a, err)
		}
		if a.MaxTurns != 20 || a.LLMProfileID != nil {
			t.Fatalf("unexpected agent: %+v", a)
		}
		// Mutating returned pointer must not corrupt cached copy.
		fakeID := int64(999)
		a.LLMProfileID = &fakeID
		a.MaxTurns = 1234
	}
	if got := store.agentQueries.Load(); got != 1 {
		t.Fatalf("agent queries = %d, want 1", got)
	}

	// Negative lookup is cached too until CreateAgent invalidates it.
	for range 5 {
		a, err := d.GetAgentByKey("custom_new")
		if err != nil || a != nil {
			t.Fatalf("GetAgentByKey(custom_new) = %+v, %v; want nil", a, err)
		}
	}
	if got := store.agentQueries.Load(); got != 2 {
		t.Fatalf("agent queries after missing key = %d, want 2", got)
	}

	// Hot-reload: SetAgentLLMProfile invalidates the cached key immediately.
	profID := int64(42)
	if err := d.SetAgentLLMProfile("worker", &profID); err != nil {
		t.Fatalf("SetAgentLLMProfile: %v", err)
	}
	a, err := d.GetAgentByKey("worker")
	if err != nil || a == nil || a.LLMProfileID == nil || *a.LLMProfileID != 42 {
		t.Fatalf("agent after bind = %+v, %v; want llm_profile_id=42", a, err)
	}
	if got := store.agentQueries.Load(); got != 3 {
		t.Fatalf("agent queries after bind = %d, want 3", got)
	}

	// SetAgentMaxTurns invalidates the cached key immediately.
	if err := d.SetAgentMaxTurns("worker", 77); err != nil {
		t.Fatalf("SetAgentMaxTurns: %v", err)
	}
	a, err = d.GetAgentByKey("worker")
	if err != nil || a == nil || a.MaxTurns != 77 {
		t.Fatalf("agent after SetAgentMaxTurns = %+v, %v; want max_turns=77", a, err)
	}

	// CreateAgent / DeleteAgent invalidate the negative/positive cache entries.
	if _, err := d.CreateAgent("custom_new", "Custom", "desc"); err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}
	if got, err := d.GetAgentByKey("custom_new"); err != nil || got == nil || got.Name != "Custom" {
		t.Fatalf("GetAgentByKey after CreateAgent = %+v, %v", got, err)
	}
	if err := d.DeleteAgent("custom_new"); err != nil {
		t.Fatalf("DeleteAgent: %v", err)
	}
	if got, err := d.GetAgentByKey("custom_new"); err != nil || got != nil {
		t.Fatalf("GetAgentByKey after DeleteAgent = %+v, %v; want nil", got, err)
	}

	// Close clears the cache so subsequent reads surface the closed-DB error.
	if err := d.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := d.GetAgentByKey("worker"); err == nil {
		t.Fatal("GetAgentByKey succeeded after Close; want closed database error")
	}
}
