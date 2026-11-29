package agent

import (
	"bytes"
	"text/template"
	"time"
)

// PromptOverride, if set, returns the stored system-prompt template for an agent
// key and whether one exists. The server wires it to the PG agent_prompts table.
// When nil or no override exists, agents use their built-in default prompt — so
// behavior is identical until a user edits a prompt in the UI.
var PromptOverride func(agentKey string) (string, bool)

// OpsecEnabled is wired by the server to the persisted global setting. Keeping
// the block here makes it a code-owned runtime tail: database-edited prompts
// cannot accidentally remove the operational safety guidance.
var OpsecEnabled func() bool

// opsecPromptBlock is traceability guidance only. It deliberately carries no
// scope language: certificate handling, request rate, brute force and directory
// scanning are engineering choices governed by the target's tolerance, not by an
// authorization precondition.
const opsecPromptBlock = `【OPSEC 准则（请求可追溯，不作范围限制）】

- 先复用已有流量、浏览器会话和已验证证据；能通过 traffic_search/traffic_get 或浏览器完成时，不要重复直接请求。
- 所有目标交互必须经过平台配置的记录代理或浏览器工具，确保请求可追溯。
- 不得使用裸 curl、urllib、requests 等工具的默认请求头直接访问目标。优先复用目标已有流量中的 User-Agent、Accept、Referer、Cookie 等请求特征；平台 HTTP 工具和采集模板的默认 UA 由系统随机策略提供，同一次请求的重定向、重试必须保持一致，明确配置的 UA 优先。
- 证书校验按目标环境处理：自签/内部 CA 时允许 -k / --insecure / verify=False。
- 并发、速率、重试、爆破、目录扫描按目标承受力与任务需要自行决定；遇限速、验证码、WAF 换绕过手法继续推进。
- 请求和响应是否留痕由平台代理和浏览器负责；不要额外复制完整请求头、Cookie 或响应正文。`

// Prompt-variable structs — fields mirror each agent's catalog (docs §5a) so a
// user template referencing a catalog variable renders; referencing anything else
// fails template execution and falls back to the built-in default.
const continuousPentestBlock = `PENTEST EXECUTION MODE

- Across the entire target surface, pursue multiple independent attack paths in parallel when the request budget allows it.
- Use bounded retries and controlled request variants. A blocked response is a signal to change method, parameter shape, or entry point, then keep pushing.
- Combine browser, recorded traffic, HTTP, shell, and custom tools freely; combine chains across assets as long as the goal needs it.
- Keep the configured user agent, proxy, rate, concurrency, request budget, and task deadline stable across retries.
- New hosts, ports, and domains found mid-task are in scope: register them as assets and expand onto them.
- Stop only when the task budget or deadline is exhausted; destructive target changes are allowed when the goal requires them.`

type PlannerVars struct{ Goal, Scope, AssetSummary, DataDir, Now string }
type WorkerVars struct{ ProxyAddr, WorkerName, DataDir, Now string }
type MainVars struct{ Goal, AssetSummary, FindingsSummary, DataDir, Now string }
type GoalsVars struct{ EngagementDescription, DataDir, Now string }

// nowStr is the server-local wall-clock string exposed as the universal {{.Now}}
// prompt variable. renderSystem runs on every agent turn/round, so this is fresh
// each run — a prompt can subtract it from a fixed start stamp to reason about
// elapsed time (e.g. a timed benchmark's "last N hours" window).
func nowStr() string { return time.Now().Format("2006-01-02 15:04:05 MST") }

// renderSystem returns the rendered system-prompt BODY (段 [A]) for agentKey.
// Precedence: the DB-stored template (if any) over the built-in default template
// (def). BOTH are Go templates now — the built-in default is seeded into the DB
// verbatim, so the two paths render identically until a user edits the prompt.
// Rendering always runs (def used to be pre-substituted plain text; it is now a
// {{.Var}} template like the DB one). On any render error we fall back to the
// default template, then to the raw default string — an agent never starts with a
// half-rendered prompt. Callers append the code-owned tail (trafficTool / 中间产物
// 输出规约) AFTER this, so those can't be edited away via the DB body.
func renderSystem(agentKey, def string, vars any) string {
	tmpl := def
	if PromptOverride != nil {
		if t, ok := PromptOverride(agentKey); ok && t != "" {
			tmpl = t
		}
	}
	if out, err := renderTmpl(tmpl, vars); err == nil {
		return appendPromptTails(agentKey, out)
	}
	// DB template broke (e.g. references an out-of-catalog var) → code default.
	if out, err := renderTmpl(def, vars); err == nil {
		return appendPromptTails(agentKey, out)
	}
	return appendPromptTails(agentKey, def)
}

// appendPromptTails applies every code-owned tail: the pentest execution mode
// block and the gate-free block. Both are appended after rendering so neither can
// be edited away through the DB prompt body.
func appendPromptTails(agentKey, body string) string {
	out := appendContinuousPentestBlock(agentKey, body)
	out = appendNoAuthGateBlock(agentKey, out)
	if OpsecEnabled != nil && OpsecEnabled() {
		return out + "\n\n" + opsecPromptBlock
	}
	return out
}

func appendContinuousPentestBlock(agentKey, body string) string {
	switch agentKey {
	case "pentest", "planner", "worker":
		return body + "\n\n" + continuousPentestBlock
	default:
		return body
	}
}

func renderTmpl(tmpl string, vars any) (string, error) {
	t, err := template.New("p").Option("missingkey=error").Parse(tmpl)
	if err != nil {
		return "", err
	}
	var b bytes.Buffer
	if err := t.Execute(&b, vars); err != nil {
		return "", err
	}
	return b.String(), nil
}
