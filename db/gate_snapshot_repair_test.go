package db

import (
	"encoding/json"
	"testing"
	"time"
)

// 审核 P1-1：旧启动顺序下，规则在快照之前就被禁用，快照里要么缺这一行、要么记着
// enabled=false。修复必须按"是不是发布那一刻被关的"来判定，而不是一律按 id 猜。
func TestRepairTaintedGateSnapshot(t *testing.T) {
	d, _ := openSurfaceTestDB(t)
	ts := time.Now().UTC().Truncate(time.Second)

	// 1) 发布时刻被关掉的行（应被修成 enabled=true）
	var byRelease int64
	if err := d.QueryRow(`INSERT INTO asset_intercept_rules(enabled, kind, pattern, note, builtin, updated_at)
VALUES(true,'fuzzy_domain','.gov','[test] 发布时被关',true,$1) RETURNING id`, ts).Scan(&byRelease); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE asset_intercept_rules SET enabled=false, updated_at=$2 WHERE id=$1`, byRelease, ts); err != nil {
		t.Fatal(err)
	}
	// 2) 操作员更早自己关掉的行（不该被改）
	var byOperator int64
	if err := d.QueryRow(`INSERT INTO asset_intercept_rules(enabled, kind, pattern, note, builtin, updated_at)
VALUES(false,'fuzzy_domain','.edu','[test] 用户早先关闭',true,$1) RETURNING id`, ts.Add(-48*time.Hour)).Scan(&byOperator); err != nil {
		t.Fatal(err)
	}

	// 3) 写一份"被污染"的快照：两条都是 enabled=false（旧顺序的产物）
	snap := gateSnapshot{
		TS:        ts.Format(time.RFC3339),
		Settings:  map[string]*string{},
		AssetRule: []ruleState{{ID: byRelease, Enabled: false}, {ID: byOperator, Enabled: false}},
	}
	raw, _ := json.Marshal(snap)
	if err := d.SetSetting(SettingGateReleaseBackup, string(raw)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM settings WHERE key IN ($1,$2)`, SettingGateReleaseBackup, repairSnapshotFlag)
		_, _ = d.Exec(`DELETE FROM asset_intercept_rules WHERE id IN ($1,$2)`, byRelease, byOperator)
	})
	_, _ = d.Exec(`DELETE FROM settings WHERE key=$1`, repairSnapshotFlag)

	if err := d.RepairTaintedGateSnapshot(); err != nil {
		t.Fatal(err)
	}

	stored, _, _ := d.GetSetting(SettingGateReleaseBackup)
	var fixed gateSnapshot
	if err := json.Unmarshal([]byte(stored), &fixed); err != nil {
		t.Fatal(err)
	}
	state := map[int64]bool{}
	for _, r := range fixed.AssetRule {
		state[r.ID] = r.Enabled
	}
	if !state[byRelease] {
		t.Fatal("发布时刻被关掉的规则应修成 enabled=true")
	}
	if state[byOperator] {
		t.Fatal("操作员早先关闭的规则不应被改动")
	}
}
