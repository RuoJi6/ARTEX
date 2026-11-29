package db

import (
	"errors"
	"testing"

	"github.com/Autumn-27/artex/internal/gate"
)

// useGatePolicy installs a policy source for the duration of one test.
func useGatePolicy(t *testing.T, values map[string]string) {
	t.Helper()
	gate.SetStore(gateSettings(values))
	t.Cleanup(func() {
		gate.SetStore(nil)
		gate.Invalidate()
	})
}

type gateSettings map[string]string

func (m gateSettings) GetSetting(key string) (string, bool, error) {
	v, ok := m[key]
	return v, ok, nil
}

// A7（设计 §4 验收）——材料型意图按 origin 分流：planner 派单被丢弃并留审计，
// 人工/seed 意图保留（同时留审计）。
func TestA7MaterialIntentDropByOrigin(t *testing.T) {
	d, expID := openSurfaceTestDB(t)
	useGatePolicy(t, map[string]string{gate.SettingMaterialIntentFilter: "true"})
	ts := d.Exploration(expID)

	material := map[string]any{"summary": "等待 owner 授权材料，离线核验目录是否就绪"}

	// planner 派单 → 丢弃
	if _, err := ts.AddIntent(material, 5, nil, "planner"); !errors.Is(err, ErrMaterialIntentDropped) {
		t.Fatalf("A7: planner 材料型意图应被丢弃，err=%v", err)
	}
	// 人工直投 → 保留
	if id, err := ts.AddIntent(material, 9, nil, "human"); err != nil || id == 0 {
		t.Fatalf("A7: human 意图不应被丢弃，id=%d err=%v", id, err)
	}
	// seed → 保留
	if id, err := ts.AddIntent(material, 8, nil, "seed"); err != nil || id == 0 {
		t.Fatalf("A7: seed 意图不应被丢弃，id=%d err=%v", id, err)
	}

	var dropped, allowed int
	if err := d.QueryRow(`SELECT
		count(*) FILTER (WHERE decision='drop'),
		count(*) FILTER (WHERE decision='allow')
		FROM gate_audit WHERE kind='material_intent_dropped' AND detail->>'origin' IN ('planner','human','seed')`).
		Scan(&dropped, &allowed); err != nil {
		t.Fatal(err)
	}
	if dropped < 1 || allowed < 2 {
		t.Fatalf("A7: 审计记录不全 drop=%d allow=%d", dropped, allowed)
	}

	// 策略关闭时 planner 意图照常创建
	gate.SetStore(gateSettings{gate.SettingMaterialIntentFilter: "false"})
	gate.Invalidate()
	if id, err := ts.AddIntent(material, 5, nil, "planner"); err != nil || id == 0 {
		t.Fatalf("A7: 过滤器关闭后 planner 意图不应被丢弃，id=%d err=%v", id, err)
	}
}

