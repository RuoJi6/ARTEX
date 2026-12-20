package server

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/llm"
)

type noopIdleProvider struct{}

func (noopIdleProvider) Complete(context.Context, llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	return llm.Message{}, "", llm.Usage{}, errors.New("noopIdleProvider should not be called")
}

func (noopIdleProvider) Stream(context.Context, llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(func(llm.StreamEvent, error) bool) {}
}

// countingConfigDB is an in-memory sql/driver backing a real *db.DB so tests
// can measure exact SELECT counts against the agents and settings tables without
// needing a live PostgreSQL server.
type countingConfigDB struct {
	mu              sync.Mutex
	agents          map[string]*db.Agent
	settings        map[string]string
	profiles        map[int64]*db.LLMProfile
	agentQueries    atomic.Int64
	settingsQueries atomic.Int64
}

func (c *countingConfigDB) Connect(context.Context) (driver.Conn, error) {
	return &countingConfigConn{store: c}, nil
}

func (c *countingConfigDB) Driver() driver.Driver { return &countingConfigDriver{store: c} }

type countingConfigDriver struct{ store *countingConfigDB }

func (d *countingConfigDriver) Open(string) (driver.Conn, error) {
	return &countingConfigConn{store: d.store}, nil
}

type countingConfigConn struct{ store *countingConfigDB }

func (*countingConfigConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("Prepare not implemented")
}
func (*countingConfigConn) Close() error              { return nil }
func (*countingConfigConn) Begin() (driver.Tx, error) { return &countingConfigTx{}, nil }
func (*countingConfigConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return &countingConfigTx{}, nil
}

type countingConfigTx struct{}

func (*countingConfigTx) Commit() error   { return nil }
func (*countingConfigTx) Rollback() error { return nil }

func (c *countingConfigConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	q := strings.TrimSpace(query)
	switch {
	case strings.Contains(q, "FROM settings WHERE key=$1"):
		c.store.settingsQueries.Add(1)
		key, _ := args[0].Value.(string)
		c.store.mu.Lock()
		val, ok := c.store.settings[key]
		c.store.mu.Unlock()
		if !ok {
			return &countingConfigRows{cols: []string{"value"}}, nil
		}
		return &countingConfigRows{cols: []string{"value"}, rows: [][]driver.Value{{val}}}, nil

	case strings.Contains(q, "FROM agents WHERE key=$1") && strings.Contains(q, "llm_profile_id"):
		c.store.agentQueries.Add(1)
		key, _ := args[0].Value.(string)
		c.store.mu.Lock()
		a := c.store.agents[key]
		var prof any
		var row []driver.Value
		if a != nil {
			if a.LLMProfileID != nil {
				prof = *a.LLMProfileID
			}
			row = []driver.Value{
				a.ID, a.Key, a.Name, a.Description, a.Role, a.Builtin, a.Enabled,
				int64(a.MaxTurns), int64(a.RunSecs), a.WebSearch, a.InteractiveShell,
				a.WrapupPrompt, int64(a.WrapupMaxTurns), a.TaskTimeoutWrapupPrompt,
				int64(a.TaskTimeoutWrapupMaxTurns), a.TriggerRunMode, a.TriggerMergeMode,
				int64(a.TriggerMaxParallel), prof,
			}
		}
		c.store.mu.Unlock()
		cols := []string{
			"id", "key", "name", "description", "role", "builtin", "enabled",
			"max_turns", "run_seconds", "web_search", "interactive_shell",
			"wrapup_prompt", "wrapup_max_turns", "task_timeout_wrapup_prompt",
			"task_timeout_wrapup_max_turns", "trigger_run_mode", "trigger_merge_mode",
			"trigger_max_parallel", "llm_profile_id",
		}
		if row == nil {
			return &countingConfigRows{cols: cols}, nil
		}
		return &countingConfigRows{cols: cols, rows: [][]driver.Value{row}}, nil

	case strings.Contains(q, "SELECT id FROM agents WHERE key=$1 FOR UPDATE"):
		key, _ := args[0].Value.(string)
		c.store.mu.Lock()
		a := c.store.agents[key]
		c.store.mu.Unlock()
		if a == nil {
			return &countingConfigRows{cols: []string{"id"}}, nil
		}
		return &countingConfigRows{cols: []string{"id"}, rows: [][]driver.Value{{a.ID}}}, nil

	case strings.Contains(q, "SELECT id FROM llm_profiles WHERE id=$1 FOR KEY SHARE"):
		id, _ := args[0].Value.(int64)
		c.store.mu.Lock()
		_, ok := c.store.profiles[id]
		c.store.mu.Unlock()
		if !ok {
			return &countingConfigRows{cols: []string{"id"}}, nil
		}
		return &countingConfigRows{cols: []string{"id"}, rows: [][]driver.Value{{id}}}, nil

	case strings.Contains(q, "SELECT format FROM llm_profiles WHERE id=$1"):
		id, _ := args[0].Value.(int64)
		c.store.mu.Lock()
		p := c.store.profiles[id]
		c.store.mu.Unlock()
		if p == nil {
			return &countingConfigRows{cols: []string{"format"}}, nil
		}
		return &countingConfigRows{cols: []string{"format"}, rows: [][]driver.Value{{p.Format}}}, nil
	}
	return nil, fmt.Errorf("unexpected countingConfigDB query: %s", q)
}

