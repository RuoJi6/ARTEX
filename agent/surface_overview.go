package agent

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/vulndb"
)

// 阶段 B2：把「攻击面矩阵」和「版本矩阵」每轮注入 graph_overview。
// 方案见 docs/攻击效率优化方案.md §3.3 / §4.1：
//   - planner 不再"想方向"，而是从 surface.gaps_top 里领格子（按 EV 降序、≤8 条）；
//   - 版本信息不再散落在几百条 fact 里，tech_matrix 一眼给出"这个站是 PHP 8.3.12"。
//
// 两块每轮都进 prompt（planner 每轮都是空上下文、必须自带），所以两处都必须有上限：
// gaps_top ≤8、tech_matrix ≤20 行、单行资产 id ≤10。
const (
	surfaceGapsTopCap    = 8    // gaps_top 上限（概览体积硬约束）
	surfaceTechRowCap    = 20   // tech_matrix 行数上限，按 candidates 降序截断
	surfaceTechAssetsCap = 10   // 单行最多展开多少个资产 id（其余只给计数）
	surfaceCellScanCap   = 1000 // 单轮最多扫多少个格子（矩阵可能上千格）
	surfaceDefaultCost   = 3    // est_cost 缺省值
	surfaceMinCost       = 1
	surfaceMaxCost       = 8
)

// Gap 是一条「还没结论、值得优先验证」的攻击面格子。planner 直接从这里领活，
// 不用再自己"想方向"。EV 由代码算（见 surfaceCellEV），不让 LLM 打分——同一格在
// 任何一轮、任何模型下都算出同一个数，调度才是可复现的。
type Gap struct {
	CellID int64   `json:"cell_id"`
	Asset  int64   `json:"asset_id"`
	Entry  string  `json:"entry_point"`
	Class  string  `json:"vuln_class"`
	Auth   string  `json:"auth_state"`
	EV     float64 `json:"ev"`
	Why    string  `json:"why"`
}

// TechRow 是版本矩阵的一行：某产品的某版本出现在哪些资产上、有几个候选漏洞。
// candidates 由 local vulndb 索引给出（阶段 B3 接 surfaceCandidatesFn；B3 之前恒 0）。
type TechRow struct {
	Product    string  `json:"product"`
	Version    string  `json:"version"`
	Layer      string  `json:"layer"`        // runtime|service|webapp|unknown
	Assets     []int64 `json:"assets"`       // 最多 surfaceTechAssetsCap 个 id（升序）
	AssetCount int     `json:"assets_total"` // 命中该产品的资产总数（不受上面截断影响）
	Candidates int     `json:"candidates"`   // 该 product/version 的候选漏洞数
}

// P(success) 取值表（阶段 B2 规格）。按「证据强度」先后取舍，见 surfaceCellProbability。
const (
	surfaceProbVersionHit = 0.7  // 版本命中候选（该资产在 tech_matrix 里有 candidates>0 的产品）
	surfaceProbParamEcho  = 0.5  // 参数已知且有回显
	surfaceProbNeedCreds  = 0.25 // 需先拿凭证
	surfaceProbEnumOnly   = 0.15 // 纯枚举
	surfaceProbWAFBypass  = 0.1  // 需绕 WAF
)

// surfaceImpactByClass 是漏洞类 → 影响分的唯一存放处，实际数据在
// internal/vulndb 的 impactScores：lookup_vuln 的候选排序与攻击面矩阵的 EV 必须用同一
// 张表，否则"库里说高危的先验"和"概览说 EV 高的先验"会互相打脸。
// 闭集里每一类都必须在那边有显式打分（agent 的 TestSurfaceImpactCoversClosedSet
// 与 vulndb 的 TestImpactScoreTable 两侧都守着）。

// surfaceImpact 查影响分；闭集外的历史类别给中间值（不抬高也不埋掉）。
func surfaceImpact(class string) float64 { return vulndb.ImpactScore(class) }

// surfaceIsGapState 报告某种格子状态是否算"还没结论、可以派活"的缺口。
// negative 已验过、exploited 已打穿、blocked 已撞死 —— 都不该再占调度位。
//
// testing 要看有没有**活着的意图**在打它（live）：
//   - live=true  → 不是缺口（别人正在验，重派就是重复劳动）；
//   - live=false → 是缺口（意图死了却没回写结论：这格被晾住了，必须能回收，
//     否则一次失败的派单就把这一格永久锁死）。
func surfaceIsGapState(state string, live bool) bool {
	switch state {
	case db.SurfaceStateUntested, db.SurfaceStateSuspected:
		return true
	case db.SurfaceStateTesting:
		return !live
	}
	return false
}

