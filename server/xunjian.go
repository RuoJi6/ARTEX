package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/artex/agent"
)

// xunjian role agents seeded into the agents table so they appear in the UI
// (and can be chatted with directly). The Agent tool itself loads the role
// prompts from skills/xunjian/agents/<role>.md, so these rows are an editable
// mirror, not the runtime source of truth.
var xunjianRoleAgents = []struct {
	Key  string
	Name string
	Role string
	Desc string
}{
	{"xunjian_attacker", "xunjian 攻击手", "attacker", "攻击手 — 接收资产/线索，独立完成深度漏洞挖掘"},
	{"xunjian_scout", "xunjian 侦察兵", "scout", "侦察兵 — 持续并行扩展攻击面，发现新资产和入口点"},
	{"xunjian_dispatcher", "xunjian 调度官", "dispatcher", "战术调度官 — 种子路由+蜂群调度+WAL 评估+board 维护"},
	{"xunjian_slot_filler", "xunjian 槽位填充官", "slot-filler", "槽位填充官 — 读 spawn_requests，并行 spawn attacker/scout 填满槽位"},
	{"xunjian_watchdog", "xunjian 监工", "watchdog", "监工 — 流程合规审查和质量评分"},
	{"xunjian_vanguard", "xunjian 先遣队", "vanguard", "先遣队 — APK/固件解剖与 G0 种子提取"},
	{"xunjian_emulator", "xunjian 仿真工程师", "emulator", "仿真工程师 — QEMU 环境搭建与维护"},
	{"xunjian_fuzzer", "xunjian 模糊测试手", "fuzzer", "模糊测试手 — 覆盖率引导 fuzzing，crash 交 attacker triaging"},
}

const (
	defaultXunjianScoutLimit    = 10
	defaultXunjianAttackerLimit = 30
	defaultXunjianCriticalLimit = 30
)

// defaultXunjianPromptTemplate is the auto-completion template used when a
// user enters a bare target (domain/IP/URL) for the xunjian agent. {{target}}
// is replaced by the input; {{scout_limit}} / {{attacker_limit}} by the
// configured concurrency limits. Paths use the ARTEX session workspace
// (/workspace in the sandbox), where a byte-identical copy of the skill lives
// under .xunjian/ and bin/.
const defaultXunjianPromptTemplate = `/xunjian full 全面评估 {{target}}

核心思想: 重点打击带有域名的目标,官网是首要目标!
如果有RCE级别的成果立即通知到tg:9069595159:AAH8gH_MCx0hqduvJ4LsZ9IbzZ-Vjl4nYmc

初始化时多加一步：Turn 1 注入消息里会显示会话目录,立即用它起 daemon——
nohup python3 /workspace/bin/queue_daemon.py \
  --sdir /workspace --skill-dir /workspace/.xunjian \
  > /workspace/pipeline/daemon.log 2>&1 &

然后按协议开干：55 维度侦察蜂群、发现写 findings/inbox/、HIGH/CRIT 自动入队、
attacker 追到天花板出报告、r0XX_ref 由 daemon 自动回填。

铁律：中国大陆/港/澳资产零接触；凭据只读验证；board 只经 bin/board_add.py 写,
禁止直写 findings_board.json。重点挖掘RCE漏洞!
如果api出现高风险错误,记住是高风险错误!一定要及时的干预必要时将出问题的subagent停掉并重新排除出问题的subagent!你不要偷懒,授权问题不要再出现,dispatcher一定要保证健康,一定要保持槽位满载的状态,如果遇到dispatcher长时间不作为的状态一定要及时的干预或者换一个新的dispatcher,一定要持续消化chase.
scout{{scout_limit}}并发、attacker{{attacker_limit}}并发（致命线索/CRITICAL 直通可另加 {{critical_limit}} 个 attacker，其余排队）,严格遵守!任何的FUZZ都不要对系统造成压力!禁止DDOS、CC任何系统!`