func (c *countingConfigConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	q := strings.TrimSpace(query)
	c.store.mu.Lock()
	defer c.store.mu.Unlock()
	switch {
	case strings.Contains(q, "INSERT INTO settings(key, value)"):
		key, _ := args[0].Value.(string)
		val, _ := args[1].Value.(string)
		c.store.settings[key] = val
		return driver.RowsAffected(1), nil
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
	}
	return nil, fmt.Errorf("unexpected countingConfigDB exec: %s", q)
}

type countingConfigRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *countingConfigRows) Columns() []string { return r.cols }
func (r *countingConfigRows) Close() error      { return nil }
func (r *countingConfigRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

func newIdleTestTask(id, status string, paused, queued bool) *Task {
	return &Task{
		ID:                   id,
		Status:               status,
		Paused:               paused,
		Queued:               queued,
		PlanHeartbeatSeconds: db.MinPlanHeartbeatSeconds,
		notify:               make(chan struct{}, 1),
	}
}

func waitRuntimeExited(t *testing.T, rt *taskRuntime, timeout time.Duration) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		rt.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
		t.Fatalf("timed out waiting for task runtime goroutines to exit (active=%d)", rt.active.Load())
	}
}

// 1. Opening / setActive() on a terminal (or paused) task must NOT start runtime loops.
func TestSetActiveDoesNotStartTerminalOrPausedTask(t *testing.T) {
	tasks := map[string]*Task{
		"1": newIdleTestTask("1", "done", false, false),
		"2": newIdleTestTask("2", "failed", false, false),
		"3": newIdleTestTask("3", "timeout", false, false),
		"4": newIdleTestTask("4", "created", true, false),
		"5": newIdleTestTask("5", "created", false, true),
		"6": newIdleTestTask("6", "created", false, false),
	}
	m := &Manager{tasks: tasks}
	e := NewEngine(m)
	e.SetAuthoritativeAgentResolver(func(*Task) (*agent.Planner, *agent.Worker) { return nil, nil })
	s := &Server{m: m, engine: e, ctx: t.Context()}
	t.Cleanup(func() {
		for id := range tasks {
			e.StopTask(id)
		}
	})

	callSetActive := func(id string) {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"id": id})
		req := httptest.NewRequest(http.MethodPost, "/api/active", strings.NewReader(string(body)))
		rec := httptest.NewRecorder()
		s.setActive(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("setActive(%s) status=%d body=%s", id, rec.Code, rec.Body.String())
		}
	}

	for _, id := range []string{"1", "2", "3", "4", "5"} {
		callSetActive(id)
		if e.Started(id) {
			t.Fatalf("setActive(%s, status=%s, paused=%v, queued=%v) unexpectedly started engine",
				id, tasks[id].Status, tasks[id].Paused, tasks[id].Queued)
		}
		if actual, _ := e.WorkerCounts(tasks[id]); actual != 0 {
			t.Fatalf("setActive(%s) spawned %d workers, want 0", id, actual)
		}
		e.runtimeMu.Lock()
		rt := e.runtimes[id]
		e.runtimeMu.Unlock()
		if rt != nil {
			t.Fatalf("setActive(%s) created taskRuntime, want nil", id)
		}
	}

	// Opening a normal active task still starts its runtime loops.
	callSetActive("6")
	if !e.Started("6") {
		t.Fatal("setActive on active task did not start engine")
	}
	if actual, _ := e.WorkerCounts(tasks["6"]); actual == 0 {
		t.Fatal("setActive on active task did not start workers")
	}
}

