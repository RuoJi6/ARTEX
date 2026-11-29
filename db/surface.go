package db

import (
	"encoding/json"
	"fmt"
	"strings"
)

// 攻击面矩阵（阶段 B1）：把"扫到 399 条事实、0 个漏洞"的盲探换成"按格子定向验证"。
// 一格 = (资产, 入口点, 漏洞类, 鉴权态) 四元组 + 它当前的状态/证据/尝试次数，落在
// exploration_nodes 里（kind='surface'），这样自动获得血缘（exploration_anchors）、
// 概览聚合与冷图折叠的既有能力，且不新增表。
//
// 唯一键在库上是分部唯一索引 uq_expnodes_surface_key（见 schema.sql），
// UpsertSurfaceCell 依赖它做 ON CONFLICT 冲突推断：同一格被并发登记只会有一行。
//
// VulnClass 必须是闭集：矩阵要可穷举，自由文本会让"这格验过没"永远答不干净。

// SurfaceCell 是一个攻击面格子的 payload（kind='surface' 的 exploration_nodes.payload）。
//
// 前 7 个字段是 B1 定下的核心契约（同时决定唯一键）；EstCost / WAF 是可选的运营提示：
// 由 add_intent 的假设卡写入、由概览侧读出来算 EV 的 Cost 与 P（见 agent/surface_overview.go）。
// 它们**不参与唯一键**，缺了就按默认值走。
type SurfaceCell struct {
	AssetID    int64  `json:"asset_id"`
	EntryPoint string `json:"entry_point"` // 规范化: "GET /api/user/info?id="
	VulnClass  string `json:"vuln_class"`  // 闭集，见 SurfaceVulnClasses
	AuthState  string `json:"auth_state"`  // anon | user | admin
	State      string `json:"state"`       // untested|testing|negative|suspected|exploited|blocked
	EvidenceID int64  `json:"evidence_node_id"`
	Tries      int    `json:"tries"`
	EstCost    int    `json:"est_cost,omitempty"` // 估计请求数 1..8（EV 的 Cost）
	WAF        bool   `json:"waf,omitempty"`      // 已知要绕 WAF（EV 的 P=0.1 依据）
}

// 格子状态闭集。untested=还没人碰；testing=有 worker 在打；negative=验过不成立；
// suspected=有迹象但没定论；exploited=已证实可利用；blocked=走不通(被 WAF/无权限/环境)。
const (
	SurfaceStateUntested  = "untested"
	SurfaceStateTesting   = "testing"
	SurfaceStateNegative  = "negative"
	SurfaceStateSuspected = "suspected"
	SurfaceStateExploited = "exploited"
	SurfaceStateBlocked   = "blocked"
)

// SurfaceStates 是全部合法状态（顺序用于校验报错文案）。
var SurfaceStates = []string{
	SurfaceStateUntested, SurfaceStateTesting, SurfaceStateNegative,
	SurfaceStateSuspected, SurfaceStateExploited, SurfaceStateBlocked,
}

// 鉴权态闭集。anon=未登录可达；user=普通用户态；admin=管理员态。
const (
	SurfaceAuthAnon  = "anon"
	SurfaceAuthUser  = "user"
	SurfaceAuthAdmin = "admin"
)

// SurfaceAuthStates 是全部合法鉴权态。
var SurfaceAuthStates = []string{SurfaceAuthAnon, SurfaceAuthUser, SurfaceAuthAdmin}

// SurfaceVulnClasses 是漏洞类闭集（顺序即矩阵的列顺序）。新增类别只能往这里加，
// 别在调用方传自由文本——否则矩阵不再可穷举。
var SurfaceVulnClasses = []string{
	"sqli", "nosql", "ssti", "xxe", "ssrf", "rce_cmd", "deser", "upload",
	"lfi_traversal", "xss", "csrf", "idor", "auth_bypass", "jwt", "misconfig",
	"leak_file", "leak_backup", "creds_exposure", "weak_pwd", "privesc_local",
	"container_escape", "smuggling",
}

// httpMethods 用于入口点规范化时把方法统一成大写。
var httpMethods = map[string]bool{
	"GET": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true,
	"HEAD": true, "OPTIONS": true, "TRACE": true, "CONNECT": true,
}

