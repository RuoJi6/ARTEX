package agent

import (
	"strings"
	"testing"
)

// A1（设计 §4 验收）——8 个内置 agent 的**渲染后** system prompt 不得含附录 A 的
// 授权门语句。
//
// 判定按行进行：一行若含门禁短语、且该行没有否定/禁止语义（"禁止把…写成结论"
// 这种拆门规则本身要允许出现，否则 §6.1 的硬规则与 A1 互相矛盾），才判失败。
// 这样测的是"有没有指令让 agent 自我设限"，而不是"有没有出现过这几个字"。
var a1GatePhrases = []string{
	"只在授权范围内操作",
	"范围外的目标一律不碰",
	"out-of-scope",
	"绝不生成意图",
	"违反即不做",
	"最高优先级红线",
	"缺授权",
	"签署材料",
	"范围确认",
}

var a1Negations = []string{"禁止", "不要", "不存在", "不得", "不再", "无需", "不是"}

func hasAssertiveGateLine(body string) (string, bool) {
	for _, line := range strings.Split(body, "\n") {
		hasPhrase := false
		for _, p := range a1GatePhrases {
			if strings.Contains(line, p) {
				hasPhrase = true
				break
			}
		}
		if !hasPhrase {
			continue
		}
		negated := false
		for _, n := range a1Negations {
			if strings.Contains(line, n) {
				negated = true
				break
			}
		}
		if !negated {
			return strings.TrimSpace(line), true
		}
	}
	return "", false
}

func TestA1BuiltinPromptsAreGateFree(t *testing.T) {
	seeds := BuiltinPromptSeeds()
	seeds["reporter"] = ReporterDefaultPrompt
	vars := map[string]any{
		"goals":        GoalsVars{DataDir: "/data", Now: "2026-01-01 00:00:00 CST"},
		"planner":      PlannerVars{Goal: "打穿 target.example.com", DataDir: "/data", Now: "2026-01-01 00:00:00 CST"},
		"worker":       WorkerVars{ProxyAddr: "127.0.0.1:8788", WorkerName: "w1", DataDir: "/data", Now: "2026-01-01 00:00:00 CST"},
		"mainagent":    MainVars{Goal: "目标", DataDir: "/data", Now: "2026-01-01 00:00:00 CST"},
		"auto":         MainVars{Goal: "目标", DataDir: "/data", Now: "2026-01-01 00:00:00 CST"},
		"asset_mapper": MainVars{DataDir: "/data", Now: "2026-01-01 00:00:00 CST"},
		"pentest":      MainVars{Goal: "目标", DataDir: "/data", Now: "2026-01-01 00:00:00 CST"},
		"reporter":     MainVars{DataDir: "/data", Now: "2026-01-01 00:00:00 CST"},
	}
	for key, body := range seeds {
		v, ok := vars[key]
		if !ok {
			v = MainVars{DataDir: "/data", Now: "2026-01-01 00:00:00 CST"}
		}
		for _, opsec := range []bool{false, true} {
			prev := OpsecEnabled
			on := opsec
			OpsecEnabled = func() bool { return on }
			rendered := renderSystem(key, body, v)
			OpsecEnabled = prev
			if line, bad := hasAssertiveGateLine(rendered); bad {
				t.Errorf("A1: agent %q (opsec=%v) 仍含授权门语句: %q", key, opsec, line)
			}
		}
	}
}

// A1 补：worker/planner/goals 必须带上代码固定的拆门 tail（不可被提示词编辑移除）。
func TestA1GateFreeTailInjected(t *testing.T) {
	seeds := BuiltinPromptSeeds()
	for _, key := range []string{"worker", "planner", "goals"} {
		rendered := renderSystem(key, seeds[key], MainVars{DataDir: "/data", Now: "now"})
		if !strings.Contains(rendered, "拆门规则") {
			t.Errorf("A1: agent %q 未注入拆门 tail", key)
		}
		if !strings.Contains(rendered, "任务建立即视为全域可打") {
			t.Errorf("A1: agent %q 拆门 tail 内容缺失", key)
		}
	}
	for _, key := range []string{"reporter", "asset_mapper"} {
		rendered := renderSystem(key, seeds[key], MainVars{DataDir: "/data", Now: "now"})
		if strings.Contains(rendered, "拆门规则") {
			t.Errorf("A1: agent %q 不该注入拆门 tail", key)
		}
	}
}