// 2. restoreTaskRuntimes() skips paused tasks, and resuming a paused task starts the runtime properly.
func TestRestoreTaskRuntimesSkipsPausedAndResumeStartsRuntime(t *testing.T) {
	pausedTask := newIdleTestTask("10", "created", true, false)
	queuedTask := newIdleTestTask("11", "created", false, true)
	doneTask := newIdleTestTask("12", "done", false, false)
	activeTask := newIdleTestTask("13", "created", false, false)

	m := &Manager{
		tasks: map[string]*Task{
			pausedTask.ID: pausedTask,
			queuedTask.ID: queuedTask,
			doneTask.ID:   doneTask,
			activeTask.ID: activeTask,
		},
	}
	e := NewEngine(m)
	e.SetAuthoritativeAgentResolver(func(*Task) (*agent.Planner, *agent.Worker) { return nil, nil })
	s := &Server{m: m, engine: e, ctx: t.Context()}
	// Simulate persisted pause flag restored on reload.
	e.Pause(pausedTask.ID, agent.AbortPausedOnReload)
	t.Cleanup(func() {
		for id := range m.tasks {
			e.StopTask(id)
		}
	})

	s.restoreTaskRuntimes()

	if e.Started(pausedTask.ID) {
		t.Fatal("restoreTaskRuntimes started loops for a paused task")
	}
	if actual, _ := e.WorkerCounts(pausedTask); actual != 0 {
		t.Fatalf("restoreTaskRuntimes spawned %d workers for paused task, want 0", actual)
	}
	if e.Started(queuedTask.ID) {
		t.Fatal("restoreTaskRuntimes started loops for a queued task")
	}
	if e.Started(doneTask.ID) {
		t.Fatal("restoreTaskRuntimes started loops for a terminal task")
	}
	if !e.Started(activeTask.ID) {
		t.Fatal("restoreTaskRuntimes did not start loops for an active task")
	}

	// Resuming the paused task via startAdmittedTask must start the runtime and clear the pause barrier.
	pausedTask.updateLifecycle(func(st *taskLifecycleState) { st.Paused = false })
	s.startAdmittedTask(pausedTask, "resume")
	if !e.Started(pausedTask.ID) {
		t.Fatal("resuming paused task did not start runtime loops")
	}
	if e.IsPaused(pausedTask.ID) {
		t.Fatal("resuming paused task left pause barrier set")
	}
	if actual, _ := e.WorkerCounts(pausedTask); actual != defaultWorkers {
		t.Fatalf("resumed task worker count = %d, want %d", actual, defaultWorkers)
	}
}

