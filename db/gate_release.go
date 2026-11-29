package db

import (
	"encoding/json"
	"errors"
	"sort"
	"time"
)

// ErrNoGateSnapshot means ApplyGateRollback ran without a release snapshot — there
// is nothing to restore.
var ErrNoGateSnapshot = errors.New("gate release snapshot not found")

// Settings keys written by the gate release and guard its one-shot behaviour.
const (
	SettingGateReleaseApplied  = "gate_release_applied_v1"
	SettingGateReleaseBackup   = "gate_release_backup_v1"
	SettingGateReleaseOptedOut = "gate_release_opted_out_v1"
)

// gateFreeSettings is the target settings state (design §8.2). Constraints are
// still injected — only operator-written origins are, via constraints_inject_origins.
var gateFreeSettings = map[string]string{
	"constraints_inject_planner":       "true",
	"constraints_inject_worker":        "true",
	"constraints_inject_origins":       `["human"]`,
	"opsec_enabled":                    "false",
	"intercept_enabled_tools":          "[]",
	"llm_judge_enabled":                "false",
	"llm_judge_policy":                 "offensive",
	"task_gate_strict":                 "false",
	"gate_material_intent_filter":      "true",
	"gate_no_progress_trip":            "3",
	"mcp_tool_require_approval":        "false",
	"goals_prompt_constraint_step_v2":  "done",
	SettingGateReleaseApplied:          "done",
}

// constraintAuthPattern matches system-derived constraints that only restate the
// authorization gate. They are suppressed (not deleted) so history survives.
const constraintAuthPattern = `(授权|范围|签署|材料|合法|核验)`

// blockedGateIntentPattern matches blocked intents whose reason is the gate.
const blockedGateIntentPattern = `(授权材料|签署|材料门|范围确认|缺授权|范围不明|材料核验)`

type ruleState struct {
	ID      int64 `json:"id"`
	Enabled bool  `json:"enabled"`
}

type constraintState struct {
	ID         int64 `json:"id"`
	Suppressed bool  `json:"suppressed"`
}

type intentState struct {
	ID     int64  `json:"id"`
	State  string `json:"state"`
	Reason string `json:"blocked_reason,omitempty"`
}

type gateSnapshot struct {
	TS       string             `json:"ts"`
	Settings map[string]*string `json:"settings"`
	// CaptureOrder marks snapshots taken BEFORE the rule disable (the only correct
	// order). Snapshots without this marker were captured by the old startup order
	// and need RepairTaintedGateSnapshot; a marked one must never be "repaired", or a
	// second restart would flip legitimately-disabled rules back to enabled.
	CaptureOrder string            `json:"capture_order,omitempty"`
	AssetRule    []ruleState       `json:"asset_rules"`
	Rules        []ruleState       `json:"intercept_rules"`
	Constrain    []constraintState `json:"constraints"`
	Intents      []intentState     `json:"blocked_intents"`
}

// captureOrderPreDisable is the trustworthy snapshot marker.
const captureOrderPreDisable = "pre_disable"

// ApplyGateRelease performs the one-shot gate removal as a single transaction with
// a pre-migration snapshot (design §8.3). Every destructive-looking change is a
// flag flip: no row is deleted, so ApplyGateRollback can restore the exact state.
func (d *DB) ApplyGateRelease() error {
	if v, ok, _ := d.GetSetting(SettingGateReleaseOptedOut); ok && v != "" && v != "false" {
		return nil
	}
	if v, _, _ := d.GetSetting(SettingGateReleaseApplied); v == "done" {
		return nil
	}
	snap, err := d.captureGateState()
	if err != nil {
		return err
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		return err
	}

	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // commit makes this a no-op

	keys := make([]string, 0, len(gateFreeSettings))
	for k := range gateFreeSettings {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if _, err := tx.Exec(`INSERT INTO settings(key,value) VALUES($1,$2)
ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=now()`, k, gateFreeSettings[k]); err != nil {
			return err
		}
	}
	// 1) built-in asset blocklist: disable, keep rows. `AND enabled` matters: an
	// unconditional UPDATE also fires the updated_at trigger on rows the operator had
	// already disabled, which would make RepairTaintedGateSnapshot mistake them for
	// "turned off by the release" (审核 P1-1).
	if _, err := tx.Exec(`UPDATE asset_intercept_rules SET enabled=false WHERE builtin=true AND enabled`); err != nil {
		return err
	}
	// 2) intercept rules that only protected the target: disable, keep rows.
	names := append(append([]string{}, builtinOffensiveRuleNames...), builtinFalsePositiveRuleNames...)
	if _, err := tx.Exec(`UPDATE intercept_rules SET enabled=false WHERE name = ANY($1) AND enabled`, names); err != nil {
		return err
	}
	// 2b) 规则迁移标志与禁用动作同事务落库：旧库若在快照之前就禁用规则，回滚会还原
	// 成"已禁用"，等于丢掉了升级前的启用状态（审核 P1-1）。
	for _, flag := range []string{"asset_intercept_builtin_off_v1", "intercept_builtin_offensive_off_v1"} {
		if _, err := tx.Exec(`INSERT INTO settings(key,value) VALUES($1,'done')
ON CONFLICT (key) DO UPDATE SET value='done', updated_at=now()`, flag); err != nil {
			return err
		}
	}
	// 3) auto-extracted authorization constraints: suppress, keep rows.
	if _, err := tx.Exec(`UPDATE task_constraints SET suppressed=true, updated_at=now()
WHERE suppressed=false AND COALESCE(origin,'') <> 'human' AND text ~ $1`, constraintAuthPattern); err != nil {
		return err
	}
	// 4) intents blocked on the gate: mark exhausted (not re-queued — re-running them
	//    would replay the same wait).
	if _, err := tx.Exec(`UPDATE exploration_nodes SET state='exhausted', blocked_reason=NULL
WHERE kind='intent' AND state='blocked' AND payload::text ~ $1`, blockedGateIntentPattern); err != nil {
		return err
	}
	// 5) snapshot + applied flag inside the same transaction: all-or-nothing.
	if _, err := tx.Exec(`INSERT INTO settings(key,value) VALUES($1,$2)
ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=now()`, SettingGateReleaseBackup, string(raw)); err != nil {
		return err
	}
	return tx.Commit()
}

