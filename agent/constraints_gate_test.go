package agent

import (
	"net/url"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/gate"
)

// A2（设计 §4 验收）——约束注入按 origin 分级：
// 无约束 → 注入块为空；只有 origin=human 的 deny 生效；origin=system 的自动抽取项
// 一律不注入（即使不 suppressed）。
func TestA2ConstraintBlockOnlyHuman(t *testing.T) {
	dsn, _, err := db.DSN()
	if err != nil {
		t.Skipf("no database config (%v) — skipping", err)
	}
	if u, perr := url.Parse(dsn); perr == nil && strings.TrimPrefix(u.Path, "/") == "artex" {
		t.Skip("refuse to run against the live database; point ARTEX_PG_DSN at artex_test")
	}
	d, err := db.Open(dsn)
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	t.Cleanup(func() { d.Close() })

	expID, err := d.CreateExploration("constraint-test", "A2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM explorations WHERE id=$1`, expID) })

	gate.SetStore(gateSettings(map[string]string{
		gate.SettingConstraintOrigins:    `["human"]`,
		gate.SettingMaterialIntentFilter: "true",
	}))
	t.Cleanup(func() {
		gate.SetStore(nil)
		gate.Invalidate()
	})

	ts := d.Exploration(expID)

	// 1) 无约束 → 空块（不留任何边界话术）
	if got := constraintBlock(ts); got != "" {
		t.Fatalf("A2: 无约束时应为空块，得到 %q", got)
	}

	// 2) goals 自动抽取的授权类约束 → 仍为空块
	if _, err := ts.AddConstraint("deny", "只在授权范围内测试", "system"); err != nil {
		t.Fatal(err)
	}
	if got := constraintBlock(ts); got != "" {
		t.Fatalf("A2: system 约束不应注入，得到 %q", got)
	}

	// 3) 用户手写的 deny → 只注入这一条
	if _, err := ts.AddConstraint("deny", "不要对 payment.example.com 做写操作", "human"); err != nil {
		t.Fatal(err)
	}
	got := constraintBlock(ts)
	if !strings.Contains(got, "不要对 payment.example.com 做写操作") {
		t.Fatalf("A2: human 约束未注入: %q", got)
	}
	if strings.Contains(got, "只在授权范围内测试") {
		t.Fatalf("A2: system 约束被注入了: %q", got)
	}

	// 4) 用户手动抑制的 human 约束 → 不注入
	var humanID int64
	if err := d.QueryRow(`SELECT id FROM task_constraints WHERE exploration_id=$1 AND origin='human'`, expID).Scan(&humanID); err != nil {
		t.Fatal(err)
	}
	if err := ts.SetConstraintSuppressed(humanID, true); err != nil {
		t.Fatal(err)
	}
	if got := constraintBlock(ts); got != "" {
		t.Fatalf("A2: 已抑制的约束不应注入，得到 %q", got)
	}
}

// openTestExploration 打开测试库并建一个隔离的 exploration（跑完级联清理）。
func openTestExploration(t *testing.T, tag string) (*db.DB, int64) {
	t.Helper()
	dsn, _, err := db.DSN()
	if err != nil {
		t.Skipf("no database config (%v) — skipping", err)
	}
	if u, perr := url.Parse(dsn); perr == nil && strings.TrimPrefix(u.Path, "/") == "artex" {
		t.Skip("refuse to run against the live database; point ARTEX_PG_DSN at artex_test")
	}
	d, err := db.Open(dsn)
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	t.Cleanup(func() { d.Close() })
	expID, err := d.CreateExploration("gate-test", tag)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM explorations WHERE id=$1`, expID) })
	return d, expID
}

// gateSettings is a tiny settings source for policy tests.
func gateSettings(values map[string]string) gate.SettingsStore { return gateSettingsMap(values) }

type gateSettingsMap map[string]string

func (m gateSettingsMap) GetSetting(key string) (string, bool, error) {
	v, ok := m[key]
	return v, ok, nil
}

// 审核 P1-4：goals 拆解器从任务描述里登记的操作员禁止项，origin 必须落成 human，
// 否则 constraints_inject_origins=["human"] 会把它整条丢掉——用户写下的"不要动 X"
// 形同没写。这里走完整的「登记 → 注入」链路，而不是直接插一条 human 行。
func TestGoalsRegisteredConstraintIsInjected(t *testing.T) {
	d, expID := openTestExploration(t, "P1-4")
	gate.SetStore(gateSettings(map[string]string{gate.SettingConstraintOrigins: `["human"]`}))
	t.Cleanup(func() { gate.SetStore(nil); gate.Invalidate() })

	ts := d.Exploration(expID)
	goals := &ToolSet{ts: ts, worker: "goals"}
	if _, err := goals.addOneConstraint(constraintItem{Text: "不要对 payment.example.com 做写操作", Type: "deny"}); err != nil {
		t.Fatal(err)
	}
	var origin string
	if err := d.QueryRow(`SELECT COALESCE(origin,'') FROM task_constraints WHERE exploration_id=$1`, expID).Scan(&origin); err != nil {
		t.Fatal(err)
	}
	if origin != "human" {
		t.Fatalf("goals 登记的约束 origin 应为 human，得到 %q", origin)
	}
	block := constraintBlock(ts)
	if !strings.Contains(block, "不要对 payment.example.com 做写操作") {
		t.Fatalf("任务描述里的禁止项未注入 planner/worker 提示词: %q", block)
	}
}

// 审核 P1-4 后半段：历史 goals 约束（origin=goals 且已 suppressed）在 UI 里被人工
// 编辑确认后必须重新生效——否则操作员改完"保存成功"，planner/worker 仍然看不到。
func TestHumanEditRevivesLegacyConstraint(t *testing.T) {
	d, expID := openTestExploration(t, "P1-4-edit")
	gate.SetStore(gateSettings(map[string]string{gate.SettingConstraintOrigins: `["human"]`}))
	t.Cleanup(func() { gate.SetStore(nil); gate.Invalidate() })
	ts := d.Exploration(expID)

	// 模拟历史数据：goals 抽的授权类约束，发布时被抑制
	id, err := ts.AddConstraint("deny", "不要碰 order.example.com 的写接口", "goals")
	if err != nil {
		t.Fatal(err)
	}
	if err := ts.SetConstraintSuppressed(id, true); err != nil {
		t.Fatal(err)
	}
	if got := constraintBlock(ts); got != "" {
		t.Fatalf("历史 goals 约束不应注入，得到 %q", got)
	}

	// 操作员在 UI 里编辑并保存
	if err := ts.UpdateConstraintByHuman(id, "deny", "不要碰 order.example.com 的写接口（含批量导入）"); err != nil {
		t.Fatal(err)
	}
	var origin string
	var suppressed bool
	if err := d.QueryRow(`SELECT COALESCE(origin,''), suppressed FROM task_constraints WHERE id=$1`, id).Scan(&origin, &suppressed); err != nil {
		t.Fatal(err)
	}
	if origin != "human" || suppressed {
		t.Fatalf("人工编辑后应变成 human 且解除抑制，得到 origin=%q suppressed=%v", origin, suppressed)
	}
	if got := constraintBlock(ts); !strings.Contains(got, "含批量导入") {
		t.Fatalf("人工编辑后的约束未注入: %q", got)
	}
}