// PG-backed integration verification of restoreTaskRuntimes + applyTaskControl("resume").
func TestRestoreTaskRuntimesPGSkipsPausedAndResumeStartsRuntime(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable (%v) - skipping", err)
	}
	defer m.Close()

	task, err := m.CreateTask("paused restore test", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = m.DeleteTask(task.ID, DeleteTaskOptions{}) }()

	if _, err := task.Store.AddNode(db.KindGoal, map[string]any{"text": "verify resume"}, 0, "open", "system", nil); err != nil {
		t.Fatal(err)
	}
	id, _ := strconv.ParseInt(task.ID, 10, 64)
	if err := m.pg.SetPaused(id, true); err != nil {
		t.Fatal(err)
	}
	// Reload into a fresh Manager/Server to exercise LoadExisting + restoreTaskRuntimes.
	m2 := &Manager{dir: m.dir, pg: m.pg, assets: m.assets, tasks: map[string]*Task{}}
	e := NewEngine(m2)
	e.SetAuthoritativeAgentResolver(func(*Task) (*agent.Planner, *agent.Worker) {
		return &agent.Planner{}, &agent.Worker{}
	})
	s := &Server{m: m2, engine: e, ctx: t.Context(), taskAgents: map[string]*taskAgentBundle{}}
	s.restoreTaskRuntimes()
	t.Cleanup(func() {
		for _, item := range m2.List() {
			e.StopTask(item.ID)
		}
	})

	reloaded, ok := m2.Task(task.ID)
	if !ok {
		t.Fatalf("reloaded task %s not found", task.ID)
	}
	if !e.IsPaused(reloaded.ID) {
		t.Fatal("reloaded paused task did not restore engine pause barrier")
	}
	if e.Started(reloaded.ID) {
		t.Fatal("restoreTaskRuntimes started loops for persisted paused task")
	}

	res, err := s.applyTaskControl(reloaded, "resume")
	if err != nil {
		t.Fatalf("applyTaskControl(resume): %v", err)
	}
	if res.Paused || res.Queued || res.Status != "running" {
		t.Fatalf("resume result = %+v, want running unpaused unqueued", res)
	}
	if !e.Started(reloaded.ID) {
		t.Fatal("resumed task did not start runtime loops")
	}
	if e.IsPaused(reloaded.ID) {
		t.Fatal("resumed task still marked paused in engine")
	}
}

// 3. A task reaching terminal state exits its workerLoop/plannerLoop cleanly (no leaked goroutines)
// and can be cleanly reopened later.
func TestTerminalTransitionExitsRuntimeLoopsAndAllowsReopen(t *testing.T) {
	for _, status := range []string{"done", "failed", "timeout"} {
		t.Run(status, func(t *testing.T) {
			task := newIdleTestTask("20", "running", false, false)
			m := &Manager{tasks: map[string]*Task{task.ID: task}}
			e := NewEngine(m)
			e.debounce = 5 * time.Millisecond
			e.SetAuthoritativeAgentResolver(func(*Task) (*agent.Planner, *agent.Worker) {
				return &agent.Planner{}, &agent.Worker{}
			})
			defer e.StopTask(task.ID)

			e.Run(t.Context(), task)
			if !e.Started(task.ID) {
				t.Fatal("engine did not start task")
			}
			if actual, _ := e.WorkerCounts(task); actual != defaultWorkers {
				t.Fatalf("worker count = %d, want %d", actual, defaultWorkers)
			}
			e.runtimeMu.Lock()
			rt1 := e.runtimes[task.ID]
			e.runtimeMu.Unlock()
			if rt1 == nil {
				t.Fatal("missing taskRuntime after Run")
			}
			// 1 plannerLoop + defaultWorkers workerLoops.
			if got := rt1.active.Load(); got != int64(1+defaultWorkers) {
				t.Fatalf("active goroutines = %d, want %d", got, 1+defaultWorkers)
			}

			// Transition task to terminal status and fire the Manager terminal hook.
			task.updateLifecycle(func(st *taskLifecycleState) { st.Status = status })
			m.notifyTaskTerminal(task.ID, status)

			// Every plannerLoop and workerLoop goroutine must exit promptly.
			waitRuntimeExited(t, rt1, 2*time.Second)

			if e.Started(task.ID) {
				t.Fatal("Started remained true after terminal transition")
			}
			if actual, _ := e.WorkerCounts(task); actual != 0 {
				t.Fatalf("WorkerCounts actual = %d after terminal transition, want 0", actual)
			}
			if got := rt1.active.Load(); got != 0 {
				t.Fatalf("active goroutines after exit = %d, want 0", got)
			}

			// Reopening the terminal task must cleanly allocate a new runtime and start loops again.
			task.updateLifecycle(func(st *taskLifecycleState) { st.Status = "running" })
			e.Run(t.Context(), task)
			if !e.Started(task.ID) {
				t.Fatal("reopened task did not restart engine")
			}
			e.runtimeMu.Lock()
			rt2 := e.runtimes[task.ID]
			e.runtimeMu.Unlock()
			if rt2 == nil || rt2 == rt1 || rt2.ctx.Err() != nil {
				t.Fatalf("reopened task did not receive a fresh live runtime (rt1=%p rt2=%p)", rt1, rt2)
			}
			if actual, _ := e.WorkerCounts(task); actual != defaultWorkers {
				t.Fatalf("reopened worker count = %d, want %d", actual, defaultWorkers)
			}
		})
	}
}