// EnsureGateFree runs the release unless an operator explicitly rolled it back.
// Safe to call on every startup.
func (d *DB) EnsureGateFree() error {
	if v, _, _ := d.GetSetting(SettingGateReleaseOptedOut); v != "" && v != "false" {
		return nil
	}
	if err := d.RepairTaintedGateSnapshot(); err != nil {
		return err
	}
	return d.ApplyGateRelease()
}

// repairSnapshotFlag guards the one-shot snapshot repair.
const repairSnapshotFlag = "gate_release_backup_repaired_v1"

// RepairTaintedGateSnapshot fixes a snapshot captured by the old startup order,
// where rules were disabled before the snapshot was taken (审核 P1-1): those rows are
// absent from the snapshot (the rules query only captures enabled=true), so a
// rollback would leave them disabled forever.
//
// Discriminator: the release is the only writer that disables these rows, and it
// stamps updated_at at that moment. So a disabled row whose updated_at is within
// two minutes of the snapshot timestamp was turned off by the release and must be
// recorded as enabled=true; a row disabled earlier belongs to the operator and is
// left alone.
func (d *DB) RepairTaintedGateSnapshot() error {
	if v, _, _ := d.GetSetting(repairSnapshotFlag); v == "done" {
		return nil
	}
	raw, ok, err := d.GetSetting(SettingGateReleaseBackup)
	if err != nil || !ok || raw == "" {
		return err // nothing applied yet → nothing to repair
	}
	var snap gateSnapshot
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		return err
	}
	if snap.CaptureOrder == captureOrderPreDisable {
		// 快照是在禁用之前拍的，本身可信：修它只会把"发布关掉的"和"操作员关掉的"
		// 混为一谈（审核 P1-1）。
		return d.SetSetting(repairSnapshotFlag, "done")
	}
	ts, err := time.Parse(time.RFC3339, snap.TS)
	if err != nil {
		return nil // 无法判定窗口就不动快照
	}

	names := append(append([]string{}, builtinOffensiveRuleNames...), builtinFalsePositiveRuleNames...)
	assetIDs, err := d.disabledByRelease(`SELECT id FROM asset_intercept_rules
WHERE builtin AND NOT enabled AND abs(extract(epoch FROM (updated_at - $1))) < 120`, ts)
	if err != nil {
		return err
	}
	ruleIDs, err := d.disabledByRelease(`SELECT id FROM intercept_rules
WHERE NOT enabled AND name = ANY($2) AND abs(extract(epoch FROM (updated_at - $1))) < 120`, ts, names)
	if err != nil {
		return err
	}

	snap.AssetRule = forceEnabled(snap.AssetRule, assetIDs)
	snap.Rules = forceEnabled(snap.Rules, ruleIDs)
	// 修好之后打上可信标记：这份快照已经反映发布前的状态，后续启动不再重复"修复"
	// （重复修复会被触发刷新后的 updated_at 再次误导，审核 P1-1）。
	snap.CaptureOrder = captureOrderPreDisable

	out, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	if _, err := d.Exec(`INSERT INTO settings(key,value) VALUES($1,$2)
ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=now()`, SettingGateReleaseBackup, string(out)); err != nil {
		return err
	}
	return d.SetSetting(repairSnapshotFlag, "done")
}

// forceEnabled ensures every id in ids is recorded as enabled=true in the snapshot,
// merging with existing entries instead of duplicating them.
func forceEnabled(list []ruleState, ids []int64) []ruleState {
	if len(ids) == 0 {
		return list
	}
	index := map[int64]int{}
	for i, r := range list {
		index[r.ID] = i
	}
	for _, id := range ids {
		if i, ok := index[id]; ok {
			list[i].Enabled = true
			continue
		}
		index[id] = len(list)
		list = append(list, ruleState{ID: id, Enabled: true})
	}
	return list
}