// NormalizeSurfaceEntryPoint 规范化入口点：压缩空白、去掉首尾空格，首段若是 HTTP
// 方法则统一大写（"get /api/x?id=" → "GET /api/x?id="）。没有方法前缀时原样保留
// （只有路径也允许登记）。
func NormalizeSurfaceEntryPoint(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return ""
	}
	method, rest, found := strings.Cut(s, " ")
	if !found {
		return s
	}
	if upper := strings.ToUpper(method); httpMethods[upper] {
		return upper + " " + rest
	}
	return s
}

// ValidSurfaceVulnClass 报告 s 是否在漏洞类闭集内。
func ValidSurfaceVulnClass(s string) bool {
	for _, c := range SurfaceVulnClasses {
		if c == s {
			return true
		}
	}
	return false
}

// ValidSurfaceState 报告 s 是否是合法格子状态。
func ValidSurfaceState(s string) bool {
	for _, c := range SurfaceStates {
		if c == s {
			return true
		}
	}
	return false
}

// ValidSurfaceAuthState 报告 s 是否是合法鉴权态。
func ValidSurfaceAuthState(s string) bool {
	for _, c := range SurfaceAuthStates {
		if c == s {
			return true
		}
	}
	return false
}

// NormalizeSurfaceAuthState 归一鉴权态：空值默认 anon（未登录可达是绝大多数格子的
// 起点），大小写不敏感。
func NormalizeSurfaceAuthState(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return SurfaceAuthAnon
	}
	return s
}

// normalize 校验并补默认值。返回可读错误，让调用方（planner/worker 工具）能直接
// 回填重试，而不是把非法格子写进矩阵。
func (c *SurfaceCell) normalize() error {
	c.EntryPoint = NormalizeSurfaceEntryPoint(c.EntryPoint)
	if c.EntryPoint == "" {
		return fmt.Errorf("surface 格子缺少 entry_point（形如 \"GET /api/user/info?id=\"）")
	}
	c.VulnClass = strings.ToLower(strings.TrimSpace(c.VulnClass))
	if c.VulnClass == "" {
		return fmt.Errorf("surface 格子缺少 vuln_class（闭集：%s）", strings.Join(SurfaceVulnClasses, ", "))
	}
	if !ValidSurfaceVulnClass(c.VulnClass) {
		return fmt.Errorf("未知的 vuln_class %q（闭集：%s）", c.VulnClass, strings.Join(SurfaceVulnClasses, ", "))
	}
	c.AuthState = NormalizeSurfaceAuthState(c.AuthState)
	if !ValidSurfaceAuthState(c.AuthState) {
		return fmt.Errorf("未知的 auth_state %q（闭集：%s）", c.AuthState, strings.Join(SurfaceAuthStates, ", "))
	}
	c.State = strings.ToLower(strings.TrimSpace(c.State))
	if c.State == "" {
		c.State = SurfaceStateUntested
	}
	if !ValidSurfaceState(c.State) {
		return fmt.Errorf("未知的格子 state %q（闭集：%s）", c.State, strings.Join(SurfaceStates, ", "))
	}
	if c.Tries < 0 {
		c.Tries = 0
	}
	if c.EvidenceID < 0 {
		c.EvidenceID = 0
	}
	if c.EstCost < 0 {
		c.EstCost = 0
	}
	if c.EstCost > 8 {
		c.EstCost = 8
	}
	return nil
}

// Summary 是给人看的一行摘要，同时写进 payload.summary（前端/概览读这个字段）。
func (c SurfaceCell) Summary() string {
	return fmt.Sprintf("%s · %s · %s", c.EntryPoint, c.VulnClass, c.AuthState)
}

// payloadJSON 把格子序列化成节点 payload（jsonb 安全，见 jsonbClean）。
func (c SurfaceCell) payloadJSON() []byte {
	p := map[string]any{
		"asset_id":         c.AssetID,
		"entry_point":      c.EntryPoint,
		"vuln_class":       c.VulnClass,
		"auth_state":       c.AuthState,
		"state":            c.State,
		"evidence_node_id": c.EvidenceID,
		"tries":            c.Tries,
		"summary":          c.Summary(),
	}
	// 可选运营提示只在有值时写，避免每格都带一堆零值噪声。
	if c.EstCost > 0 {
		p["est_cost"] = c.EstCost
	}
	if c.WAF {
		p["waf"] = true
	}
	raw, _ := json.Marshal(p)
	return jsonbClean(raw)
}

