package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
)

func settlementFixture(t *testing.T) (*Engine, *Task, intentSettlement) {
	t.Helper()
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		if os.Getenv("ARTEX_PG_DSN") != "" {
			t.Fatalf("configured PostgreSQL unavailable: %v", err)
		}
		t.Skipf("PostgreSQL not configured: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	task, err := m.CreateTask("settlement fixture", "fixture", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.DeleteTask(task.ID, DeleteTaskOptions{}) })
	id, err := task.Store.AddIntent(map[string]any{"summary": "fixture"}, 0, nil, "test")
	if err != nil {
		t.Fatal(err)
	}
	generation, ok, err := task.Store.BeginIntentRun(t.Context(), id, "open", "work#1")
	if err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}
	return NewEngine(m), task, intentSettlement{1, task.ID, task.ExpID, id, generation, "done", ""}
}

func applyTo(task *Task) func(context.Context, intentSettlement) error {
	return func(ctx context.Context, r intentSettlement) error {
		return task.Store.SettleIntent(ctx, r.IntentID, r.Generation, "running", r.State, r.BlockedReason)
	}
}

func TestSettlementRetriesDatabaseFailureWithoutExecutingAgain(t *testing.T) {
	e, task, r := settlementFixture(t)
	path := filepath.Join(e.settlementDir(task), "pending.json")
	calls := 0
	err := commitSettlement(t.Context(), path, r, func(ctx context.Context, r intentSettlement) error {
		calls++
		if calls < 3 {
			return errors.New("database unavailable")
		}
		return applyTo(task)(ctx, r)
	}, time.Millisecond)
	if err != nil || calls != 3 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
	node, _ := task.Store.GetNode(r.IntentID)
	if node.State != "done" {
		t.Fatal(node.State)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("journal not retired")
	}
}

func TestSettlementLostCommitAcknowledgementIsIdempotent(t *testing.T) {
	e, task, r := settlementFixture(t)
	calls := 0
	err := commitSettlement(t.Context(), filepath.Join(e.settlementDir(task), "pending.json"), r, func(ctx context.Context, r intentSettlement) error {
		calls++
		if err := applyTo(task)(ctx, r); err != nil {
			return err
		}
		if calls == 1 {
			return errors.New("connection lost after commit")
		}
		return nil
	}, time.Millisecond)
	if err != nil || calls != 2 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
	node, _ := task.Store.GetNode(r.IntentID)
	if node.State != "done" {
		t.Fatal(node.State)
	}
}

func TestSettlementSurvivesShutdownAndReplaysBeforeReset(t *testing.T) {
	e, task, r := settlementFixture(t)
	path := filepath.Join(e.settlementDir(task), "1.json")
	// Use the canonical name, which recovery checks against the record identity.
	path = filepath.Join(e.settlementDir(task), settlementFilename(r))
	ctx, cancel := context.WithCancel(t.Context())
	err := commitSettlement(ctx, path, r, func(context.Context, intentSettlement) error { cancel(); return errors.New("offline") }, time.Millisecond)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	restarted := NewEngine(e.m)
	if err := restarted.replayIntentSettlements(t.Context(), task); err != nil {
		t.Fatal(err)
	}
	if _, err := task.Store.ResetRunningIntents(); err != nil {
		t.Fatal(err)
	}
	node, _ := task.Store.GetNode(r.IntentID)
	if node.State != "done" {
		t.Fatalf("completed work would be rerun: %s", node.State)
	}
}

