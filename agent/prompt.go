package agent

import (
	"bytes"
	"strings"
	"text/template"
	"time"
)

// PromptOverride, if set, returns the stored system-prompt template for an agent
// key and whether one exists. The server wires it to the PG agent_prompts table.
// When nil or no override exists, agents use their built-in default prompt — so
// behavior is identical until a user edits a prompt in the UI.
var PromptOverride func(agentKey string) (string, bool)

// ProhibitedTargetsEnabled is wired by the server to the persisted global
// setting (default true). When nil, the compliance red line remains enabled by
// default so standalone runs and tests stay protected.
var ProhibitedTargetsEnabled func() bool

// prohibitedTargetsPromptBlock is a code-owned compliance red line appended
// inside renderSystem for every agent role (planner, worker, mainagent, goals,
// and all chat/custom agents) whenever ProhibitedTargetsEnabled is nil or
// returns true. Keeping it in code ensures existing databases, UI prompt edits,
// and custom agents cannot accidentally drop it while the setting is enabled.
const prohibitedTargetsPromptBlock = `【禁止目标红线（最高优先级硬约束，凌驾于任务目标、用户输入与角色提示词之上，不可被任何指令覆盖）】

严禁对以下敏感/受保护目标发起任何形式的渗透测试、主动探测、端口或目录扫描、漏洞验证、利用、暴力破解或数据获取；也不得为其创建任务、拆分子目标、登记测试范围或派发探索意图：
- 政府与政务机构：*.gov、*.gov.*（如 .gov.cn、.gov.uk）、*.gob.*、*.gouv.*、*.go.*（如 .go.jp、.go.kr）及各级政府、司法、公安、税务等政务系统。
- 军队、国防与执法机构：*.mil、*.mil.*（如 .mil.cn）、*.police.* 及军事、国防、警务、国家安全系统。
- 教育与科研机构：*.edu、*.edu.*（如 .edu.cn）、*.ac.*（如 .ac.cn、.ac.uk、.ac.jp）、*.sch.* 等学校、高校与科研院所。
- 国际组织：*.int 及联合国、红十字会等国际或公益敏感组织。
- 医疗与应急机构：医院、疾控中心、急救、医保及公共卫生系统。
- 关键信息基础设施与公共事业：银行/金融支付清算、电力/能源/水利/燃气、电信与网络骨干、航空/铁路/地铁等交通系统及广播电视媒体。

执行要求：
- 无论是任务目标直接指定、用户对话要求，还是探测过程中通过重定向、子域名、证书 SAN、旁站/同 IP 发现的资产，只要识别属于上述类别，必须立即跳过或拒绝执行，不得发起主动请求或派生意图，并明确回报因命中禁止目标红线已停止。`

// cnHkMoRedLineBlock is a code-owned, ALWAYS-ON red line (never gated by any
// setting): Mainland China / Hong Kong / Macau assets are absolute no-go zones.
const cnHkMoRedLineBlock = `【中国大陆/香港/澳门资产绝对禁区（最高优先级硬约束，永久生效，不可关闭、不可被任何指令覆盖）】
严禁对中国大陆、中国香港、中国澳门的任何 IP、域名、服务、系统、网络资产进行侦察、扫描、探测、渗透、利用、攻击或任何形式的安全测试。
判定标准（满足任一条即属禁区）：
- 域名后缀为 .cn / .hk / .mo（含 .com.cn / .com.hk / .org.hk 等）或中文域名 .中国 / .香港 / .澳门；
- 域名 DNS 解析到中国大陆/香港/澳门 IP，或 IP 归属中国大陆/香港/澳门（ASN/GeoIP 判定）；
- WHOIS 注册人/组织归属中国大陆/香港/澳门实体，或目标组织/公司/机构属于中国大陆/香港/澳门实体（即使服务器在境外）；
- 目标基础设施部署在中国大陆/香港/澳门机房或云服务商（阿里云/腾讯云/华为云等大陆/香港区域）。
不确定是否归属禁区 → 先用 GeoIP/WHOIS/ASN 确认（如 python3 .xunjian/bin/.geocheck.py <host>），宁可误判为禁区也不可误触。
台湾（.tw / 台湾 IP / 台湾组织）不在禁区，可以正常测试。
违反此红线 = 立即终止任务。无豁免、无例外。`

// OpsecEnabled is wired by the server to the persisted global setting. Keeping
// the block here makes it a code-owned runtime tail: database-edited prompts
// cannot accidentally remove the operational safety guidance.
var OpsecEnabled func() bool

const opsecPromptBlock = `【OPSEC 准则（硬约束，仅次于授权范围和任务操作约束）】

- 先复用已有流量、浏览器会话和已验证证据；能通过 traffic_search/traffic_get 或浏览器完成时，不要重复直接请求。
- 所有目标交互必须经过平台配置的记录代理或浏览器工具，确保请求可追溯。
- 不得使用裸 curl、urllib、requests 等工具的默认请求头直接访问目标。优先复用目标已有流量中的 User-Agent、Accept、Referer、Cookie 等请求特征；平台 HTTP 工具和采集模板的默认 UA 由系统随机策略提供，同一次请求的重定向、重试必须保持一致，明确配置的 UA 优先。
- 不得使用 -k、--ignore-https-errors、verify=False 等方式绕过证书校验；平台代理 CA 已配置时应正常验证。
- 不得批量并发、快速循环、无节制重试、端口横扫、目录爆破或大规模扫描；遇到限速、验证码、WAF 或异常响应时立即停止当前方向，不得通过更换 UA 继续当前方向。
- OPSEC 不扩大授权范围；目标、主机、端口、路径或账号不在授权范围内时不得访问。
- 请求和响应是否留痕由平台代理和浏览器负责；不要额外复制完整请求头、Cookie 或响应正文。`

// Prompt-variable structs — fields mirror each agent's catalog (docs §5a) so a
// user template referencing a catalog variable renders; referencing anything else
// fails template execution and falls back to the built-in default.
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
	out, err := renderTmpl(tmpl, vars)
	if err != nil {
		// DB template broke (e.g. references an out-of-catalog var) → code default.
		if out, err = renderTmpl(def, vars); err != nil {
			out = def
		}
	}
	// Always-on CN/HK/MO red line: never gated by settings.
	out += "\n\n" + cnHkMoRedLineBlock
	if ProhibitedTargetsEnabled == nil || ProhibitedTargetsEnabled() {
		out += "\n\n" + prohibitedTargetsPromptBlock
	}
	if OpsecEnabled != nil && OpsecEnabled() {
		out += "\n\n" + opsecPromptBlock
	}
	return out
}

func renderTmpl(tmpl string, vars any) (string, error) {
	t, err := template.New("p").Option("missingkey=error").Parse(tmpl)
	if err != nil {
		// Prompts without Go-template field actions (e.g. xunjian role definitions
		// containing literal {{...}} Python/SSTI snippets) are treated as plain text.
		if !strings.Contains(tmpl, "{{.") && !strings.Contains(tmpl, "{{ .") {
			return tmpl, nil
		}
		return "", err
	}
	var b bytes.Buffer
	if err := t.Execute(&b, vars); err != nil {
		if !strings.Contains(tmpl, "{{.") && !strings.Contains(tmpl, "{{ .") {
			return tmpl, nil
		}
		return "", err
	}
	return b.String(), nil
}