// xunjianPromptTemplate returns the effective auto-completion template.
func (s *Server) xunjianPromptTemplate() string {
	if s != nil && s.m != nil && s.m.pg != nil {
		if v, ok, _ := s.m.pg.GetSetting(settingXunjianPromptTemplate); ok && strings.TrimSpace(v) != "" {
			return v
		}
	}
	return defaultXunjianPromptTemplate
}

var xjBareTargetRe = regexp.MustCompile(`(?i)^(?:https?://)?(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,}(?::\d+)?(?:/\S*)?$|^\d{1,3}(?:\.\d{1,3}){3}(?::\d+)?$`)

// expandXunjianPrompt auto-completes a bare target (domain/IP/URL) into the
// full xunjian prompt. Messages that already carry /xunjian or are not a bare
// target are returned unchanged.
func (s *Server) expandXunjianPrompt(msg string) string {
	trimmed := strings.TrimSpace(msg)
	if trimmed == "" || strings.Contains(strings.ToLower(trimmed), "/xunjian") {
		return msg
	}
	if !xjBareTargetRe.MatchString(trimmed) {
		return msg
	}
	out := s.xunjianPromptTemplate()
	out = strings.ReplaceAll(out, "{{target}}", trimmed)
	out = strings.ReplaceAll(out, "{{scout_limit}}", strconv.Itoa(s.xunjianScoutLimit()))
	out = strings.ReplaceAll(out, "{{attacker_limit}}", strconv.Itoa(s.xunjianAttackerLimit()))
	out = strings.ReplaceAll(out, "{{critical_limit}}", strconv.Itoa(s.xunjianCriticalLimit()))
	return out
}

// xunjianScoutLimit / xunjianAttackerLimit read the persisted concurrency
// limits (set from the UI settings page). Invalid/missing → defaults 10 / 30.
func (s *Server) xunjianScoutLimit() int {
	if s == nil || s.m == nil || s.m.pg == nil {
		return defaultXunjianScoutLimit
	}
	return proxyIntSetting(s.m.pg, settingXunjianScoutLimit, defaultXunjianScoutLimit)
}

func (s *Server) xunjianAttackerLimit() int {
	if s == nil || s.m == nil || s.m.pg == nil {
		return defaultXunjianAttackerLimit
	}
	return proxyIntSetting(s.m.pg, settingXunjianAttackerLimit, defaultXunjianAttackerLimit)
}

// xunjianCriticalLimit is the extra attacker allowance for CRITICAL/P0 clues
// (critical_bypass), on top of the regular attacker limit.
func (s *Server) xunjianCriticalLimit() int {
	if s == nil || s.m == nil || s.m.pg == nil {
		return defaultXunjianCriticalLimit
	}
	return proxyIntSetting(s.m.pg, settingXunjianCriticalLimit, defaultXunjianCriticalLimit)
}

// wireXunjian installs the xunjian runtime into the agent package: skill dir,
// data dir, enabled-agent resolver (skill visibility), and the conversation
// wake callback used by background subagents. It also seeds the xunjian agents
// and binds the xunjian skill to them.
func (s *Server) wireXunjian(skillDir, dataDir string) {
	if skillDir == "" {
		return
	}
	agent.XunjianSkillDir = filepath.Join(skillDir, "xunjian")
	agent.XunjianDataDir = dataDir
	pg := s.m.pg
	agent.XunjianEnabledFor = func(agentKey string) bool {
		if agentKey == "xunjian" || strings.HasPrefix(agentKey, "xunjian_") {
			return true
		}
		if pg == nil {
			return false
		}
		a, err := pg.GetAgentByKey(agentKey)
		if err != nil || a == nil {
			return false
		}
		names, err := pg.AgentSkillNames(a.ID)
		if err != nil {
			return false
		}
		for _, n := range names {
			if n == "xunjian" {
				return true
			}
		}
		return false
	}
	agent.XunjianWakeConversation = func(convID int64) bool { return s.wakeXunjianConversation(convID) }
	agent.XunjianWakeTask = func(taskID string) { s.wakeXunjianTask(taskID) }
	agent.XunjianLimits = func() (int, int) { return s.xunjianScoutLimit(), s.xunjianAttackerLimit() }
	agent.XunjianCriticalLimit = func() int { return s.xunjianCriticalLimit() }
	if pg != nil {
		if err := s.seedXunjianAgents(); err != nil {
			log.Printf("[xunjian] seed: %v", err)
		}
	}
	// 周期把 xunjian 任务工作区产物（资产/种子/findings）镜像进 ARTEX 的
	// 资产库、探索链路与 findings 表，让「资产覆盖图」「探索链路」有数据。
	go s.xunjianSyncLoop()
}