// surfaceEntryHasParam 报告入口点是否带查询参数（"?" 且至少一个 "="）。
// "参数已知且有回显"里的"有回显"无法离线判定，这里只认"参数已知"这一半。
func surfaceEntryHasParam(entry string) bool {
	q := strings.IndexByte(entry, '?')
	return q >= 0 && strings.Contains(entry[q:], "=")
}

// surfaceHints 是格子 payload 上可由上层补充的可选运营提示。B1 的 payload 契约只
// 规定了四元组+状态+证据+tries；这些是可选的，缺了就按默认值走。
type surfaceHints struct {
	EstCost int  // add_intent 的 est_cost（1..8）
	WAF     bool // 已知要绕 WAF
}

// parseSurfaceHints 从节点 payload 里读可选提示（坏 JSON 一律按默认值，不阻断概览）。
func parseSurfaceHints(n db.Node) surfaceHints {
	var p map[string]any
	if json.Unmarshal(n.Payload, &p) != nil {
		return surfaceHints{}
	}
	h := surfaceHints{}
	if v, ok := p["est_cost"].(float64); ok && v > 0 {
		h.EstCost = int(v)
	}
	if v, ok := p["waf"].(bool); ok {
		h.WAF = v
	}
	return h
}

// surfaceCellCost 取估计请求数（1..8，缺省 3）。
func surfaceCellCost(h surfaceHints) float64 {
	cost := h.EstCost
	if cost <= 0 {
		cost = surfaceDefaultCost
	}
	if cost < surfaceMinCost {
		cost = surfaceMinCost
	}
	if cost > surfaceMaxCost {
		cost = surfaceMaxCost
	}
	return float64(cost)
}

// surfaceCellProbability 按证据强度先后取 P(success)，并给出人话依据（进 Gap.Why）。
// 顺序即优先级：
//  1. 版本命中候选 → 0.7（离线库里就有这个版本的候选漏洞，是当前最强的信号）
//  2. 需先拿凭证 → 0.25（auth_state 非 anon：连门都还没进）
//  3. 需绕 WAF   → 0.1（格子上标了 waf，或此前已被拒）
//  4. 参数已知   → 0.5（入口点带参数，可直接构造验证）
//  5. 其余      → 0.15（纯枚举）
func surfaceCellProbability(cell db.SurfaceCell, h surfaceHints, versionHit bool) (float64, string) {
	switch {
	case versionHit:
		return surfaceProbVersionHit, "版本命中候选"
	case cell.AuthState != db.SurfaceAuthAnon:
		return surfaceProbNeedCreds, "需先拿凭证(" + cell.AuthState + ")"
	case h.WAF || cell.State == db.SurfaceStateBlocked:
		return surfaceProbWAFBypass, "需绕WAF/此前被拒"
	case surfaceEntryHasParam(cell.EntryPoint):
		return surfaceProbParamEcho, "参数已知"
	default:
		return surfaceProbEnumOnly, "纯枚举"
	}
}

// surfaceCellEV = P × Impact / Cost（四舍五入到 2 位，避免浮点尾巴让排序看着随机）。
func surfaceCellEV(p, impact, cost float64) float64 {
	if cost <= 0 {
		cost = surfaceDefaultCost
	}
	return math.Round(p*impact/cost*100) / 100
}