func TestSettlementOldGenerationCannotOverwriteRerun(t *testing.T) {
	e, task, r := settlementFixture(t)
	r.State = "blocked"
	if err := applyTo(task)(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	if ok, err := task.Store.ReopenIntent(r.IntentID); err != nil || !ok {
		t.Fatal(err)
	}
	next, ok, err := task.Store.BeginIntentRun(t.Context(), r.IntentID, "open", "work#2")
	if err != nil || !ok || next <= r.Generation {
		t.Fatalf("generation fence: %d %v", next, err)
	}
	path := filepath.Join(e.settlementDir(task), settlementFilename(r))
	if err := writeSettlement(path, r); err != nil {
		t.Fatal(err)
	}
	if err := e.replayIntentSettlements(t.Context(), task); err != nil {
		t.Fatal(err)
	}
	node, _ := task.Store.GetNode(r.IntentID)
	if node.State != "running" || node.Owner != "work#2" {
		t.Fatalf("overwritten: %+v", node)
	}
}

func TestSettlementRespectsConcurrentPause(t *testing.T) {
	e, task, r := settlementFixture(t)
	if ok, err := task.Store.CompareAndSetIntentState(r.IntentID, "running", "paused"); err != nil || !ok {
		t.Fatal(err)
	}
	err := commitSettlement(t.Context(), filepath.Join(e.settlementDir(task), settlementFilename(r)), r, applyTo(task), time.Millisecond)
	if !errors.Is(err, db.ErrIntentStateConflict) {
		t.Fatal(err)
	}
	node, _ := task.Store.GetNode(r.IntentID)
	if node.State != "paused" {
		t.Fatal(node.State)
	}
}

func TestSettlementBlockedReasonIsRecovered(t *testing.T) {
	e, task, r := settlementFixture(t)
	r.State = "blocked"
	r.BlockedReason = db.IntentBlockedLLMQuota
	if err := writeSettlement(filepath.Join(e.settlementDir(task), settlementFilename(r)), r); err != nil {
		t.Fatal(err)
	}
	if err := e.replayIntentSettlements(t.Context(), task); err != nil {
		t.Fatal(err)
	}
	node, _ := task.Store.GetNode(r.IntentID)
	if node.State != "blocked" || node.BlockedReason != r.BlockedReason {
		t.Fatalf("%+v", node)
	}
}

func TestSettlementDiskFailureStillAcceptsConfirmedDatabaseCommit(t *testing.T) {
	e, task, r := settlementFixture(t)
	file := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(file, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := commitSettlement(t.Context(), filepath.Join(file, "pending.json"), r, applyTo(task), time.Millisecond); err != nil {
		t.Fatal(err)
	}
	_ = e
}

func TestSettlementCorruptJournalBlocksAllExecutionAdmission(t *testing.T) {
	e, task, r := settlementFixture(t)
	path := filepath.Join(e.settlementDir(task), settlementFilename(r))
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	e.Run(ctx, task)
	t.Cleanup(func() { e.StopTask(task.ID) })
	if e.beginTaskOperation(task.ID) {
		e.decInflight(task.ID)
		t.Fatal("recovery barrier bypassed")
	}
	e.ReconcileWorkers(task)
	node, _ := task.Store.GetNode(r.IntentID)
	if node.State != "running" {
		t.Fatal("reset ran before journal recovery")
	}
	if err := writeSettlement(path, r); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if _, recovering := e.recovering.Load(task.ID); !recovering {
			node, _ = task.Store.GetNode(r.IntentID)
			if node.State != "done" {
				t.Fatal(node.State)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("recovery did not unblock after journal repair")
}

func TestSettlementRecoveryWaitsForPreviouslyAdmittedWriter(t *testing.T) {
	e, task, r := settlementFixture(t)
	if !e.beginTaskOperation(task.ID) {
		t.Fatal("initial admission")
	}
	if err := writeSettlement(filepath.Join(e.settlementDir(task), settlementFilename(r)), r); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	e.Run(ctx, task)
	t.Cleanup(func() { e.StopTask(task.ID) })
	time.Sleep(30 * time.Millisecond)
	node, _ := task.Store.GetNode(r.IntentID)
	if node.State != "running" {
		t.Fatal("recovery raced an admitted writer")
	}
	e.decInflight(task.ID)
	waitWorkerCondition(t, func() bool { node, _ := task.Store.GetNode(r.IntentID); return node != nil && node.State == "done" })
}

func TestSettlementRetriesActualPostgresWriteFailure(t *testing.T) {
	e, task, r := settlementFixture(t)
	name := fmt.Sprintf("settlement_fault_%d", r.IntentID)
	_, err := e.m.pg.Exec(fmt.Sprintf(`CREATE FUNCTION %s() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN IF NEW.id=%d AND NEW.state='done' THEN RAISE EXCEPTION 'fixture database write unavailable' USING ERRCODE='53100'; END IF; RETURN NEW; END $$;
CREATE TRIGGER %s BEFORE UPDATE ON exploration_nodes FOR EACH ROW EXECUTE FUNCTION %s()`, name, r.IntentID, name, name))
	if err != nil {
		t.Fatal(err)
	}
	cleanup := func() {
		e.m.pg.Exec(fmt.Sprintf("DROP TRIGGER IF EXISTS %s ON exploration_nodes; DROP FUNCTION IF EXISTS %s()", name, name))
	}
	t.Cleanup(cleanup)
	path := filepath.Join(e.settlementDir(task), settlementFilename(r))
	failed := make(chan struct{}, 1)
	done := make(chan error, 1)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		done <- commitSettlement(ctx, path, r, func(ctx context.Context, r intentSettlement) error {
			err := applyTo(task)(ctx, r)
			if err != nil {
				select {
				case failed <- struct{}{}:
				default:
				}
			}
			return err
		}, 10*time.Millisecond)
	}()
	select {
	case <-failed:
	case <-time.After(5 * time.Second):
		t.Fatal("fault not observed")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("missing durable compensation", err)
	}
	node, _ := task.Store.GetNode(r.IntentID)
	if node.State != "running" {
		t.Fatal(node.State)
	}
	cleanup()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("write did not recover")
	}
	node, _ = task.Store.GetNode(r.IntentID)
	if node.State != "done" {
		t.Fatal(node.State)
	}
}