// disabledByRelease returns rule ids disabled at (approximately) the release moment.
func (d *DB) disabledByRelease(q string, ts time.Time, args ...any) ([]int64, error) {
	params := append([]any{ts}, args...)
	rows, err := d.Query(q, params...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// captureGateState snapshots every row the release touches.
func (d *DB) captureGateState() (*gateSnapshot, error) {
	snap := &gateSnapshot{TS: time.Now().Format(time.RFC3339), Settings: map[string]*string{}, CaptureOrder: captureOrderPreDisable}
	for k := range gateFreeSettings {
		v, ok, err := d.GetSetting(k)
		if err != nil {
			return nil, err
		}
		if !ok {
			snap.Settings[k] = nil
			continue
		}
		val := v
		snap.Settings[k] = &val
	}
	var err error
	if snap.AssetRule, err = d.ruleStates(`SELECT id, enabled FROM asset_intercept_rules WHERE builtin=true ORDER BY id`); err != nil {
		return nil, err
	}
	if snap.Rules, err = d.ruleStates(`SELECT id, enabled FROM intercept_rules WHERE enabled=true ORDER BY id`); err != nil {
		return nil, err
	}
	if snap.Constrain, err = d.constraintStates(); err != nil {
		return nil, err
	}
	if snap.Intents, err = d.intentStates(); err != nil {
		return nil, err
	}
	return snap, nil
}

func (d *DB) ruleStates(q string) ([]ruleState, error) {
	rows, err := d.Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ruleState
	for rows.Next() {
		var s ruleState
		if err := rows.Scan(&s.ID, &s.Enabled); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (d *DB) constraintStates() ([]constraintState, error) {
	rows, err := d.Query(`SELECT id, suppressed FROM task_constraints
WHERE suppressed=false AND COALESCE(origin,'') <> 'human' AND text ~ $1 ORDER BY id`, constraintAuthPattern)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []constraintState
	for rows.Next() {
		var s constraintState
		if err := rows.Scan(&s.ID, &s.Suppressed); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (d *DB) intentStates() ([]intentState, error) {
	rows, err := d.Query(`SELECT id, state, COALESCE(blocked_reason,'') FROM exploration_nodes
WHERE kind='intent' AND state='blocked' AND payload::text ~ $1 ORDER BY id`, blockedGateIntentPattern)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []intentState
	for rows.Next() {
		var s intentState
		if err := rows.Scan(&s.ID, &s.State, &s.Reason); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ApplyGateRollback restores the pre-release snapshot row by row (by id, never by
// name) and sets gate_release_opted_out_v1 so a later startup cannot re-apply it.
func (d *DB) ApplyGateRollback() error {
	v, ok, err := d.GetSetting(SettingGateReleaseBackup)
	if err != nil {
		return err
	}
	if !ok || v == "" {
		return ErrNoGateSnapshot
	}
	var snap gateSnapshot
	if err := json.Unmarshal([]byte(v), &snap); err != nil {
		return err
	}
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	for k, val := range snap.Settings {
		if k == SettingGateReleaseApplied || k == SettingGateReleaseBackup {
			continue
		}
		if val == nil {
			if _, err := tx.Exec(`DELETE FROM settings WHERE key=$1`, k); err != nil {
				return err
			}
			continue
		}
		if _, err := tx.Exec(`INSERT INTO settings(key,value) VALUES($1,$2)
ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=now()`, k, *val); err != nil {
			return err
		}
	}
	for _, r := range snap.AssetRule {
		if _, err := tx.Exec(`UPDATE asset_intercept_rules SET enabled=$2 WHERE id=$1`, r.ID, r.Enabled); err != nil {
			return err
		}
	}
	for _, r := range snap.Rules {
		if _, err := tx.Exec(`UPDATE intercept_rules SET enabled=$2 WHERE id=$1`, r.ID, r.Enabled); err != nil {
			return err
		}
	}
	for _, c := range snap.Constrain {
		if _, err := tx.Exec(`UPDATE task_constraints SET suppressed=$2, updated_at=now() WHERE id=$1`, c.ID, c.Suppressed); err != nil {
			return err
		}
	}
	for _, i := range snap.Intents {
		if _, err := tx.Exec(`UPDATE exploration_nodes SET state=$2, blocked_reason=NULLIF($3,'') WHERE id=$1`, i.ID, i.State, i.Reason); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT INTO settings(key,value) VALUES($1,'1')
ON CONFLICT (key) DO UPDATE SET value='1', updated_at=now()`, SettingGateReleaseOptedOut); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM settings WHERE key=$1`, SettingGateReleaseApplied); err != nil {
		return err
	}
	return tx.Commit()
}