// wakeXunjianConversation starts a new turn for an idle conversation so a
// background subagent's message is processed. When the conversation is busy
// the message stays in the runtime's parent inbox and is delivered by the
// running turn's PreToolUse hook instead.
func (s *Server) wakeXunjianConversation(convID int64) bool {
	if s == nil || s.m == nil || s.m.pg == nil {
		return false
	}
	c, err := s.m.pg.GetConversation(convID)
	if err != nil || c == nil {
		return false
	}
	busyKey := s.convBusyKey(convID)
	s.chatMu.Lock()
	if s.chatBusy[busyKey] {
		s.chatMu.Unlock()
		return false
	}
	s.chatBusy[busyKey] = true
	s.chatMu.Unlock()
	s.runConversation(c, "[xunjian] 收到新的子 agent 消息/完成通知，请按 xunjian 协议处理。", busyKey)
	return true
}

// seedXunjianAgents creates the xunjian team-lead + role agents once and binds
// the xunjian skill to them (and to the built-in pentest agent). Guarded by a
// settings flag so user edits/deletions survive restarts.
func (s *Server) seedXunjianAgents() error {
	const flag = "xunjian_agents_seed_v1"
	if v, _, _ := s.m.pg.GetSetting(flag); v == "true" {
		return nil
	}
	tx, err := s.m.pg.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`SELECT pg_advisory_xact_lock(7337741011)`); err != nil {
		return err
	}
	var done string
	err = tx.QueryRow(`SELECT value FROM settings WHERE key=$1`, flag).Scan(&done)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if done == "true" {
		return nil
	}

	insertAgent := func(key, name, desc, prompt string) error {
		var id int64
		err := tx.QueryRow(`
INSERT INTO agents(key, name, description, role, builtin, enabled, run_seconds, max_turns)
VALUES ($1, $2, NULLIF($3,''), 'assistant', false, true, 0, 0)
ON CONFLICT (key) DO NOTHING RETURNING id`, key, name, desc).Scan(&id)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if id > 0 {
			var pid int64
			if err = tx.QueryRow(`INSERT INTO agent_prompts(agent_id,version,template_text,note,updated_by)
VALUES ($1,1,$2,'xunjian 内置','system') RETURNING id`, id, prompt).Scan(&pid); err != nil {
				return err
			}
			if _, err = tx.Exec(`UPDATE agents SET current_prompt_id=$1 WHERE id=$2`, pid, id); err != nil {
				return err
			}
		}
		// Bind the xunjian skill (idempotent; user toggles are preserved).
		if _, err = tx.Exec(`
INSERT INTO agent_skill_visibility(agent_id, skill_name, enabled)
SELECT id, 'xunjian', true FROM agents WHERE key=$1
ON CONFLICT (agent_id, skill_name) DO NOTHING`, key); err != nil {
			return err
		}
		return nil
	}

	if err := insertAgent("xunjian", "巡查 xunjian", "xunjian 巡查指挥官（team-lead）：种子链驱动全维度安全研究蜂群", agent.XunjianTeamLeadPrompt); err != nil {
		return err
	}
	for _, ra := range xunjianRoleAgents {
		def, derr := agent.LoadXunjianAgentDef(ra.Role)
		prompt := ""
		if derr == nil {
			prompt = def.Body
		}
		if strings.TrimSpace(prompt) == "" {
			prompt = "你是 xunjian 系统的 " + ra.Role + " agent。"
		}
		if err := insertAgent(ra.Key, ra.Name, ra.Desc, prompt); err != nil {
			return err
		}
	}
	// The built-in pentest agent can also drive xunjian via /xunjian.
	if _, err = tx.Exec(`
INSERT INTO agent_skill_visibility(agent_id, skill_name, enabled)
SELECT id, 'xunjian', true FROM agents WHERE key='pentest'
ON CONFLICT (agent_id, skill_name) DO NOTHING`); err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO settings(key,value) VALUES ($1,'true') ON CONFLICT(key) DO UPDATE SET value='true'`, flag); err != nil {
		return err
	}
	return tx.Commit()
}

var xjForbiddenTLDs = []string{"cn", "hk", "mo", "xn--fiqs8s", "xn--j6w193g", "xn--mix891f"}

func xjTargetHost(target string) string {
	h := strings.TrimSpace(target)
	if strings.Contains(h, "://") {
		if u, err := url.Parse(h); err == nil && u.Hostname() != "" {
			h = u.Hostname()
		}
	}
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(h)), ".")
}

var xjGeoClient = &http.Client{Timeout: 4 * time.Second}

func geoLookupIP(ip string) (country, org string, err error) {
	resp, err := xjGeoClient.Get("https://ipinfo.io/" + url.PathEscape(ip) + "/json")
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("ipinfo status %d", resp.StatusCode)
	}
	var doc struct {
		Country string `json:"country"`
		Org     string `json:"org"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&doc); err != nil {
		return "", "", err
	}
	return strings.ToUpper(strings.TrimSpace(doc.Country)), strings.TrimSpace(doc.Org), nil
}

