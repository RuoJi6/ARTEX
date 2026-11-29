package agent

import (
	"fmt"
	"log"
	"strings"

	"github.com/Autumn-27/artex/db"
)

// gatePromptPhrases are the authorization-gate sentences the released prompts must
// not contain (design appendix A). They are used only to DECIDE whether a stored
// prompt still carries the old gate — never to rewrite text in place.
var gatePromptPhrases = []string{
	"只在授权范围内操作",
	"范围外的目标一律不碰",
	"out-of-scope",
	"绝不生成意图",
	"违反即不做",
	"最高优先级红线",
	"缺授权",
	"签署材料",
	"范围确认",
	"抽取操作约束",
	"共享不代表扩大测试授权",
	// 角色定位里的"授权渗透测试平台/系统"（文档 §5.3 要求去掉的角色级授权话术）。
	// 只用来识别"这条 DB 正文还是旧稿"，正文已等于新默认时前面的相等判断会先跳过。
	"授权渗透测试平台",
	"授权渗透测试系统",
}

// gatePromptMigratedFlag guards the one-shot prompt upgrade.
const gatePromptMigratedFlag = "gate_prompts_migrated_v1"

// HasGatePhrase reports whether a prompt body still carries an authorization-gate
// sentence. Exported for the A1 acceptance test.
func HasGatePhrase(body string) bool {
	for _, p := range gatePromptPhrases {
		if strings.Contains(body, p) {
			return true
		}
	}
	return false
}

// EnsureGateFreePrompts upgrades stored agent prompts to the gate-free built-in
// bodies (design §8.1).
//
// Rules, in order:
//   - no stored version → seed the new body;
//   - stored body already equals the new built-in → nothing to do (idempotent);
//   - stored body has no gate phrase → leave it alone (operator rewrote it);
//   - the current version was NOT written by the platform (author is anything but
//     "system") → skip and log. The UI saves as "ui", imports as "restore", manual
//     edits as "human"; auto-migration must never overwrite any of them.
//   - the switch is optimistic-locked on current_prompt_id, so a version saved
//     while the migration runs is left alone instead of being replaced.
//
// If any agent fails, the global flag is NOT written: the next startup retries the
// failed ones instead of silently freezing them on the old body (审核 P1-3).
func EnsureGateFreePrompts(pg *db.DB) error {
	if pg == nil {
		return nil
	}
	if v, _, _ := pg.GetSetting(gatePromptMigratedFlag); v == "done" {
		return nil
	}
	seeds := BuiltinPromptSeeds()
	seeds["reporter"] = ReporterDefaultPrompt
	var failures []string
	var plan []db.PromptUpgrade
	type candidate struct {
		key string
		a   *db.Agent
	}
	var candidates []candidate
	for key, body := range seeds {
		if strings.TrimSpace(body) == "" {
			continue
		}
		a, err := pg.GetAgentByKey(key)
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", key, err))
			continue
		}
		if a == nil {
			continue // agent 尚未创建（全新库由 seedPrompts 直接播种最新默认）
		}
		cur, oldPID, err := currentPromptWithID(pg, a.ID)
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", key, err))
			continue
		}
		if strings.TrimSpace(cur) == "" {
			if err := pg.SeedPromptIfEmpty(a.ID, body); err != nil {
				failures = append(failures, fmt.Sprintf("%s: seed: %v", key, err))
			}
			continue
		}
		if strings.TrimSpace(cur) == strings.TrimSpace(body) {
			continue
		}
		if !HasGatePhrase(cur) {
			continue // already gate-free or operator-rewritten
		}
		operatorOwned, author, err := promptOperatorOwned(pg, a.ID)
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", key, err))
			continue
		}
		if operatorOwned {
			log.Printf("[gate] %s 当前提示词由 %q 保存，跳过自动迁移", key, author)
			continue
		}
		candidates = append(candidates, candidate{key: key, a: a})
		plan = append(plan, db.PromptUpgrade{
			AgentID:  a.ID,
			OldPID:   oldPID,
			Template: body,
			Note:     "拆授权门 v1（gate-free）",
			By:       "system",
		})
	}
	if len(plan) > 0 {
		// 一事务提交全部升级：不会出现"一半 agent 已换、一半还在旧正文"的启动态。
		applied, err := pg.ApplyPromptUpgrades(plan)
		if err != nil {
			return fmt.Errorf("提示词迁移事务失败（已整体回滚）: %w", err)
		}
		for _, c := range candidates {
			ver, ok := applied[c.a.ID]
			if !ok {
				log.Printf("[gate] %s 当前版本在迁移期间被改动，保留操作员版本", c.key)
				continue
			}
			_, _ = pg.RecordGateAudit(0, "system", "prompt_migrated", c.key, map[string]any{
				"new_version": ver,
				"note":        "gate-free v1",
			}, "migrate", "authorization gate removed")
			log.Printf("[gate] %s 提示词已迁移为拆门版本 (v%d)", c.key, ver)
		}
	}
	if len(failures) > 0 {
		// 不写 done 标志：下次启动重试失败的 agent，而不是把它们永久冻在旧正文上。
		return fmt.Errorf("提示词迁移部分失败（标志未置位，下次启动重试）：%s", strings.Join(failures, "; "))
	}
	return pg.SetSetting(gatePromptMigratedFlag, "done")
}

// currentPromptWithID returns the agent's current prompt body and its version id.
func currentPromptWithID(pg *db.DB, agentID int64) (string, int64, error) {
	var body string
	var pid int64
	err := pg.QueryRow(`SELECT COALESCE(p.template_text,''), COALESCE(p.id,0)
FROM agents a LEFT JOIN agent_prompts p ON p.id=a.current_prompt_id WHERE a.id=$1`, agentID).Scan(&body, &pid)
	if err != nil {
		return "", 0, err
	}
	return body, pid, nil
}

// PromptAuthorIsPlatform reports whether a prompt version author may be replaced by
// an automatic prompt migration. Only the platform's own saves ("system", or a
// legacy seed with no author and the built-in note) qualify. Every other author —
// "ui" from the web editor, "human" from a manual edit, "restore" from a snapshot
// push, anything else — belongs to the operator and is never overwritten.
func PromptAuthorIsPlatform(by, note string) bool {
	by = strings.ToLower(strings.TrimSpace(by))
	if by == "system" {
		return true
	}
	if by == "" && (note == "" || note == "内置默认") {
		return true
	}
	return false
}

// promptOperatorOwned reports whether the current prompt version was saved by a
// human-facing path.
func promptOperatorOwned(pg *db.DB, agentID int64) (bool, string, error) {
	by, note, err := pg.PromptAuthor(agentID)
	if err != nil {
		return true, "", err // 读不到作者 → 按"人的版本"处理，宁可不迁移
	}
	if PromptAuthorIsPlatform(by, note) {
		return false, by, nil
	}
	return true, by, nil
}
