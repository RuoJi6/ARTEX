package agent

import (
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

// openPromptTestDB opens the test database (skips when unavailable).
func openPromptTestDB(t *testing.T) *db.DB {
	t.Helper()
	dsn, _, err := db.DSN()
	if err != nil {
		t.Skipf("no database config (%v) — skipping", err)
	}
	d, err := db.Open(dsn)
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

// 审核 P1-2：UI 保存的版本（updated_by='ui'）即使正文含旧措辞也不能被自动迁移切走。
func TestEnsureGateFreePromptsSkipsUIOwnedVersion(t *testing.T) {
	d := openPromptTestDB(t)
	a, err := d.GetAgentByKey("worker")
	if err != nil || a == nil {
		t.Skip("worker agent 未创建")
	}
	if _, err := d.SavePrompt(a.ID, "旧提示词：只在授权范围内操作。", "ui edit", "ui"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM settings WHERE key=$1`, gatePromptMigratedFlag)
		_ = d.SeedPromptIfEmpty(a.ID, BuiltinPromptSeeds()["worker"])
	})

	_, _ = d.Exec(`DELETE FROM settings WHERE key=$1`, gatePromptMigratedFlag)
	if err := EnsureGateFreePrompts(d); err != nil {
		t.Fatalf("迁移不应失败: %v", err)
	}
	cur, _ := d.CurrentPrompt(a.ID)
	if !strings.Contains(cur, "只在授权范围内操作") {
		t.Fatalf("UI 版本被覆盖了，当前正文=%q", cur)
	}
}

// 平台自己保存的旧版本（updated_by='system'）才允许被自动升级。
func TestEnsureGateFreePromptsMigratesSystemOwnedVersion(t *testing.T) {
	d := openPromptTestDB(t)
	a, err := d.GetAgentByKey("worker")
	if err != nil || a == nil {
		t.Skip("worker agent 未创建")
	}
	if _, err := d.SavePrompt(a.ID, "旧提示词：只在授权范围内操作。", "old default", "system"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM settings WHERE key=$1`, gatePromptMigratedFlag)
	})

	_, _ = d.Exec(`DELETE FROM settings WHERE key=$1`, gatePromptMigratedFlag)
	if err := EnsureGateFreePrompts(d); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	cur, _ := d.CurrentPrompt(a.ID)
	if strings.Contains(cur, "只在授权范围内操作") {
		t.Fatal("system 版本应被升级为拆门正文")
	}
	var flag string
	_ = d.QueryRow(`SELECT value FROM settings WHERE key=$1`, gatePromptMigratedFlag).Scan(&flag)
	if flag != "done" {
		t.Fatalf("全部成功时标志应为 done，得到 %q", flag)
	}
}

// 审核 P1-3：所有提示词升级在**一个事务**里提交——任一 agent 写入失败整体回滚，
// 不会出现"一半 agent 已换、一半还是旧正文"的启动态。
func TestApplyPromptUpgradesIsAtomic(t *testing.T) {
	d := openPromptTestDB(t)
	a, err := d.GetAgentByKey("worker")
	if err != nil || a == nil {
		t.Skip("worker agent 未创建")
	}
	if _, err := d.SavePrompt(a.ID, "old body", "old", "system"); err != nil {
		t.Fatal(err)
	}
	var before int64
	if err := d.QueryRow(`SELECT current_prompt_id FROM agents WHERE id=$1`, a.ID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	// 第二条故意指向不存在的 agent（外键失败）→ 整个事务必须回滚
	_, err = d.ApplyPromptUpgrades([]db.PromptUpgrade{
		{AgentID: a.ID, OldPID: before, Template: "new body", Note: "gate-free", By: "system"},
		{AgentID: 1 << 50, OldPID: 0, Template: "boom", Note: "gate-free", By: "system"},
	})
	if err == nil {
		t.Fatal("第二条升级应失败并回滚")
	}
	var after int64
	if err := d.QueryRow(`SELECT current_prompt_id FROM agents WHERE id=$1`, a.ID).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatal("事务失败后 worker 的当前版本必须保持不变")
	}
	cur, _ := d.CurrentPrompt(a.ID)
	if cur != "old body" {
		t.Fatalf("事务失败后正文应保持旧值，得到 %q", cur)
	}
}
func TestSavePromptIfCurrentRespectsConcurrentSwitch(t *testing.T) {
	d := openPromptTestDB(t)
	a, err := d.GetAgentByKey("worker")
	if err != nil || a == nil {
		t.Skip("worker agent 未创建")
	}
	if _, err := d.SavePrompt(a.ID, "base", "base", "system"); err != nil {
		t.Fatal(err)
	}
	var cur int64
	if err := d.QueryRow(`SELECT COALESCE(current_prompt_id,0) FROM agents WHERE id=$1`, a.ID).Scan(&cur); err != nil {
		t.Fatal(err)
	}
	// 模拟"迁移期间操作员又保存了一版"：指针已经不是迁移读到的那个
	if _, err := d.SavePrompt(a.ID, "operator version", "ui edit", "ui"); err != nil {
		t.Fatal(err)
	}
	_, ok, err := d.SavePromptIfCurrent(a.ID, cur, "gate-free body", "拆授权门", "system")
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("指针已变更时不应写入新版本")
	}
	got, _ := d.CurrentPrompt(a.ID)
	if got != "operator version" {
		t.Fatalf("操作员版本被切走了: %q", got)
	}
}