// A9/A10 辅助：拆门迁移是「一个事务 + 快照 + 可逆」，且不删除任何行。
func TestGateReleaseMigrationAndRollback(t *testing.T) {
	d, expID := openSurfaceTestDB(t)
	ts := d.Exploration(expID)

	// 造一条 system 授权类约束 + 一条 blocked 材料型意图
	cid, err := ts.AddConstraint("deny", "授权范围外不得操作", "system")
	if err != nil {
		t.Fatal(err)
	}
	// AddIntent 在默认策略下可能被丢弃 → 直接写节点模拟存量数据
	var intentID int64
	if err := d.QueryRow(`INSERT INTO exploration_nodes(exploration_id, kind, payload, priority, state, origin)
VALUES($1,'intent',$2::jsonb,3,'blocked','planner') RETURNING id`, expID,
		`{"summary":"等待签署材料核验目录","blocked":"材料门"}`).Scan(&intentID); err != nil {
		t.Fatal(err)
	}

	// 记录迁移前状态
	var beforeConstraint bool
	if err := d.QueryRow(`SELECT suppressed FROM task_constraints WHERE id=$1`, cid).Scan(&beforeConstraint); err != nil {
		t.Fatal(err)
	}
	if beforeConstraint {
		t.Fatal("前置状态应为未抑制")
	}
	var builtinRuleID int64
	// 全新库已不再 seed 内置黑名单，所以测试自己造一条 builtin=true 的存量规则
	// （模拟旧库），用来验证"只禁不删 + 按 id 回滚"。
	if err := d.QueryRow(`INSERT INTO asset_intercept_rules(enabled, kind, pattern, note, builtin)
VALUES(true,'fuzzy_domain','.gov','[test] 存量内置规则',true) RETURNING id`).Scan(&builtinRuleID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM asset_intercept_rules WHERE id=$1`, builtinRuleID) })

	// 清掉标志，让迁移在本测试里真正执行一次
	_, _ = d.Exec(`DELETE FROM settings WHERE key IN ($1,$2)`, SettingGateReleaseApplied, SettingGateReleaseBackup)
	_, _ = d.Exec(`DELETE FROM settings WHERE key=$1`, SettingGateReleaseOptedOut)
	_, _ = d.Exec(`UPDATE asset_intercept_rules SET enabled=true WHERE id=$1`, builtinRuleID)

	if err := d.ApplyGateRelease(); err != nil {
		t.Fatal(err)
	}

	// A10: system 授权类约束被抑制（数据保留）、blocked 材料型意图转 exhausted
	var suppressed bool
	if err := d.QueryRow(`SELECT suppressed FROM task_constraints WHERE id=$1`, cid).Scan(&suppressed); err != nil {
		t.Fatal(err)
	}
	if !suppressed {
		t.Fatal("A10: system 授权类约束应被 suppressed")
	}
	var state string
	if err := d.QueryRow(`SELECT state FROM exploration_nodes WHERE id=$1`, intentID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "exhausted" {
		t.Fatalf("A10: blocked 材料型意图应转 exhausted，得到 %q", state)
	}

	// 目标态 settings 已落库
	var strict, origins string
	_ = d.QueryRow(`SELECT value FROM settings WHERE key='task_gate_strict'`).Scan(&strict)
	_ = d.QueryRow(`SELECT value FROM settings WHERE key='constraints_inject_origins'`).Scan(&origins)
	if strict != "false" || origins != `["human"]` {
		t.Fatalf("settings 目标态未落库: strict=%q origins=%q", strict, origins)
	}
	// 内置规则被禁用（行仍在，可回滚）
	var enabled bool
	if err := d.QueryRow(`SELECT enabled FROM asset_intercept_rules WHERE id=$1`, builtinRuleID).Scan(&enabled); err != nil {
		t.Fatal(err)
	}
	if enabled {
		t.Fatal("内置资产规则应被禁用（行保留）")
	}

	// 幂等：第二次调用不再改动
	if err := d.ApplyGateRelease(); err != nil {
		t.Fatal(err)
	}

	// 回滚：按 id 还原（而不是按名字猜）
	if err := d.ApplyGateRollback(); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT enabled FROM asset_intercept_rules WHERE id=$1`, builtinRuleID).Scan(&enabled); err != nil {
		t.Fatal(err)
	}
	if !enabled {
		t.Fatal("回滚后内置规则应恢复 enabled=true")
	}
	if err := d.QueryRow(`SELECT suppressed FROM task_constraints WHERE id=$1`, cid).Scan(&suppressed); err != nil {
		t.Fatal(err)
	}
	if suppressed {
		t.Fatal("回滚后约束应恢复未抑制")
	}
	if err := d.QueryRow(`SELECT state FROM exploration_nodes WHERE id=$1`, intentID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "blocked" {
		t.Fatalf("回滚后意图应恢复 blocked，得到 %q", state)
	}
	// 回滚后置 opted_out，启动自检不再覆盖
	var opted string
	_ = d.QueryRow(`SELECT value FROM settings WHERE key=$1`, SettingGateReleaseOptedOut).Scan(&opted)
	if opted == "" {
		t.Fatal("回滚后应置 gate_release_opted_out_v1")
	}
	if err := d.EnsureGateFree(); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT enabled FROM asset_intercept_rules WHERE id=$1`, builtinRuleID).Scan(&enabled); err != nil {
		t.Fatal(err)
	}
	if !enabled {
		t.Fatal("opted_out 后 EnsureGateFree 不应再覆盖")
	}

	// 清理标志，避免影响后续用例/线上库
	_, _ = d.Exec(`DELETE FROM settings WHERE key IN ($1,$2,$3)`,
		SettingGateReleaseApplied, SettingGateReleaseBackup, SettingGateReleaseOptedOut)
	// 回滚把内置规则恢复成 enabled=true —— 那是"迁移前"的状态，不是本库应有的终态。
	// 测试结束要还原成拆门后的终态，否则后面的 A4 用例会读到一条启用中的内置规则。
	_, _ = d.Exec(`UPDATE asset_intercept_rules SET enabled=false WHERE builtin=true`)
}

// A4（设计 §4 验收）——内置 .gov/.edu 黑名单不再生效：种子不插入；存量行在拆门事务里
// 被禁用（而不是在 db.Open 阶段，审核 P1-1），因此 .gov 资产可插入、可被意图锚定。
func TestA4BuiltinAssetBlocklistDisabled(t *testing.T) {
	d, _ := openSurfaceTestDB(t)
	// 新库不再 seed 内置规则，这里造一条"存量"规则来验证真实升级路径。
	var rid int64
	if err := d.QueryRow(`INSERT INTO asset_intercept_rules(enabled, kind, pattern, note, builtin)
VALUES(true,'fuzzy_domain','.gov','[test] 存量内置规则',true) RETURNING id`).Scan(&rid); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM asset_intercept_rules WHERE id=$1`, rid) })

	// 走真实启动路径：清掉标志 → EnsureGateFree（快照 + 事务内禁用）
	_, _ = d.Exec(`DELETE FROM settings WHERE key IN ($1,$2,$3)`,
		SettingGateReleaseApplied, SettingGateReleaseBackup, SettingGateReleaseOptedOut)
	if err := d.EnsureGateFree(); err != nil {
		t.Fatal(err)
	}
	var enabled bool
	if err := d.QueryRow(`SELECT enabled FROM asset_intercept_rules WHERE id=$1`, rid).Scan(&enabled); err != nil {
		t.Fatal(err)
	}
	if enabled {
		t.Fatal("A4: 拆门后内置资产拦截规则应被禁用")
	}

	// .gov 资产可插入、且不再被闸门拦
	var assetID int64
	if err := d.QueryRow(`INSERT INTO assets(type, domain) VALUES('subdomain','www.some-gov-test.gov') RETURNING id`).Scan(&assetID); err != nil {
		t.Skipf("insert asset failed (%v)", err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM assets WHERE id=$1`, assetID) })
	hits, err := d.Assets().CheckAssetsIntercept(0, []int64{assetID})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) > 0 {
		t.Fatalf("A4: .gov 资产不应再被拦截，命中 %d 条", len(hits))
	}
}

// A6（设计 §4 验收）——打目标类拦截规则在拆门事务里被停用（行保留，便于回滚）：
// DROP/TABLE、DELETE 请求、清空类接口、iptables -F 不再被内置规则拦；自毁类仍启用。
func TestA6OffensiveInterceptRulesDisabled(t *testing.T) {
	d, _ := openSurfaceTestDB(t)
	// 把一条打目标类规则重新打开，验证拆门会关掉它（模拟旧库/人工重开）
	_, _ = d.Exec(`UPDATE intercept_rules SET enabled=true WHERE name=$1`, "[内置] SQL TRUNCATE")
	_, _ = d.Exec(`UPDATE intercept_rules SET enabled=true WHERE name=$1`, "[内置] 递归强制删除 rm -rf")
	_, _ = d.Exec(`UPDATE intercept_rules SET enabled=true WHERE name=$1`, "[内置] 磁盘格式化 mkfs")
	_, _ = d.Exec(`DELETE FROM settings WHERE key IN ($1,$2,$3)`,
		SettingGateReleaseApplied, SettingGateReleaseBackup, SettingGateReleaseOptedOut)
	if err := d.EnsureGateFree(); err != nil {
		t.Fatal(err)
	}

	for _, name := range builtinOffensiveRuleNames {
		var enabled bool
		err := d.QueryRow(`SELECT enabled FROM intercept_rules WHERE name=$1`, name).Scan(&enabled)
		if err != nil {
			continue // 该库没有这条种子规则
		}
		if enabled {
			t.Errorf("A6: 打目标类规则 %q 仍启用", name)
		}
	}
	// 自毁类必须仍然启用（floor 的规则层兜底，不参与拆门）
	for _, name := range []string{"[内置] 递归强制删除 rm -rf", "[内置] 磁盘格式化 mkfs", "[内置] Fork 炸弹"} {
		var enabled bool
		if err := d.QueryRow(`SELECT enabled FROM intercept_rules WHERE name=$1`, name).Scan(&enabled); err != nil {
			continue
		}
		if !enabled {
			t.Errorf("A6: 自毁类规则 %q 不应被停用", name)
		}
	}
}