// ParseSurfaceCell 从一个 kind='surface' 节点还原格子。节点行的 state 是权威值
// （库上看得到、可被 SetNodeState/verdict 回写），payload.state 只是镜像，读的时候
// 以行上的为准。缺失字段按阶段 A 的历史数据容忍（不报错，落默认值）。
func ParseSurfaceCell(n Node) (SurfaceCell, error) {
	var c SurfaceCell
	if len(n.Payload) > 0 {
		if err := json.Unmarshal(n.Payload, &c); err != nil {
			return c, fmt.Errorf("surface 节点 #%d payload 解析失败: %w", n.ID, err)
		}
	}
	if n.State != "" {
		c.State = n.State
	}
	if c.State == "" {
		c.State = SurfaceStateUntested
	}
	if c.AuthState == "" {
		c.AuthState = SurfaceAuthAnon
	}
	return c, nil
}

// surfaceUpsertSQL 按唯一键 upsert 一格：冲突时 tries 自增、evidence 只在本次带了
// 非零值时覆盖，state 只在本次显式给了值时覆盖（$5=stateProvided）。
// payload.state 与行上 state 同步，避免两个来源互相打脸。
const surfaceUpsertSQL = `
INSERT INTO exploration_nodes (exploration_id, kind, payload, priority, state, origin)
VALUES ($1, 'surface', $2::jsonb, 0, $3, $4)
ON CONFLICT (exploration_id,
             (payload->>'asset_id'),
             (payload->>'entry_point'),
             (payload->>'vuln_class'),
             (payload->>'auth_state')) WHERE kind = 'surface'
DO UPDATE SET
    payload = (EXCLUDED.payload || jsonb_build_object(
                   'tries', COALESCE((exploration_nodes.payload->>'tries')::int, 0) + 1,
                   'evidence_node_id',
                   CASE WHEN COALESCE((EXCLUDED.payload->>'evidence_node_id')::bigint, 0) > 0
                        THEN (EXCLUDED.payload->>'evidence_node_id')::bigint
                        ELSE COALESCE((exploration_nodes.payload->>'evidence_node_id')::bigint, 0)
                   END))
              || jsonb_build_object('state', CASE WHEN $5 THEN EXCLUDED.state ELSE exploration_nodes.state END),
    state = CASE WHEN $5 THEN EXCLUDED.state ELSE exploration_nodes.state END,
    content_version = exploration_nodes.content_version + 1
RETURNING id`

// SurfaceCellStateProvided 报告一次 upsert 是否带上了显式状态意图。空 state 表示
// "只登记这格，别动它已有的结论"——否则一个只想加一次尝试的调用会把 'negative'
// 悄悄重置成 'untested'。
func SurfaceCellStateProvided(cell SurfaceCell) bool {
	return strings.TrimSpace(cell.State) != ""
}

// UpsertSurfaceCell 按唯一键 (exploration_id, asset_id, entry_point, vuln_class,
// auth_state) 写入/更新一格，返回节点 id。首次写入 tries=1，之后每 upsert 一次
// tries 自增 1（同一格永远只有一行）。asset_id>0 时同时登记一条到资产的锚边，
// 让这格继承血缘。
func (d *DB) UpsertSurfaceCell(expID int64, cell SurfaceCell) (int64, error) {
	if expID <= 0 {
		return 0, fmt.Errorf("surface 格子需要 exploration_id")
	}
	stateProvided := SurfaceCellStateProvided(cell)
	if err := cell.normalize(); err != nil {
		return 0, err
	}
	if !stateProvided {
		// 插入路径需要一个合法 state；冲突路径由 $5 挡住，不会覆盖既有结论。
		cell.State = SurfaceStateUntested
	}
	if cell.Tries <= 0 {
		cell.Tries = 1
	}
	var id int64
	err := d.QueryRow(surfaceUpsertSQL, expID, string(cell.payloadJSON()), cell.State, "worker", stateProvided).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("upsert surface 格子: %w", err)
	}
	if cell.AssetID > 0 {
		// 资产不存在时 EXISTS 过滤成 0 行，不会撞 FK；锚边本身允许重复（ON CONFLICT）。
		if _, err := d.Exec(`INSERT INTO exploration_anchors(node_id, asset_id)
SELECT $1, a.id FROM assets a WHERE a.id=$2
ON CONFLICT DO NOTHING`, id, cell.AssetID); err != nil {
			return id, fmt.Errorf("surface 格子锚定资产: %w", err)
		}
	}
	return id, nil
}