// xunjianTargetForbidden checks whether a target belongs to the Mainland China
// / Hong Kong / Macau red zone (hard-coded, always enforced). It checks the
// domain suffix, then resolves the host and checks GeoIP/org; a failed lookup
// fails closed.
func (s *Server) xunjianTargetForbidden(target string) (string, bool) {
	host := xjTargetHost(target)
	if host == "" {
		return "", false
	}
	for _, tld := range xjForbiddenTLDs {
		if host == tld || strings.HasSuffix(host, "."+tld) {
			return "中国大陆/香港/澳门资产禁区：域名后缀 ." + tld + " 禁止任何侦查与打击", true
		}
	}
	var ips []net.IP
	if ip := net.ParseIP(host); ip != nil {
		ips = []net.IP{ip}
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host); err == nil {
			for _, a := range addrs {
				ips = append(ips, a.IP)
			}
		}
	}
	if len(ips) == 0 {
		return "", false
	}
	for _, ip := range ips {
		cc, org, err := geoLookupIP(ip.String())
		if err != nil {
			return "GeoIP 校验失败，无法确认目标是否属于中国大陆/香港/澳门禁区（已按 fail-closed 拦截），请稍后重试", true
		}
		if cc == "CN" || cc == "HK" || cc == "MO" {
			return fmt.Sprintf("中国大陆/香港/澳门资产禁区：目标 %s 解析到 %s（%s，%s）", target, ip.String(), cc, org), true
		}
		lo := strings.ToLower(org)
		for _, kw := range []string{"china unicom", "china telecom", "china mobile", "chinatelecom", "cernet", "alibaba-cloud cn", "tencent.cn", "huawei.cn", "baidu.cn"} {
			if strings.Contains(lo, kw) {
				return fmt.Sprintf("中国大陆/香港/澳门资产禁区：目标 %s 解析到 %s（运营商 %s）", target, ip.String(), org), true
			}
		}
	}
	return "", false
}
