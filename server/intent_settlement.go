package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/Autumn-27/artex/db"
)

type intentSettlement struct {
	Version       int    `json:"version"`
	TaskID        string `json:"task_id"`
	ExplorationID int64  `json:"exploration_id"`
	IntentID      int64  `json:"intent_id"`
	Generation    int64  `json:"generation"`
	State         string `json:"state"`
	BlockedReason string `json:"blocked_reason,omitempty"`
}

func settlementFilename(r intentSettlement) string {
	return strconv.FormatInt(r.IntentID, 10) + "-" + strconv.FormatInt(r.Generation, 10) + ".json"
}

func (r intentSettlement) valid(t *Task) bool {
	validState := r.State == "open" || r.State == "paused" || r.State == "done" || r.State == "blocked" || r.State == "exhausted" || r.State == "stopped"
	return r.Version == 1 && r.TaskID == t.ID && r.ExplorationID == t.ExpID && r.IntentID > 0 && r.Generation > 0 && validState && (r.BlockedReason == "" || r.State == "blocked")
}

func syncDirectory(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func writeSettlement(path string, r intentSettlement) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	// A worker may finish before its first Bash creates tasks/<id>. Persist
	// every new entry through the existing data root, not only the leaf folder.
	parent := dir
	for range 4 {
		if err := syncDirectory(parent); err != nil {
			return err
		}
		parent = filepath.Dir(parent)
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".pending-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(tmp, path); err != nil {
		return err
	}
	return syncDirectory(dir)
}

func removeSettlement(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return syncDirectory(filepath.Dir(path))
}

// The caller retains its task-operation admission until the state is committed
// or a shutdown leaves a durable receipt. Pause/kill does not cancel this ctx.
func commitSettlement(ctx context.Context, path string, r intentSettlement, apply func(context.Context, intentSettlement) error, delay time.Duration) error {
	durable := false
	for attempt := 0; ; attempt++ {
		var journalErr error
		if !durable {
			journalErr = writeSettlement(path, r)
			durable = journalErr == nil
		}
		requestCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		err := apply(requestCtx, r)
		cancel()
		if err == nil || errors.Is(err, db.ErrIntentStateConflict) {
			// Even if journaling failed (e.g. a full disk), a confirmed PG commit
			// is sufficient. A generation conflict preserves the newer control/run.
			if _, statErr := os.Stat(path); errors.Is(statErr, os.ErrNotExist) || errors.Is(statErr, syscall.ENOTDIR) {
				return err
			}
			if cleanErr := removeSettlement(path); cleanErr == nil {
				return err
			}
		}
		if attempt == 0 || attempt%6 == 0 {
			log.Printf("[settlement] task %s intent %d generation %d pending state=%s journal=%v db=%v", r.TaskID, r.IntentID, r.Generation, r.State, journalErr, err)
		}
		if ctx.Err() != nil {
			if !durable {
				return fmt.Errorf("settlement not durable: %w (journal: %v)", ctx.Err(), journalErr)
			}
			return ctx.Err()
		}
		if sleepCtx(ctx, delay) && durable {
			return ctx.Err()
		}
	}
}

func (e *Engine) settlementDir(t *Task) string {
	return filepath.Join(e.m.dir, "tasks", t.ID, ".intent-settlements")
}

func (e *Engine) hasIntentSettlements(t *Task) bool {
	entries, err := os.ReadDir(e.settlementDir(t))
	return len(entries) > 0 || (err != nil && !errors.Is(err, os.ErrNotExist))
}

func (e *Engine) settleIntent(ctx context.Context, t *Task, intent *db.Node, state, reason string) error {
	r := intentSettlement{1, t.ID, t.ExpID, intent.ID, intent.RunGeneration, state, reason}
	if !r.valid(t) {
		return fmt.Errorf("invalid intent settlement identity")
	}
	path := filepath.Join(e.settlementDir(t), settlementFilename(r))
	return commitSettlement(ctx, path, r, func(c context.Context, r intentSettlement) error {
		return t.Store.SettleIntent(c, r.IntentID, r.Generation, "running", r.State, r.BlockedReason)
	}, time.Second)
}

func (e *Engine) replayIntentSettlements(ctx context.Context, t *Task) error {
	dir := e.settlementDir(t)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("invalid settlement file: %s", entry.Name())
		}
		path := filepath.Join(dir, entry.Name())
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Size() > 4096 {
			return fmt.Errorf("oversized settlement file")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var r intentSettlement
		if err := json.Unmarshal(data, &r); err != nil {
			return err
		}
		if !r.valid(t) || entry.Name() != fmt.Sprintf("%d-%d.json", r.IntentID, r.Generation) {
			return fmt.Errorf("settlement identity mismatch")
		}
		requestCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err = t.Store.SettleIntent(requestCtx, r.IntentID, r.Generation, "running", r.State, r.BlockedReason)
		cancel()
		if err != nil && !errors.Is(err, db.ErrIntentStateConflict) {
			return err
		}
		if err := removeSettlement(path); err != nil {
			return err
		}
	}
	return nil
}