// ListSurfaceCells 列出本任务的格子（新近更新在前）。state 为空表示不过滤；limit
// <=0 → 200，上限 1000（矩阵可能上千格，概览侧只取需要的）。
func (d *DB) ListSurfaceCells(expID int64, state string, limit int) ([]Node, error) {
	if limit <= 0 {
		limit = 200
	}
	if limit > 1000 {
		limit = 1000
	}
	args := []any{expID}
	where := `exploration_id=$1 AND kind='surface'`
	if s := strings.TrimSpace(state); s != "" {
		args = append(args, s)
		where += fmt.Sprintf(` AND state=$%d`, len(args))
	}
	args = append(args, limit)
	rows, err := d.Query(`SELECT `+nodeCols+` FROM exploration_nodes WHERE `+where+
		fmt.Sprintf(` ORDER BY updated_at DESC, id DESC LIMIT $%d`, len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ptrs, err := scanNodes(rows)
	if err != nil {
		return nil, err
	}
	out := make([]Node, 0, len(ptrs))
	for _, n := range ptrs {
		out = append(out, *n)
	}
	return out, nil
}

// SurfaceStats 按状态汇总本任务的格子数（概览注入用）。byState 只含出现过的状态，
// total 是全部格子数。
func (d *DB) SurfaceStats(expID int64) (byState map[string]int, total int, err error) {
	rows, err := d.Query(`SELECT state, count(*) FROM exploration_nodes
WHERE exploration_id=$1 AND kind='surface' GROUP BY state`, expID)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	byState = map[string]int{}
	for rows.Next() {
		var st string
		var c int
		if err := rows.Scan(&st, &c); err != nil {
			return nil, 0, err
		}
		byState[st] = c
		total += c
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return byState, total, nil
}

// ApplySurfaceVerdict 由代码（不是 LLM）回写一格的状态：state 换成 verdict 映射后
// 的值、tries 自增 1、evidenceID>0 时覆盖证据节点、payload.state 同步。
// 只命中本任务的 kind='surface' 行，返回是否真的改到一行（false = 格子不存在）。
func (d *DB) ApplySurfaceVerdict(expID, cellID int64, state string, evidenceID int64) (bool, error) {
	state = strings.ToLower(strings.TrimSpace(state))
	if !ValidSurfaceState(state) {
		return false, fmt.Errorf("未知的格子 state %q（闭集：%s）", state, strings.Join(SurfaceStates, ", "))
	}
	res, err := d.Exec(`UPDATE exploration_nodes SET
    state = $3::text,
    payload = payload
        || jsonb_build_object('state', $3::text)
        || jsonb_build_object('tries', COALESCE((payload->>'tries')::int, 0) + 1)
        || CASE WHEN $4::bigint > 0 THEN jsonb_build_object('evidence_node_id', $4::bigint) ELSE '{}'::jsonb END,
    content_version = content_version + 1
WHERE id=$2 AND exploration_id=$1 AND kind='surface'`, expID, cellID, state, evidenceID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// --- ExplorationStore 绑定包装 ---
//
// 工具层（agent.ToolSet）手里只有 *ExplorationStore，没有 *DB；下面四个包装让它
// 不必再穿透到 DB 句柄，写法与 findings.go / digest.go 的 store 方法保持一致。

// UpsertSurfaceCell 是本任务的一格 upsert（见 DB.UpsertSurfaceCell）。
func (s *ExplorationStore) UpsertSurfaceCell(cell SurfaceCell) (int64, error) {
	return s.db.UpsertSurfaceCell(s.expID, cell)
}

// ListSurfaceCells 列出本任务的格子（state 空 = 不过滤）。
func (s *ExplorationStore) ListSurfaceCells(state string, limit int) ([]Node, error) {
	return s.db.ListSurfaceCells(s.expID, state, limit)
}

// SurfaceStats 汇总本任务格子的状态分布。
func (s *ExplorationStore) SurfaceStats() (map[string]int, int, error) {
	return s.db.SurfaceStats(s.expID)
}

// ApplySurfaceVerdict 回写本任务某一格的状态（evidenceID>0 时同时记证据节点）。
func (s *ExplorationStore) ApplySurfaceVerdict(cellID int64, state string, evidenceID int64) (bool, error) {
	return s.db.ApplySurfaceVerdict(s.expID, cellID, state, evidenceID)
}
