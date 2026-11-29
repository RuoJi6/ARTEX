package db

import (
	"database/sql"
	"encoding/json"
	"strings"
)

// progressContext is the structural identity a fact belongs to: the intent's
// primary asset, normalized entry point and vulnerability class. It is derived from
// the intent payload so wording changes never create a new streak.
type progressContext struct {
	origin     string
	assetID    int64
	entryPoint string
	vulnClass  string
}

// intentProgressContext loads the intent's origin and hypothesis card. A missing
// intent yields an empty context (and no tracking).
func (s *ExplorationStore) intentProgressContext(intentID int64) progressContext {
	var ctx progressContext
	if intentID <= 0 {
		return ctx
	}
	var origin string
	var raw []byte
	if err := s.db.QueryRow(`SELECT COALESCE(origin,''), payload FROM exploration_nodes
WHERE id=$1 AND exploration_id=$2 AND kind='intent'`, intentID, s.expID).Scan(&origin, &raw); err != nil {
		return progressContext{}
	}
	ctx.origin = origin
	var payload map[string]any
	_ = json.Unmarshal(raw, &payload)
	ctx.entryPoint, _ = payload["entry_point"].(string)
	ctx.vulnClass, _ = payload["vuln_class"].(string)
	ctx.assetID = firstAssetID(payload, raw)
	return ctx
}

// firstAssetID reads the intent's first anchor id from payload asset_ids.
func firstAssetID(payload map[string]any, raw []byte) int64 {
	for _, key := range []string{"asset_ids", "target_ids"} {
		switch v := payload[key].(type) {
		case []any:
			for _, item := range v {
				switch n := item.(type) {
				case float64:
					return int64(n)
				case json.Number:
					if id, err := n.Int64(); err == nil {
						return id
					}
				case int64:
					return n
				case int:
					return int64(n)
				}
			}
		}
	}
	return 0
}

// TrackFactProgress updates the structural no-progress streak for the direction a
// fact belongs to and reports whether it just tripped the breaker.
//
// Rules (design §6.3):
//   - operator-authored intents and inconclusive verdicts never count;
//   - a fact that reports real content resets the streak;
//   - a fact reporting "empty / unchanged" increments it atomically;
//   - tripping marks the intent payload with no_progress=true (still not a state
//     change — a running worker is never killed) and writes gate_audit.
func (s *ExplorationStore) TrackFactProgress(taskID, intentID, factID int64, payload map[string]any, tripAt int) bool {
	if taskID <= 0 || intentID <= 0 || s == nil {
		return false
	}
	ctx := s.intentProgressContext(intentID)
	if ctx.origin == "" {
		return false
	}
	// 没有可识别的攻击面身份（老意图缺 asset/entry/vuln_class）时无法归键：所有这类
	// 意图都会塌缩到同一个空键上，计数毫无意义，直接不参与熔断（审核 P2-5）。
	if ctx.assetID == 0 && strings.TrimSpace(ctx.entryPoint) == "" && strings.TrimSpace(ctx.vulnClass) == "" {
		return false
	}
	detail := factText(payload)
	verdict, _ := payload["verdict"].(string)
	key := ProgressKey(ctx.assetID, ctx.entryPoint, ctx.vulnClass)
	// 设计 §6.3 的"该轮没有新资产/锚点/finding"：只要这条 key 上次计数之后，本探索
	// 出过新 finding 或本任务新挂了资产，就说明方向仍有进展，不能计入空转（审核 P2-5）。
	if s.progressSinceLastCount(taskID, key) {
		_ = s.db.ResetExplorationProgress(taskID, key)
		s.clearNoProgress(key)
		return false
	}
	if !NoProgressCounts(ctx.origin, verdict, detail) {
		// Real progress (or an operator step / inconclusive verdict): clear the streak
		// AND the marker already written onto intents, so the planner stops seeing
		// "no_progress" on a direction that has since produced something.
		_ = s.db.ResetExplorationProgress(taskID, key)
		s.clearNoProgress(key)
		return false
	}
	update, err := s.db.UpdateExplorationProgress(taskID, key, DetailSignature(detail), intentID, tripAt)
	if err != nil || !update.Trip {
		return false
	}
	s.markNoProgress(intentID)
	_, _ = s.db.RecordGateAudit(taskID, "system", "progress_trip", key, map[string]any{
		"intent_id":   intentID,
		"fact_id":     factID,
		"asset_id":    ctx.assetID,
		"entry_point": ctx.entryPoint,
		"vuln_class":  ctx.vulnClass,
		"streak":      update.Streak,
	}, "suppress", "no new asset, anchor or finding on this surface")
	return true
}

// markNoProgress flags the intent payload so the planner's overview can render the
// marker without recomputing streaks per intent.
func (s *ExplorationStore) markNoProgress(intentID int64) {
	_, _ = s.db.Exec(`UPDATE exploration_nodes
SET payload = jsonb_set(payload, '{no_progress}', 'true'::jsonb, true)
WHERE id=$1 AND exploration_id=$2 AND kind='intent'`, intentID, s.expID)
}

// clearNoProgress removes the marker from every intent of this exploration whose
// structural key just produced real progress. Keys are derived from
// (asset_ids[0], entry_point, vuln_class), so the match has to be done in Go.
func (s *ExplorationStore) clearNoProgress(key string) {
	rows, err := s.db.Query(`SELECT id, payload FROM exploration_nodes
WHERE exploration_id=$1 AND kind='intent' AND payload->>'no_progress'='true'`, s.expID)
	if err != nil {
		return
	}
	type hit struct {
		id      int64
		payload map[string]any
	}
	var pending []hit
	for rows.Next() {
		var id int64
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			rows.Close()
			return
		}
		var payload map[string]any
		_ = json.Unmarshal(raw, &payload)
		pending = append(pending, hit{id: id, payload: payload})
	}
	rows.Close()
	for _, h := range pending {
		entry, _ := h.payload["entry_point"].(string)
		class, _ := h.payload["vuln_class"].(string)
		if ProgressKey(firstAssetID(h.payload, nil), entry, class) != key {
			continue
		}
		_, _ = s.db.Exec(`UPDATE exploration_nodes
SET payload = jsonb_set(payload, '{no_progress}', 'false'::jsonb, true)
WHERE id=$1`, h.id)
	}
}

// progressSinceLastCount reports whether this exploration produced a new finding or
// the task gained a new asset after the last no-progress count for this key. Those
// are the "real output" signals from design §6.3; their presence means the direction
// advanced even if the fact text says "still empty".
func (s *ExplorationStore) progressSinceLastCount(taskID int64, key string) bool {
	var watermark sql.NullTime
	if err := s.db.QueryRow(`SELECT updated_at FROM exploration_progress
WHERE task_id=$1 AND progress_key=$2`, taskID, key).Scan(&watermark); err != nil || !watermark.Valid {
		return false
	}
	var found bool
	_ = s.db.QueryRow(`SELECT EXISTS(
        SELECT 1 FROM exploration_nodes n
         WHERE n.exploration_id=$1 AND n.kind='finding' AND n.created_at > $2
        UNION ALL
        SELECT 1 FROM task_asset_links l
         WHERE l.task_id=$3 AND l.created_at > $2
    )`, s.expID, watermark.Time, taskID).Scan(&found)
	return found
}

// factText is the semantic content of a fact used for no-progress detection.
func factText(payload map[string]any) string {
	var b strings.Builder
	for _, key := range []string{"summary", "detail"} {
		if v, ok := payload[key].(string); ok && strings.TrimSpace(v) != "" {
			b.WriteString(v)
			b.WriteString("\n")
		}
	}
	return b.String()
}
