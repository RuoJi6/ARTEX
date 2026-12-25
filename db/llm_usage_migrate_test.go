package db

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"
)

const legacyLLMUsageTableDDL = `
CREATE TABLE llm_usage (
    id             BIGSERIAL PRIMARY KEY,
    ts             TIMESTAMPTZ NOT NULL DEFAULT now(),
    task_id        TEXT,
    exploration_id BIGINT,
    worker         TEXT,
    model          TEXT,
    profile_name   TEXT,
    latency_ms     INTEGER,
    input_tokens   INTEGER NOT NULL DEFAULT 0,
    output_tokens  INTEGER NOT NULL DEFAULT 0,
    cache_read     INTEGER NOT NULL DEFAULT 0,
    cache_write    INTEGER NOT NULL DEFAULT 0,
    status         TEXT
)`

var measurementColumns = []string{"session_id", "finish_kind", "streaming", "usage_final", "ttft_ms", "last_output_ms"}

// openUsageSchemaDB opens a dedicated connection whose search_path is the given
// throwaway schema. It replaces testDSN's database search_path via a pgx runtime
// parameter so migration tests can create an old-shape llm_usage without ever
// touching the shared public table.
func openUsageSchemaDB(t *testing.T, dsn, schema string) (*DB, *sql.DB) {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil || u.Scheme == "" {
		t.Skipf("ARTEX_PG_DSN is not a URL DSN (%v); skipping schema-isolated migration test", err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	raw, err := sql.Open("pgx", u.String())
	if err != nil {
		t.Fatalf("open schema %q: %v", schema, err)
	}
	raw.SetMaxOpenConns(4)
	if err := raw.Ping(); err != nil {
		_ = raw.Close()
		t.Fatalf("ping schema %q: %v", schema, err)
	}
	return &DB{DB: raw}, raw
}

func createUsageTestSchema(t *testing.T, dsn, prefix string) (string, *sql.DB) {
	t.Helper()
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open admin connection: %v", err)
	}
	schema := fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
	if _, err := admin.Exec(`CREATE SCHEMA ` + schema); err != nil {
		_ = admin.Close()
		t.Fatalf("create schema %q: %v", schema, err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(`DROP SCHEMA IF EXISTS ` + schema + ` CASCADE`)
		_ = admin.Close()
	})
	return schema, admin
}

// TestLLMUsageMigrateFreshSchemaPG covers EnsureLLMUsageTable on an empty schema:
// the base CREATE TABLE already has every column and index, and running Ensure
// again stays an idempotent no-op.
func TestLLMUsageMigrateFreshSchemaPG(t *testing.T) {
	dsn := testDSN(t)
	schema, _ := createUsageTestSchema(t, dsn, "tps_usage_fresh")
	sd, raw := openUsageSchemaDB(t, dsn, schema)
	defer raw.Close()

	for i := 0; i < 2; i++ {
		if err := sd.EnsureLLMUsageTable(); err != nil {
			t.Fatalf("EnsureLLMUsageTable run %d on fresh schema: %v", i+1, err)
		}
	}
	for _, col := range measurementColumns {
		var n int
		if err := raw.QueryRow(`SELECT count(*) FROM information_schema.columns
			WHERE table_schema=$1 AND table_name='llm_usage' AND column_name=$2`, schema, col).Scan(&n); err != nil {
			t.Fatalf("inspect column %s: %v", col, err)
		}
		if n != 1 {
			t.Errorf("fresh schema missing column %s", col)
		}
	}
	for _, nullable := range measurementColumns {
		var isNullable string
		if err := raw.QueryRow(`SELECT is_nullable FROM information_schema.columns
			WHERE table_schema=$1 AND table_name='llm_usage' AND column_name=$2`, schema, nullable).Scan(&isNullable); err != nil {
			t.Fatalf("inspect nullability %s: %v", nullable, err)
		}
		if isNullable != "YES" {
			t.Errorf("column %s is_nullable=%q, want YES (old rows must read NULL)", nullable, isNullable)
		}
	}
	var idx int
	if err := raw.QueryRow(`SELECT count(*) FROM pg_indexes WHERE schemaname=$1 AND tablename='llm_usage' AND indexname='idx_llm_usage_session'`, schema).Scan(&idx); err != nil {
		t.Fatalf("inspect session index: %v", err)
	}
	if idx != 1 {
		t.Errorf("idx_llm_usage_session count=%d, want 1", idx)
	}

	ttft, last := 123, 456
	streaming, final := true, true
	if err := sd.InsertLLMUsage(&LLMUsage{
		TaskID: "t1", ExplorationID: 9, Worker: "worker", Model: "m", ProfileName: "p",
		LatencyMs: 500, InputTokens: 10, OutputTokens: 20, Status: "ok",
		SessionID: "exp9-worker-i3", FinishKind: FinishKindOK,
		Streaming: &streaming, UsageFinal: &final, TTFTMs: &ttft, LastOutputMs: &last,
	}); err != nil {
		t.Fatalf("insert new-shape row into fresh schema: %v", err)
	}
	var gotSession, gotFinish string
	var gotTTFT, gotLast int
	if err := raw.QueryRow(`SELECT session_id, finish_kind, ttft_ms, last_output_ms FROM llm_usage`).Scan(&gotSession, &gotFinish, &gotTTFT, &gotLast); err != nil {
		t.Fatalf("read new-shape row: %v", err)
	}
	if gotSession != "exp9-worker-i3" || gotFinish != FinishKindOK || gotTTFT != 123 || gotLast != 456 {
		t.Fatalf("round-trip=%q/%q/%d/%d", gotSession, gotFinish, gotTTFT, gotLast)
	}
}

// TestLLMUsageMigrateLegacyTablePG reproduces a pre-upgrade table (old columns
// only), runs the real EnsureLLMUsageTable twice, verifies NULL semantics for
// old rows, old-only inserts (Jev judge compatibility) and full new inserts.
func TestLLMUsageMigrateLegacyTablePG(t *testing.T) {
	dsn := testDSN(t)
	schema, _ := createUsageTestSchema(t, dsn, "tps_usage_legacy")
	sd, raw := openUsageSchemaDB(t, dsn, schema)
	defer raw.Close()

	if _, err := raw.Exec(legacyLLMUsageTableDDL); err != nil {
		t.Fatalf("create legacy table: %v", err)
	}
	var oldID int64
	if err := raw.QueryRow(`INSERT INTO llm_usage(task_id, worker, model, latency_ms, input_tokens, output_tokens, status)
		VALUES ('old-task','worker','old-model',900,20,12,'ok') RETURNING id`).Scan(&oldID); err != nil {
		t.Fatalf("insert legacy row: %v", err)
	}
	// Before migration the measurement columns must genuinely be absent.
	var before int
	if err := raw.QueryRow(`SELECT count(*) FROM information_schema.columns
		WHERE table_schema=$1 AND table_name='llm_usage' AND column_name='session_id'`, schema).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if before != 0 {
		t.Fatalf("fixture error: session_id already present in legacy table")
	}

	for i := 0; i < 2; i++ {
		if err := sd.EnsureLLMUsageTable(); err != nil {
			t.Fatalf("EnsureLLMUsageTable run %d on legacy table: %v", i+1, err)
		}
	}
	for _, col := range measurementColumns {
		var n int
		if err := raw.QueryRow(`SELECT count(*) FROM information_schema.columns
			WHERE table_schema=$1 AND table_name='llm_usage' AND column_name=$2`, schema, col).Scan(&n); err != nil {
			t.Fatalf("inspect column %s: %v", col, err)
		}
		if n != 1 {
			t.Errorf("migrated legacy table missing column %s", col)
		}
	}
	var idx int
	if err := raw.QueryRow(`SELECT count(*) FROM pg_indexes WHERE schemaname=$1 AND tablename='llm_usage' AND indexname='idx_llm_usage_session'`, schema).Scan(&idx); err != nil {
		t.Fatal(err)
	}
	if idx != 1 {
		t.Errorf("legacy table missing idx_llm_usage_session")
	}

	// Old row: all measurement columns are NULL, old values untouched.
	var (
		oldSession, oldFinish  sql.NullString
		oldStreaming, oldFinal sql.NullBool
		oldTTFT, oldLast       sql.NullInt64
		oldOutput              int
	)
	if err := raw.QueryRow(`SELECT session_id, finish_kind, streaming, usage_final, ttft_ms, last_output_ms, output_tokens
		FROM llm_usage WHERE id=$1`, oldID).Scan(&oldSession, &oldFinish, &oldStreaming, &oldFinal, &oldTTFT, &oldLast, &oldOutput); err != nil {
		t.Fatalf("read old row: %v", err)
	}
	if oldSession.Valid || oldFinish.Valid || oldStreaming.Valid || oldFinal.Valid || oldTTFT.Valid || oldLast.Valid {
		t.Errorf("old row measurement columns must be NULL: session=%v finish=%v streaming=%v usage_final=%v ttft=%v last=%v",
			oldSession, oldFinish, oldStreaming, oldFinal, oldTTFT, oldLast)
	}
	if oldOutput != 12 {
		t.Errorf("old row output_tokens=%d, want 12", oldOutput)
	}

	// Jev / legacy-caller shape: only old fields supplied; new columns must be NULL.
	if err := sd.InsertLLMUsage(&LLMUsage{
		Worker: "judge", Model: "jev-model", ProfileName: "jev-profile",
		LatencyMs: 800, InputTokens: 30, OutputTokens: 5, Status: "ok",
	}); err != nil {
		t.Fatalf("legacy-shape insert (Jev compatible): %v", err)
	}
	var jevID int64
	if err := raw.QueryRow(`SELECT id FROM llm_usage WHERE model='jev-model'`).Scan(&jevID); err != nil {
		t.Fatal(err)
	}
	var jevSession, jevFinish sql.NullString
	var jevStreaming, jevFinal sql.NullBool
	var jevTTFT, jevLast sql.NullInt64
	if err := raw.QueryRow(`SELECT session_id, finish_kind, streaming, usage_final, ttft_ms, last_output_ms FROM llm_usage WHERE id=$1`, jevID).
		Scan(&jevSession, &jevFinish, &jevStreaming, &jevFinal, &jevTTFT, &jevLast); err != nil {
		t.Fatal(err)
	}
	if jevSession.Valid || jevFinish.Valid || jevStreaming.Valid || jevFinal.Valid || jevTTFT.Valid || jevLast.Valid {
		t.Errorf("old-only insert wrote non-NULL measurement columns: %v %v %v %v %v %v",
			jevSession, jevFinish, jevStreaming, jevFinal, jevTTFT, jevLast)
	}

	// New insert: measured zero timings (ttft=0, last=0) must round-trip as 0, not NULL.
	zero, ten := 0, 10
	streaming, final := true, true
	if err := sd.InsertLLMUsage(&LLMUsage{
		TaskID: "new-task", ExplorationID: 42, Worker: "worker", Model: "new-model", ProfileName: "new-profile",
		LatencyMs: 250, InputTokens: 7, OutputTokens: 11, Status: "ok",
		SessionID: "exp42-worker-i1", FinishKind: FinishKindOK,
		Streaming: &streaming, UsageFinal: &final, TTFTMs: &zero, LastOutputMs: &ten,
	}); err != nil {
		t.Fatalf("new-shape insert: %v", err)
	}
	var newSession, newFinish, newTask string
	var newStreaming, newFinal bool
	var newTTFT, newLast *int
	if err := raw.QueryRow(`SELECT session_id, finish_kind, streaming, usage_final, ttft_ms, last_output_ms, task_id
		FROM llm_usage WHERE model='new-model'`).Scan(&newSession, &newFinish, &newStreaming, &newFinal, &newTTFT, &newLast, &newTask); err != nil {
		t.Fatal(err)
	}
	if newTask != "new-task" || newSession != "exp42-worker-i1" || newFinish != FinishKindOK || !newStreaming || !newFinal {
		t.Errorf("new row fields: task=%q session=%q finish=%q streaming=%v final=%v", newTask, newSession, newFinish, newStreaming, newFinal)
	}
	if newTTFT == nil || *newTTFT != 0 || newLast == nil || *newLast != 10 {
		t.Errorf("measured zero ttft must persist as 0, got ttft=%v last=%v", newTTFT, newLast)
	}

	// Re-running Ensure again after rows exist remains a no-op (3 rows preserved).
	if err := sd.EnsureLLMUsageTable(); err != nil {
		t.Fatalf("EnsureLLMUsageTable after inserts: %v", err)
	}
	var count int
	if err := raw.QueryRow(`SELECT count(*) FROM llm_usage`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 3 {
		t.Errorf("row count after third Ensure=%d, want 3", count)
	}
}

// TestLLMUsageMigrationFailureReturnsErrorPG proves EnsureLLMUsageTable does not
// swallow a failed migration: with a view occupying the llm_usage name, ALTER
// TABLE cannot add the measurement columns and the error is returned to callers
// (NewManager propagates it to a failed startup; see server tests).
func TestLLMUsageMigrationFailureReturnsErrorPG(t *testing.T) {
	dsn := testDSN(t)
	schema, _ := createUsageTestSchema(t, dsn, "tps_usage_broken")
	sd, raw := openUsageSchemaDB(t, dsn, schema)
	defer raw.Close()

	if _, err := raw.Exec(`CREATE VIEW llm_usage AS SELECT 1::bigint AS id`); err != nil {
		t.Fatalf("create conflicting view: %v", err)
	}
	err := sd.EnsureLLMUsageTable()
	if err == nil {
		t.Fatal("EnsureLLMUsageTable returned nil with a non-table llm_usage; migration failure was swallowed")
	}
	t.Logf("migration error propagated: %v", err)

	// Nothing should have been half-committed: the view is still a view and no
	// measurement columns were added.
	var kind string
	if err := raw.QueryRow(`SELECT table_type FROM information_schema.tables WHERE table_schema=$1 AND table_name='llm_usage'`, schema).Scan(&kind); err != nil {
		t.Fatal(err)
	}
	if kind != "VIEW" {
		t.Fatalf("table_type=%q, want VIEW (failed migration must roll back)", kind)
	}
}

// TestApplyLLMUsageSchemaPropagatesExecErrors is the no-database unit test for
// the migration fail-fast helper: any failure in create or migrate is returned
// (wrapped) and later statements are not attempted.
func TestApplyLLMUsageSchemaPropagatesExecErrors(t *testing.T) {
	t.Run("create fails", func(t *testing.T) {
		calls := 0
		createErr := errors.New("permission denied")
		err := applyLLMUsageSchema(func(string, ...any) error {
			calls++
			return createErr
		})
		if !errors.Is(err, createErr) || !strings.Contains(err.Error(), "create llm_usage schema") {
			t.Fatalf("err=%v, want wrapped create error", err)
		}
		if calls != 1 {
			t.Fatalf("calls=%d, want 1 (must stop after create failure)", calls)
		}
	})
	t.Run("migrate fails", func(t *testing.T) {
		calls := 0
		migrateErr := errors.New("cannot add column to view")
		err := applyLLMUsageSchema(func(string, ...any) error {
			calls++
			if calls == 2 {
				return migrateErr
			}
			return nil
		})
		if !errors.Is(err, migrateErr) || !strings.Contains(err.Error(), "migrate llm_usage") {
			t.Fatalf("err=%v, want wrapped migration error", err)
		}
		if calls != 2 {
			t.Fatalf("calls=%d, want 2", calls)
		}
	})
	t.Run("ok", func(t *testing.T) {
		calls := 0
		if err := applyLLMUsageSchema(func(string, ...any) error { calls++; return nil }); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if calls != 2 {
			t.Fatalf("calls=%d, want 2", calls)
		}
	})
}
