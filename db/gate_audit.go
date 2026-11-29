package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// GateAudit is one append-only decision record emitted by gate-aware code.
type GateAudit struct {
	ID       int64
	TS       time.Time
	TaskID   *int64
	Actor    string
	Kind     string
	Subject  string
	Detail   map[string]any
	Decision string
	Reason   string
}

// RecordGateAudit appends a decision record. A zero taskID is stored as NULL so
// process-wide migrations remain distinguishable from task decisions.
func (d *DB) RecordGateAudit(taskID int64, actor, kind, subject string, detail map[string]any, decision, reason string) (int64, error) {
	return d.RecordGateAuditContext(context.Background(), taskID, actor, kind, subject, detail, decision, reason)
}

// RecordGateAuditContext permits callers to bound audit persistence latency.
// A failure to write audit metadata must never change the execution decision.
func (d *DB) RecordGateAuditContext(ctx context.Context, taskID int64, actor, kind, subject string, detail map[string]any, decision, reason string) (int64, error) {
	if detail == nil {
		detail = map[string]any{}
	}
	raw, err := json.Marshal(detail)
	if err != nil {
		return 0, err
	}
	var task any
	if taskID != 0 {
		task = taskID
	}
	var id int64
	err = d.QueryRowContext(ctx, `
		INSERT INTO gate_audit(task_id, actor, kind, subject, detail, decision, reason)
		VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`,
		task, actor, kind, subject, raw, decision, reason).Scan(&id)
	return id, err
}

// ListGateAudits returns the newest audit records for a task. A zero taskID
// selects process-wide records with a NULL task_id.
func (d *DB) ListGateAudits(taskID int64, limit int) ([]GateAudit, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	var rows *sql.Rows
	var err error
	if taskID == 0 {
		rows, err = d.Query(`SELECT id,ts,task_id,COALESCE(actor,''),kind,COALESCE(subject,''),detail,COALESCE(decision,''),COALESCE(reason,'')
			FROM gate_audit WHERE task_id IS NULL ORDER BY ts DESC,id DESC LIMIT $1`, limit)
	} else {
		rows, err = d.Query(`SELECT id,ts,task_id,COALESCE(actor,''),kind,COALESCE(subject,''),detail,COALESCE(decision,''),COALESCE(reason,'')
			FROM gate_audit WHERE task_id=$1 ORDER BY ts DESC,id DESC LIMIT $2`, taskID, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GateAudit
	for rows.Next() {
		var a GateAudit
		var raw []byte
		if err := rows.Scan(&a.ID, &a.TS, &a.TaskID, &a.Actor, &a.Kind, &a.Subject, &raw, &a.Decision, &a.Reason); err != nil {
			return nil, err
		}
		if len(raw) != 0 {
			if err := json.Unmarshal(raw, &a.Detail); err != nil {
				return nil, err
			}
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ProgressUpdate is the result of atomically updating a structural progress key.
type ProgressUpdate struct {
	Streak int
	Trip   bool
}

// UpdateExplorationProgress advances the no-progress streak for a structural key.
//
// The streak is the number of DISTINCT intents that came back empty on the same
// surface, tracked in exploration_progress_intent. Counting a set (not "the last
// intent differs") matters: with intents A → B → A the previous implementation
// counted three no-progress reports from two intents and tripped the breaker early
// (审核 P2-5). Repeated reports from the same intent never advance it.
func (d *DB) UpdateExplorationProgress(taskID int64, key, detailSig string, intentID int64, tripAt int) (ProgressUpdate, error) {
	if tripAt < 1 {
		tripAt = 3
	}
	tx, err := d.Begin()
	if err != nil {
		return ProgressUpdate{}, err
	}
	defer tx.Rollback() //nolint:errcheck // commit makes this a no-op

	if intentID > 0 {
		if _, err := tx.Exec(`INSERT INTO exploration_progress_intent(task_id,progress_key,intent_id)
VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, taskID, key, intentID); err != nil {
			return ProgressUpdate{}, err
		}
	}
	var streak int
	if err := tx.QueryRow(`SELECT count(*) FROM exploration_progress_intent
WHERE task_id=$1 AND progress_key=$2`, taskID, key).Scan(&streak); err != nil {
		return ProgressUpdate{}, err
	}
	if _, err := tx.Exec(`
		INSERT INTO exploration_progress(task_id,progress_key,no_progress_streak,last_intent_id,last_detail_sig)
		VALUES ($1,$2,$3,NULLIF($4,0),$5)
		ON CONFLICT (task_id,progress_key) DO UPDATE SET
		  no_progress_streak = EXCLUDED.no_progress_streak,
		  last_intent_id = COALESCE(EXCLUDED.last_intent_id, exploration_progress.last_intent_id),
		  last_detail_sig = EXCLUDED.last_detail_sig,
		  updated_at = now()`, taskID, key, streak, intentID, detailSig); err != nil {
		return ProgressUpdate{}, err
	}
	if err := tx.Commit(); err != nil {
		return ProgressUpdate{}, err
	}
	return ProgressUpdate{Streak: streak, Trip: streak >= tripAt}, nil
}

// ResetExplorationProgress clears a structural streak after real progress.
func (d *DB) ResetExplorationProgress(taskID int64, key string) error {
	if _, err := d.Exec(`DELETE FROM exploration_progress_intent WHERE task_id=$1 AND progress_key=$2`, taskID, key); err != nil {
		return err
	}
	_, err := d.Exec(`DELETE FROM exploration_progress WHERE task_id=$1 AND progress_key=$2`, taskID, key)
	return err
}
