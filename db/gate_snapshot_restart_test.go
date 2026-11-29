package db

import (
	"encoding/json"
	"testing"
	"time"
)

// 审核 P1-1（回归）：正确顺序拍下的快照（capture_order=pre_disable）在**第二次启动**
// 时不能被"修复"逻辑改写。旧实现在第一次发布后，触发器把被禁用行的 updated_at 刷成
// 发布时间，第二次启动正好落进 ±120s 窗口，于是把操作员早先关闭的规则写成 enabled=true，
// 回滚时错误启用。
func TestSecondStartupDoesNotCorruptSnapshot(t *testing.T) {
	d, _ := openSurfaceTestDB(t)

	// 发布时仍启用的内置规则（发布后会被关掉，快照应记 true）
	var byRelease int64
	if err := d.QueryRow(`INSERT INTO asset_intercept_rules(enabled, kind, pattern, note, builtin)
VALUES(true,'fuzzy_domain','.gov','[test] 发布时启用',true) RETURNING id`).Scan(&byRelease); err != nil {
		t.Fatal(err)
	}
	// 操作员早先自己关掉的规则（快照应记 false，且回滚后仍为 false）
	var byOperator int64
	if err := d.QueryRow(`INSERT INTO asset_intercept_rules(enabled, kind, pattern, note, builtin, updated_at)
VALUES(false,'fuzzy_domain','.edu','[test] 操作员早先关闭',true,$1) RETURNING id`, time.Now().Add(-48*time.Hour)).Scan(&byOperator); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM asset_intercept_rules WHERE id IN ($1,$2)`, byRelease, byOperator)
		_, _ = d.Exec(`DELETE FROM settings WHERE key IN ($1,$2,$3,$4)`,
			SettingGateReleaseApplied, SettingGateReleaseBackup, SettingGateReleaseOptedOut, repairSnapshotFlag)
	})

	// 第一次启动：清标志 → 快照（禁用之前）→ 事务内禁用
	_, _ = d.Exec(`DELETE FROM settings WHERE key IN ($1,$2,$3,$4)`,
		SettingGateReleaseApplied, SettingGateReleaseBackup, SettingGateReleaseOptedOut, repairSnapshotFlag)
	if err := d.EnsureGateFree(); err != nil {
		t.Fatal(err)
	}
	first := readSnapshot(t, d)
	if got := snapshotEnabled(first.AssetRule, byRelease); got == nil || !*got {
		t.Fatal("第一次启动后快照应把发布时间点启用的规则记成 enabled=true")
	}
	if got := snapshotEnabled(first.AssetRule, byOperator); got == nil || *got {
		t.Fatal("第一次启动后快照应把操作员早先关闭的规则记成 enabled=false")
	}

	// 第二次启动：模拟"重启时再跑一次修复"（清掉 repaired 标志，强制它重新评估）
	_, _ = d.Exec(`DELETE FROM settings WHERE key=$1`, repairSnapshotFlag)
	if err := d.RepairTaintedGateSnapshot(); err != nil {
		t.Fatal(err)
	}
	second := readSnapshot(t, d)
	if got := snapshotEnabled(second.AssetRule, byRelease); got == nil || !*got {
		t.Fatal("第二次启动把正确快照改坏了：发布前启用的规则被写成 disabled")
	}
	if got := snapshotEnabled(second.AssetRule, byOperator); got == nil || *got {
		t.Fatal("第二次启动把操作员早先关闭的规则改成了 enabled=true（回滚会错误启用）")
	}
}

func readSnapshot(t *testing.T, d *DB) gateSnapshot {
	t.Helper()
	raw, ok, err := d.GetSetting(SettingGateReleaseBackup)
	if err != nil || !ok {
		t.Fatalf("snapshot missing: ok=%v err=%v", ok, err)
	}
	var snap gateSnapshot
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		t.Fatal(err)
	}
	return snap
}

func snapshotEnabled(list []ruleState, id int64) *bool {
	for _, r := range list {
		if r.ID == id {
			v := r.Enabled
			return &v
		}
	}
	return nil
}