// surfaceGaps 从本任务的格子里挑出缺口，按 EV 降序取前 surfaceGapsTopCap 条。
// liveCells 是"正被活着的意图（open/running/paused）打着的格子 id 集合"，用来把
// testing 分成"在验"与"被晾住"两种（见 surfaceIsGapState）。
// EV 打平时按 cell_id 升序——保证同一态势下每轮顺序稳定（否则 planner 会因为
// "排名抖动"把同一格当成新方向重派）。
func surfaceGaps(cells []db.Node, versionHitAssets map[int64]bool, liveCells map[int64]bool) []Gap {
	gaps := make([]Gap, 0, len(cells))
	for _, n := range cells {
		cell, err := db.ParseSurfaceCell(n)
		if err != nil || !surfaceIsGapState(cell.State, liveCells[n.ID]) {
			continue
		}
		h := parseSurfaceHints(n)
		p, why := surfaceCellProbability(cell, h, versionHitAssets[cell.AssetID])
		ev := surfaceCellEV(p, surfaceImpact(cell.VulnClass), surfaceCellCost(h))
		if cell.State == db.SurfaceStateSuspected {
			why += "；已有迹象待复核"
		}
		if cell.State == db.SurfaceStateTesting {
			why += "；此前派过但没回写结论，可回收"
		}
		if cell.Tries > 1 {
			why += fmt.Sprintf("；已试%d次", cell.Tries)
		}
		gaps = append(gaps, Gap{
			CellID: n.ID,
			Asset:  cell.AssetID,
			Entry:  cell.EntryPoint,
			Class:  cell.VulnClass,
			Auth:   cell.AuthState,
			EV:     ev,
			Why:    why,
		})
	}
	sort.SliceStable(gaps, func(i, j int) bool {
		if gaps[i].EV != gaps[j].EV {
			return gaps[i].EV > gaps[j].EV
		}
		return gaps[i].CellID < gaps[j].CellID
	})
	if len(gaps) > surfaceGapsTopCap {
		gaps = gaps[:surfaceGapsTopCap]
	}
	return gaps
}

// surfaceOverview 组装概览里的 surface 块：总数 + 状态分布 + 按 EV 排好的缺口。
// by_state 固定带齐 6 个状态（缺的补 0）：planner 每轮看到同一套键，"untested 还剩
// 几格"可以直接比，不必猜某个键是不是"没出现过"还是"已经是 0"。
func surfaceOverview(ts *db.ExplorationStore, versionHitAssets, liveCells map[int64]bool) map[string]any {
	byState, total, err := ts.SurfaceStats()
	if err != nil || byState == nil {
		byState = map[string]int{}
	}
	merged := make(map[string]int, len(db.SurfaceStates))
	for _, st := range db.SurfaceStates {
		merged[st] = 0
	}
	for st, c := range byState {
		merged[st] = c
	}
	out := map[string]any{
		"cells_total": total,
		"by_state":    merged,
		"gaps_top":    []Gap{},
	}
	cells, err := ts.ListSurfaceCells("", surfaceCellScanCap)
	if err != nil {
		return out
	}
	out["gaps_top"] = surfaceGaps(cells, versionHitAssets, liveCells)
	return out
}

// liveSurfaceCells 收集"正被活着的意图打着的格子"id（意图 payload 里的 surface_cell_id）。
// open/running/paused 都算活着（paused 可能随时复活）；终态意图不再占位 —— 它没能回写
// 结论的格子会自动回到 gaps_top 里被回收，不会被一次失败的派单永久锁死。
func liveSurfaceCells(intents []*db.Node) map[int64]bool {
	out := map[int64]bool{}
	for _, n := range intents {
		if n == nil || n.Kind != db.KindIntent {
			continue
		}
		switch n.State {
		case "open", "running", "paused":
		default:
			continue
		}
		var p map[string]any
		if json.Unmarshal(n.Payload, &p) != nil {
			continue
		}
		if v, ok := p["surface_cell_id"].(float64); ok && int64(v) > 0 {
			out[int64(v)] = true
		}
	}
	return out
}

// surfaceTechSummaryRe 是版本事实的文本契约（方案 §4.1 的零 schema 版本）：
//
//	tech: php 8.3.12 (X-Powered-By)
//	       └产品┘ └版本┘ └── 证据 ──┘
//
// 一条 fact summary 里可以有多行 tech:（一个响应同时暴露 runtime 和 web server）。
// 逐行锚定（^ + m）是为了不把正文里恰好的 "tech: ..." 误当契约。
var surfaceTechSummaryRe = regexp.MustCompile(`(?mi)^\s*tech:\s*(\S.*?)\s+([0-9][0-9A-Za-z._+\-]*)\s*\(([^)]*)\)`)