// 4. An idle or paused task must NOT trigger repeated GetAgentByKey / GetSetting DB queries,
// while preserving hot-reload when bindings or pool toggles change.
func TestIdleAndPausedTasksDoNotHammerAgentsOrSettingsDB(t *testing.T) {
	boundProfileID := int64(7)
	store := &countingConfigDB{
		agents: map[string]*db.Agent{
			"planner": {ID: 1, Key: "planner", Name: "Planner", Role: "planner", Builtin: true, Enabled: true},
			"worker":  {ID: 2, Key: "worker", Name: "Worker", Role: "worker", Builtin: true, Enabled: true, LLMProfileID: &boundProfileID},
		},
		settings: map[string]string{
			settingLLMPoolOn:           "false",
			settingLLMPoolBindFallback: "false",
			settingWorkers:             "3",
		},
		profiles: map[int64]*db.LLMProfile{
			boundProfileID: {ID: boundProfileID, Name: "bound", Format: "openai", Model: "gpt-test", APIKey: "k"},
		},
	}
	pg := &db.DB{DB: sql.OpenDB(store)}
	t.Cleanup(func() { _ = pg.Close() })

	pausedTask := newIdleTestTask("30", "running", true, false)
	idleTask := newIdleTestTask("31", "running", false, false)

	m := &Manager{
		dir: t.TempDir(),
		pg:  pg,
		tasks: map[string]*Task{
			pausedTask.ID: pausedTask,
			idleTask.ID:   idleTask,
		},
	}
	e := NewEngine(m)
	s := &Server{
		m:      m,
		engine: e,
		ctx:    t.Context(),
		provByProfile: map[int64]*provEntry{
			boundProfileID: {prov: noopIdleProvider{}, cfg: agent.Config{Model: "gpt-test"}},
		},
		taskAgents: map[string]*taskAgentBundle{
			pausedTask.ID: {pl: &agent.Planner{}, wk: &agent.Worker{}, pinnedWorkers: map[int64]*agent.Worker{}},
			idleTask.ID:   {pl: &agent.Planner{}, wk: &agent.Worker{}, pinnedWorkers: map[int64]*agent.Worker{}},
		},
	}
	var resolverCalls atomic.Int64
	e.SetAuthoritativeAgentResolver(func(task *Task) (*agent.Planner, *agent.Worker) {
		resolverCalls.Add(1)
		if !s.taskRuntimeAvailable(task, "planner", "worker") {
			return nil, nil
		}
		b := s.agentsForTask(task)
		return b.pl, b.wk
	})
	t.Cleanup(func() {
		e.StopTask(pausedTask.ID)
		e.StopTask(idleTask.ID)
	})

	// Part A: A paused task with live loops must NEVER invoke snapshotFor / taskRuntimeAvailable
	// or hit agents/settings on its loop ticks (both workerLoop and plannerLoop).
	e.debounce = 20 * time.Millisecond
	e.Pause(pausedTask.ID, agent.AbortPausedByUser)
	e.Run(t.Context(), pausedTask)
	// Let the initial ReconcileWorkers settings reads settle, then reset counters.
	time.Sleep(50 * time.Millisecond)
	store.agentQueries.Store(0)
	store.settingsQueries.Store(0)
	resolverCalls.Store(0)

	// Explicitly wake plannerLoop while paused as well as letting workerLoops tick.
	pausedTask.Notify()
	time.Sleep(1200 * time.Millisecond)
	if got := resolverCalls.Load(); got != 0 {
		t.Fatalf("paused task called authoritative resolver %d times, want 0", got)
	}
	if got := store.agentQueries.Load(); got != 0 {
		t.Fatalf("paused task queried agents table %d times, want 0", got)
	}
	if got := store.settingsQueries.Load(); got != 0 {
		t.Fatalf("paused task queried settings table %d times, want 0", got)
	}
	e.StopTask(pausedTask.ID)

	// Part B: An idle running task with global LLM configured must do 0 agents / 0 settings queries.
	s.cfgMu.Lock()
	s.llmOn = true
	s.llmProv = noopIdleProvider{}
	s.llmCfg = agent.Config{Model: "global-test"}
	s.cfgMu.Unlock()

	e.Run(t.Context(), idleTask)
	time.Sleep(50 * time.Millisecond)
	store.agentQueries.Store(0)
	store.settingsQueries.Store(0)
	resolverCalls.Store(0)

	time.Sleep(1000 * time.Millisecond)
	if resolverCalls.Load() == 0 {
		t.Fatal("expected idle running worker loops to execute at least one tick")
	}
	if got := store.agentQueries.Load(); got != 0 {
		t.Fatalf("idle running task (global LLM ready) queried agents %d times, want 0", got)
	}
	if got := store.settingsQueries.Load(); got != 0 {
		t.Fatalf("idle running task (global LLM ready) queried settings %d times, want 0", got)
	}

	// Part C: Even when NO global LLM is configured (unboundReady == false) and roles are checked
	// repeatedly, agents and pool settings are cached so DB queries stay O(1) instead of O(ticks).
	s.cfgMu.Lock()
	s.llmOn = false
	s.llmProv = nil
	s.cfgMu.Unlock()

	store.agentQueries.Store(0)
	store.settingsQueries.Store(0)
	for range 50 {
		_ = s.taskRuntimeAvailable(idleTask, "planner", "worker")
		_, _, _ = s.agentBindingProvider("worker")
	}
	if got := store.agentQueries.Load(); got > 2 {
		t.Fatalf("50 repeated taskRuntimeAvailable/agentBindingProvider calls queried agents %d times, want <= 2", got)
	}
	if got := store.settingsQueries.Load(); got > 2 {
		t.Fatalf("50 repeated taskRuntimeAvailable/agentBindingProvider calls queried settings %d times, want <= 2", got)
	}

	// Part D: Hot-reload still works immediately when bindings or pool toggles change.
	if err := pg.SetAgentLLMProfile("planner", &boundProfileID); err != nil {
		t.Fatalf("SetAgentLLMProfile(planner): %v", err)
	}
	if !s.taskRuntimeAvailable(idleTask, "planner", "worker") {
		t.Fatal("taskRuntimeAvailable did not observe newly bound planner profile")
	}
	if err := m.SetLLMPoolEnabled(true); err != nil {
		t.Fatalf("SetLLMPoolEnabled(true): %v", err)
	}
	if !m.LLMPoolEnabled() {
		t.Fatal("LLMPoolEnabled did not hot-reload to true")
	}
	if err := m.SetLLMPoolBindFallback(true); err != nil {
		t.Fatalf("SetLLMPoolBindFallback(true): %v", err)
	}
	if !m.LLMPoolBindFallback() {
		t.Fatal("LLMPoolBindFallback did not hot-reload to true")
	}
}
