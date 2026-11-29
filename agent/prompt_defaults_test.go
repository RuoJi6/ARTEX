package agent

import (
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

// trimPromptTail 归一两边尾部空白：DB 正文经 psql -At 导出会多一个换行，这是导出
// 噪声，不代表内容漂移。
func trimPromptTail(s string) string { return strings.TrimRight(s, "\n") }

// firstDiff 给出两段文本第一处差异的上下文，让漂移失败信息能直接定位。
func firstDiff(want, got string) string {
	n := len(want)
	if len(got) < n {
		n = len(got)
	}
	for i := 0; i < n; i++ {
		if want[i] != got[i] {
			lo := i - 40
			if lo < 0 {
				lo = 0
			}
			hi := i + 40
			if hi > n {
				hi = n
			}
			return "第 " + strconv.Itoa(i) + " 字节起不同：\n  代码默认: " + want[lo:hi] + "\n  库内正文: " + got[lo:hi]
		}
	}
	if len(want) != len(got) {
		return "长度不同：代码默认 " + strconv.Itoa(len(want)) + " 字节，库内 " + strconv.Itoa(len(got)) + " 字节"
	}
	return ""
}

// TestPromptDefaultsMatchDatabase 是阶段 B「已知漂移」的根治闸门。
//
// 以前：DB 里是打了补丁的 planner / worker 正文，代码默认值还是旧文本 —— 全新部署会
// 退回旧行为，`/prompt/reset` 一按就把补丁丢掉。
// 现在：正文只有一份源（agent/prompts/*.default.txt），代码默认值与推库都读它。
//
// **刻意不跟 ARTEX_PG_DSN 走**：常规 `go test` 只许连 artex_test（那边没有 agent_prompts
// 行，验不出漂移）。真正的漂移检查要对着**装了提示词的库**做，所以单独用
// ARTEX_PROMPT_DRIFT_DSN 显式点名，默认整条跳过——不会因为手滑连上线上库。
//
// 手动跑（只读，不写库）：
//
//	ARTEX_PROMPT_DRIFT_DSN='postgres://artex:***@artex-postgres-1:5432/artex?sslmode=disable' \
//	  go test ./agent/ -run TestPromptDefaultsMatchDatabase -v
func TestPromptDefaultsMatchDatabase(t *testing.T) {
	dsn := os.Getenv("ARTEX_PROMPT_DRIFT_DSN")
	if dsn == "" {
		t.Skip("未设置 ARTEX_PROMPT_DRIFT_DSN —— 跳过「代码默认值 vs DB 正文」漂移检查（常规 go test 只连 artex_test，那里没有提示词行）")
	}
	d, err := db.Open(dsn)
	if err != nil {
		t.Fatalf("连不上 ARTEX_PROMPT_DRIFT_DSN 指定的库: %v", err)
	}
	defer d.Close() // 只读检查，不写库

	for _, c := range []struct{ agentKey, def string }{
		{"planner", plannerDefaultTmpl},
		{"worker", workerDefaultTmpl},
	} {
		var body string
		err := d.QueryRow(`SELECT p.template_text FROM agents a
JOIN agent_prompts p ON p.id = a.current_prompt_id WHERE a.key = $1`, c.agentKey).Scan(&body)
		if err != nil {
			t.Errorf("%s 取不到库内提示词: %v", c.agentKey, err)
			continue
		}
		if trimPromptTail(body) != trimPromptTail(c.def) {
			t.Errorf("%s 提示词漂移：代码默认值 ≠ DB 当前正文。\n%s\n修法：把 agent/prompts/%s.default.txt 推库（tools/prompts_snapshot.ps1 -Restore …），或反过来同步代码。",
				c.agentKey, firstDiff(trimPromptTail(c.def), trimPromptTail(body)), c.agentKey)
		}
	}
}

// TestPromptDefaultsRenderable 是不依赖库的那一半守卫：默认正文必须是能渲染的 Go
// 模板，且引用的变量都在各自的 catalog 里。改散文时手滑把 {{.Goal}} 写成 {{.goal}}，
// renderSystem 会静默退回默认值——那等于用户改不了提示词，很难发现。
func TestPromptDefaultsRenderable(t *testing.T) {
	if _, err := renderTmpl(plannerDefaultTmpl, PlannerVars{Goal: "g", Scope: "s", AssetSummary: "a", DataDir: "/d", Now: "n"}); err != nil {
		t.Fatalf("planner 默认正文渲染失败: %v", err)
	}
	if _, err := renderTmpl(workerDefaultTmpl, WorkerVars{ProxyAddr: "p", WorkerName: "w", DataDir: "/d", Now: "n"}); err != nil {
		t.Fatalf("worker 默认正文渲染失败: %v", err)
	}
	// 渲染结果不该还留着未替换的 {{…}} 残留
	out, _ := renderTmpl(plannerDefaultTmpl, PlannerVars{Goal: "目标X"})
	if !strings.Contains(out, "目标X") {
		t.Fatal("planner 默认正文没把 {{.Goal}} 渲染出来")
	}
}

// TestPromptDefaultsMentionPhaseBCapabilities 守住阶段 B 的四件能力在提示词里"确实被
// 提到"：矩阵领格子、版本定向、lookup_vuln、verdict 回写。摘掉其中任何一条，模型就会
// 退回盲探——这类"悄悄删掉一段话"的回归靠人眼审不出来。
func TestPromptDefaultsMentionPhaseBCapabilities(t *testing.T) {
	planner := []string{
		"gaps_top",        // B2：按 EV 排好的待验证格子
		"surface_cell_id", // B4：派单绑定格子
		"tech_matrix",     // B2：版本矩阵
		"lookup_vuln",     // B3：离线候选查询
		"verify_cmd",      // B4：假设卡
		"falsify_if",      // B4：假设卡
		"vuln_class",      // B4：假设卡
		"negative",        // B1：格子的状态语义
		"同格不重派",           // B1/B2：物理去重
	}
	for _, needle := range planner {
		if !strings.Contains(plannerDefaultTmpl, needle) {
			t.Errorf("planner 默认提示词里缺少 %q —— 阶段 B 的能力没接进提示词", needle)
		}
	}
	worker := []string{
		"lookup_vuln",        // B3
		"verdict",            // B4：结论回写
		"confirmed",          // B4 判决
		"rejected",           // B4 判决
		"inconclusive",       // B4 判决
		"coverage_note",      // B3：覆盖率结论语义
		"branch_not_indexed", // B3：没有结论 ≠ 没洞
		"tech: ",             // B2：版本事实的文本契约
	}
	for _, needle := range worker {
		if !strings.Contains(workerDefaultTmpl, needle) {
			t.Errorf("worker 默认提示词里缺少 %q —— 阶段 B 的能力没接进提示词", needle)
		}
	}
	// 模板变量必须还在（缺了渲染就失败、退回默认值，等于用户改不了提示词）
	for _, v := range []string{"{{.Goal}}"} {
		if !strings.Contains(plannerDefaultTmpl, v) {
			t.Errorf("planner 默认提示词缺模板变量 %s", v)
		}
	}
}