// surfaceTechLooseRe 是"没按契约写"时的兜底：只认一批**固定产品名**紧跟版本号，
// 例如 "PHP 8.3.12"、"Apache/2.4.62"、"nginx 1.18.0"。
//
// 为什么需要它：验收实测里 worker 把版本写进了意图 summary（"经 /phpinfo.php 确认
// PHP 8.3.12"），却没落成 `tech:` 契约事实 —— 于是 tech_matrix 是空的，版本路实际
// 靠模型自觉在跑。这里用闭集产品名把版本捞出来，不依赖模型遵守格式。
//
// 闭集（而不是任意 "词 + 数字"）是为了避免把正文里的 "第 3 页 / 2 条记录" 当成版本。
var surfaceTechLooseRe = regexp.MustCompile(`(?i)\b(php|apache httpd|apache|httpd|nginx|openresty|mysql|mariadb|postgres|postgresql|redis|mongodb|tomcat|jetty|node\.?js|express|thinkphp|laravel|spring|struts|shiro|fastjson|log4j2?|nacos|phpmyadmin|wordpress|drupal|jenkins|gitlab|iis)\b[ \t]*[/v]?[ \t]?([0-9]+\.[0-9]+(?:\.[0-9]+)*)`)

// surfaceTechLooseEvidence 是兜底命中时的证据说明：注明来源是文本推断，不是响应头直读。
const surfaceTechLooseEvidence = "文本推断"

// surfaceTechMatch 是从一条 fact summary 里抽到的一个版本事实。
type surfaceTechMatch struct {
	product  string
	version  string
	evidence string
}

// surfaceTechLayerEvidence 按证据（响应头/报错页来源）判层次。
var surfaceTechLayerEvidence = []struct {
	needle string
	layer  string
}{
	{"powered-by", "runtime"},
	{"x-aspnet", "runtime"},
	{"x-generator", "runtime"},
	{"set-cookie", "runtime"},
	{"server", "service"},
	{"x-served-by", "service"},
	{"x-cache", "service"},
	{"x-cdn", "service"},
	{"via", "service"},
	{"generator", "webapp"},
}

// surfaceTechLayerProduct 按产品名的常见归属兜底（证据判不出来时才用）。
var surfaceTechLayerProduct = map[string]string{
	"php": "runtime", "python": "runtime", "java": "runtime", "node": "runtime",
	"nodejs": "runtime", "ruby": "runtime", "asp.net": "runtime", "dotnet": "runtime",
	"openssl": "runtime", "go": "runtime",
	"nginx": "service", "openresty": "service", "apache": "service", "httpd": "service",
	"iis": "service", "lighttpd": "service", "caddy": "service", "tomcat": "service",
	"jetty": "service", "weblogic": "service", "wildfly": "service", "jboss": "service",
	"thinkphp": "webapp", "laravel": "webapp", "spring": "webapp", "struts": "webapp",
	"wordpress": "webapp", "drupal": "webapp", "joomla": "webapp", "discuz": "webapp",
	"shiro": "webapp", "fastjson": "webapp", "log4j": "webapp", "jackson": "webapp",
	"activemq": "webapp", "jenkins": "webapp", "gitlab": "webapp", "phpmyadmin": "webapp",
}

// techLayer 判产品落在栈的哪一层。先按产品名（更确定），再按证据来源；都判不出来
// 就给 unknown —— 猜错层比说不知道更糟，planner 会据此排错优先级。
func techLayer(product, evidence string) string {
	if l, ok := surfaceTechLayerProduct[product]; ok {
		return l
	}
	ev := strings.ToLower(evidence)
	for _, m := range surfaceTechLayerEvidence {
		if strings.Contains(ev, m.needle) {
			return m.layer
		}
	}
	return "unknown"
}

// surfaceCandidatesFn 是 B3 的挂载点：现在指向内嵌的 offline vulndb 索引。
// candidate 时给出命中条数（= 版本型候选漏洞数），其它 coverage_note（含
// product_not_indexed / branch_not_indexed）一律算 0 —— 没结论不能当成有候选。
var surfaceCandidatesFn = func(product, version string) int {
	res, err := vulndb.Lookup(product, version)
	if err != nil || res.CoverageNote != vulndb.CoverageCandidate {
		return 0
	}
	return res.MatchedTotal
}

// surfaceTechMatrix 从本任务的 fact summary 里抽出产品/版本，按 (product,version)
// 聚合成矩阵行；同时返回「哪些资产上有版本命中候选」——这是 EV 里 P=0.7 的依据。
// 资产归属走 fact 的锚边（exploration_anchors），与概览其它部分的血缘口径一致。
func surfaceTechMatrix(ts *db.ExplorationStore, factNodes, intentNodes []*db.Node) ([]TechRow, map[int64]bool) {
	matches := map[int64][]surfaceTechMatch{}
	seen := map[int64]map[string]bool{}
	var nodeIDs []int64

	add := func(id int64, product, version, evidence string) {
		product = strings.ToLower(strings.TrimSpace(product))
		version = strings.TrimSpace(version)
		if product == "" || version == "" {
			return
		}
		if seen[id] == nil {
			seen[id] = map[string]bool{}
		}
		key := product + "@" + version
		if seen[id][key] {
			return
		}
		seen[id][key] = true
		if len(matches[id]) == 0 {
			nodeIDs = append(nodeIDs, id)
		}
		matches[id] = append(matches[id], surfaceTechMatch{
			product:  product,
			version:  version,
			evidence: evidence,
		})
	}

	// scan 在一条文本上抽版本：strict=true 先走 `tech:` 契约（证据取括号内容），
	// 再走闭集兜底（证据标"文本推断"）。两者都跑，因为同一条文本可能既有契约行、
	// 又在正文里提到别的产品。
	scan := func(id int64, text string) {
		if text == "" {
			return
		}
		for _, m := range surfaceTechSummaryRe.FindAllStringSubmatch(text, -1) {
			add(id, m[1], m[2], strings.TrimSpace(m[3]))
		}
		for _, m := range surfaceTechLooseRe.FindAllStringSubmatch(text, -1) {
			add(id, m[1], m[2], surfaceTechLooseEvidence)
		}
	}

	textOf := func(n *db.Node, keys ...string) []string {
		out := make([]string, 0, len(keys))
		var p map[string]any
		if json.Unmarshal(n.Payload, &p) != nil {
			return out
		}
		for _, k := range keys {
			if v, ok := p[k].(string); ok && v != "" {
				out = append(out, v)
			}
		}
		return out
	}

	// fact：summary 与 detail 都扫（证据常写在 detail 里）
	for _, n := range factNodes {
		if n == nil || len(n.Payload) == 0 {
			continue
		}
		for _, text := range textOf(n, "summary", "detail") {
			scan(n.ID, text)
		}
	}
	// intent：planner 派单时就会把版本写进 summary，这是最早可用的信号
	for _, n := range intentNodes {
		if n == nil || len(n.Payload) == 0 {
			continue
		}
		for _, text := range textOf(n, "summary") {
			scan(n.ID, text)
		}
	}
	rows := []TechRow{}
	if len(nodeIDs) == 0 {
		return rows, map[int64]bool{}
	}
	nodeAssets := map[int64][]int64{}
	if ts != nil { // ts==nil 只出现在纯函数单测里（不查锚边，矩阵仍可用，只是没有资产列）
		if got, err := ts.NodeAssets(nodeIDs); err == nil && got != nil {
			nodeAssets = got
		}
	}

	type agg struct {
		product, version, layer string
		assets                  map[int64]bool
	}
	bucket := map[string]*agg{}
	var order []string
	for nid, ms := range matches {
		for _, m := range ms {
			key := m.product + "@" + m.version
			a := bucket[key]
			if a == nil {
				a = &agg{
					product: m.product,
					version: m.version,
					layer:   techLayer(m.product, m.evidence),
					assets:  map[int64]bool{},
				}
				bucket[key] = a
				order = append(order, key)
			}
			for _, assetID := range nodeAssets[nid] {
				a.assets[assetID] = true
			}
		}
	}

	hitAssets := map[int64]bool{}
	for _, key := range order {
		a := bucket[key]
		ids := make([]int64, 0, len(a.assets))
		for id := range a.assets {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		row := TechRow{
			Product:    a.product,
			Version:    a.version,
			Layer:      a.layer,
			AssetCount: len(ids),
			Candidates: surfaceCandidatesFn(a.product, a.version),
		}
		if len(ids) > surfaceTechAssetsCap {
			ids = ids[:surfaceTechAssetsCap]
		}
		row.Assets = ids
		if row.Assets == nil {
			row.Assets = []int64{}
		}
		if row.Candidates > 0 {
			for id := range a.assets {
				hitAssets[id] = true
			}
		}
		rows = append(rows, row)
	}
	// candidates 多的先看（B3 落地后这一维才有内容）；同数按产品名、版本号降序，
	// 保证每轮顺序稳定、便于 planner 对比。
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Candidates != rows[j].Candidates {
			return rows[i].Candidates > rows[j].Candidates
		}
		if rows[i].Product != rows[j].Product {
			return rows[i].Product < rows[j].Product
		}
		return rows[i].Version > rows[j].Version
	})
	if len(rows) > surfaceTechRowCap {
		rows = rows[:surfaceTechRowCap]
	}
	return rows, hitAssets
}
