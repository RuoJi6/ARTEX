package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/vulndb"
)

// surfaceCellNode 造一个 kind='surface' 的节点（供纯函数测试用，不落库）。
func surfaceCellNode(id, asset int64, entry, class, auth, state string, tries int) db.Node {
	raw, _ := json.Marshal(map[string]any{
		"asset_id":         asset,
		"entry_point":      entry,
		"vuln_class":       class,
		"auth_state":       auth,
		"state":            state,
		"evidence_node_id": 0,
		"tries":            tries,
	})
	return db.Node{ID: id, Kind: db.KindSurface, Payload: raw, State: state}
}

// surfaceFactNode 造一个带 summary 的 fact 节点。
func surfaceFactNode(id int64, summary string) db.Node {
	raw, _ := json.Marshal(map[string]any{"summary": summary})
	return db.Node{ID: id, Kind: db.KindFact, Payload: raw, State: "confirmed"}
}

// TestSurfaceImpactCoversClosedSet 守住"闭集里每一类都有影响分"：漏一类就会退化成
// 兜底值，EV 排序会随类别悄悄失真，而且这类漏洞永远排不到前面。
// 打分表本体在 internal/vulndb（lookup_vuln 的候选排序共用同一张表），这里验的是
// "闭集 → 表"的覆盖关系与几个规格档位。
func TestSurfaceImpactCoversClosedSet(t *testing.T) {
	for _, c := range db.SurfaceVulnClasses {
		if _, ok := vulndb.ScoredClass(c); !ok {
			t.Fatalf("漏洞类 %q 没有影响分（EV 会退化成兜底值）", c)
		}
	}
	// 规格里的档位抽查
	for class, want := range map[string]float64{
		"rce_cmd": 1.0, "privesc_local": 1.0, "leak_file": 1.0,
		"sqli": 0.9, "ssrf": 0.9, "deser": 0.9,
		"lfi_traversal": 0.8,
		"idor":          0.7, "auth_bypass": 0.7,
		"misconfig": 0.4,
	} {
		if got := surfaceImpact(class); got != want {
			t.Fatalf("surfaceImpact(%q)=%v want %v", class, got, want)
		}
	}
	if got := surfaceImpact("not_a_class"); got != 0.5 {
		t.Fatalf("闭集外应给 0.5, got %v", got)
	}
}

// TestSurfaceCellEVRanking 覆盖 EV 计算与排序：P×Impact/Cost，降序，打平按 id 升序。
func TestSurfaceCellEVRanking(t *testing.T) {
	cells := []db.Node{
		// 需凭证的 xss：0.25 × 0.4 / 3 = 0.03
		surfaceCellNode(2, 7, "GET /", "xss", db.SurfaceAuthUser, db.SurfaceStateUntested, 1),
		// 参数已知的 sqli：0.5 × 0.9 / 3 = 0.15
		surfaceCellNode(1, 7, "GET /api/user?id=", "sqli", db.SurfaceAuthAnon, db.SurfaceStateUntested, 1),
		// 纯枚举的 rce 类（无参数）：0.15 × 1.0 / 3 = 0.05
		surfaceCellNode(3, 7, "GET /admin/upload", "rce_cmd", db.SurfaceAuthAnon, db.SurfaceStateUntested, 1),
	}
	gaps := surfaceGaps(cells, nil, nil)
	if len(gaps) != 3 {
		t.Fatalf("want 3 条 gap, got %d", len(gaps))
	}
	wantOrder := []int64{1, 3, 2}
	wantEV := []float64{0.15, 0.05, 0.03}
	for i := range wantOrder {
		if gaps[i].CellID != wantOrder[i] {
			t.Fatalf("第 %d 条应是 cell %d, got %d (gaps=%+v)", i, wantOrder[i], gaps[i].CellID, gaps)
		}
		if gaps[i].EV != wantEV[i] {
			t.Fatalf("cell %d EV want %v, got %v", wantOrder[i], wantEV[i], gaps[i].EV)
		}
	}
	if gaps[0].Why != "参数已知" {
		t.Fatalf("why 应说明依据, got %q", gaps[0].Why)
	}
	if gaps[2].Why != "需先拿凭证(user)" {
		t.Fatalf("why 应说明需凭证, got %q", gaps[2].Why)
	}

	// EV 打平 → cell_id 升序（顺序稳定，planner 不会把同一格当新方向重派）
	tie := surfaceGaps([]db.Node{
		surfaceCellNode(20, 9, "GET /a", "xss", db.SurfaceAuthAnon, db.SurfaceStateUntested, 1),
		surfaceCellNode(10, 9, "GET /b", "xss", db.SurfaceAuthAnon, db.SurfaceStateUntested, 1),
	}, nil, nil)
	if len(tie) != 2 || tie[0].CellID != 10 || tie[1].CellID != 20 {
		t.Fatalf("EV 打平应按 id 升序: %+v", tie)
	}
}

// TestSurfaceGapsFilterAndCap：只有 untested/testing/suspected 算缺口，且最多 8 条。
func TestSurfaceGapsFilterAndCap(t *testing.T) {
	cells := []db.Node{
		surfaceCellNode(1, 1, "GET /a?id=", "sqli", db.SurfaceAuthAnon, db.SurfaceStateUntested, 1),
		surfaceCellNode(2, 1, "GET /b?id=", "sqli", db.SurfaceAuthAnon, db.SurfaceStateTesting, 1),
		surfaceCellNode(3, 1, "GET /c?id=", "sqli", db.SurfaceAuthAnon, db.SurfaceStateSuspected, 1),
		// 以下三种都已了结，不该再占调度位
		surfaceCellNode(4, 1, "GET /d?id=", "sqli", db.SurfaceAuthAnon, db.SurfaceStateNegative, 1),
		surfaceCellNode(5, 1, "GET /e?id=", "sqli", db.SurfaceAuthAnon, db.SurfaceStateExploited, 1),
		surfaceCellNode(6, 1, "GET /f?id=", "sqli", db.SurfaceAuthAnon, db.SurfaceStateBlocked, 1),
	}
	gaps := surfaceGaps(cells, nil, nil)
	if len(gaps) != 3 {
		t.Fatalf("want 3 条（untested/testing/suspected）, got %d: %+v", len(gaps), gaps)
	}
	for _, g := range gaps {
		if g.CellID == 4 || g.CellID == 5 || g.CellID == 6 {
			t.Fatalf("已了结的格子不该进 gaps_top: %+v", g)
		}
	}

	// testing 要看有没有活着的意图在打它：有 → 不抢（别人正在验）；没有 → 回收。
	liveGaps := surfaceGaps(cells, nil, map[int64]bool{2: true})
	if len(liveGaps) != 2 {
		t.Fatalf("正在验的格子应从 gaps 里剔除, got %d: %+v", len(liveGaps), liveGaps)
	}
	for _, g := range liveGaps {
		if g.CellID == 2 {
			t.Fatalf("有活意图在打的格子不该出现在 gaps_top: %+v", g)
		}
	}

	// 12 个格子 → 只留 8 条，且是 EV 最高的 8 条
	many := make([]db.Node, 0, 12)
	for i := 0; i < 12; i++ {
		class := "xss" // 0.15 × 0.4 / 3 = 0.02
		if i == 11 {
			class = "rce_cmd" // 0.15 × 1.0 / 3 = 0.05，应排第一
		}
		many = append(many, surfaceCellNode(int64(100+i), 1, fmt.Sprintf("GET /p%d", i), class, db.SurfaceAuthAnon, db.SurfaceStateUntested, 1))
	}
	capped := surfaceGaps(many, nil, nil)
	if len(capped) != surfaceGapsTopCap {
		t.Fatalf("gaps_top 上限应为 %d, got %d", surfaceGapsTopCap, len(capped))
	}
	if capped[0].CellID != 111 {
		t.Fatalf("EV 最高的应排第一, got %+v", capped[0])
	}
}

// TestSurfaceCellProbabilityPrecedence 覆盖 P 的取舍顺序（版本命中 > 需凭证 > WAF > 参数 > 枚举）。
func TestSurfaceCellProbabilityPrecedence(t *testing.T) {
	anonParam := db.SurfaceCell{EntryPoint: "GET /x?id=1", AuthState: db.SurfaceAuthAnon}
	cases := []struct {
		name       string
		cell       db.SurfaceCell
		hints      surfaceHints
		versionHit bool
		wantP      float64
		wantWhy    string
	}{
		{"版本命中压过一切", anonParam, surfaceHints{}, true, surfaceProbVersionHit, "版本命中候选"},
		{"需凭证压过参数", db.SurfaceCell{EntryPoint: "GET /x?id=1", AuthState: db.SurfaceAuthAdmin}, surfaceHints{}, false, surfaceProbNeedCreds, "需先拿凭证(admin)"},
		{"WAF压过参数", anonParam, surfaceHints{WAF: true}, false, surfaceProbWAFBypass, "需绕WAF/此前被拒"},
		{"参数已知", anonParam, surfaceHints{}, false, surfaceProbParamEcho, "参数已知"},
		{"纯枚举", db.SurfaceCell{EntryPoint: "GET /admin", AuthState: db.SurfaceAuthAnon}, surfaceHints{}, false, surfaceProbEnumOnly, "纯枚举"},
	}
	for _, c := range cases {
		p, why := surfaceCellProbability(c.cell, c.hints, c.versionHit)
		if p != c.wantP || why != c.wantWhy {
			t.Fatalf("%s: got (%v,%q) want (%v,%q)", c.name, p, why, c.wantP, c.wantWhy)
		}
	}
	// 成本随 est_cost 走，越界夹到 1..8，缺省 3
	for _, c := range []struct {
		hints surfaceHints
		want  float64
	}{{surfaceHints{}, 3}, {surfaceHints{EstCost: 5}, 5}, {surfaceHints{EstCost: 99}, 8}, {surfaceHints{EstCost: -2}, 3}} {
		if got := surfaceCellCost(c.hints); got != c.want {
			t.Fatalf("cost(%+v)=%v want %v", c.hints, got, c.want)
		}
	}
}

// TestSurfaceTechMatrixParsing 覆盖 tech: 契约的抽取/聚合/分层（不查库，ts=nil）。
func TestSurfaceTechMatrixParsing(t *testing.T) {
	facts := []*db.Node{
		{ID: 1, Payload: json.RawMessage(`{"summary":"tech: PHP 8.3.12 (X-Powered-By)"}`)},
		{ID: 2, Payload: json.RawMessage(`{"summary":"tech: nginx 1.18.0 (404 页脚)"}`)},
		{ID: 3, Payload: json.RawMessage(`{"summary":"首页 200，无版本线索"}`)},
		// 一条 fact 里多行 tech:（一个响应同时暴露 runtime 与 web server）
		{ID: 4, Payload: json.RawMessage("{\"summary\":\"tech: php 8.3.12 (X-Powered-By)\\ntech: tomcat 9.0.31 (Server)\"}")},
	}
	rows, hitAssets := surfaceTechMatrix(nil, facts, nil)
	if len(hitAssets) != 0 {
		t.Fatalf("B3 未落地时不该有版本命中资产: %v", hitAssets)
	}
	byKey := map[string]TechRow{}
	for _, r := range rows {
		byKey[r.Product+"@"+r.Version] = r
	}
	if len(byKey) != 3 {
		t.Fatalf("want 3 行 (php/nginx/tomcat), got %d: %+v", len(byKey), rows)
	}
	php, ok := byKey["php@8.3.12"]
	if !ok {
		t.Fatalf("缺 php 8.3.12 行: %+v", rows)
	}
	if php.Layer != "runtime" {
		t.Fatalf("php 的 layer 应为 runtime, got %q", php.Layer)
	}
	if nginx := byKey["nginx@1.18.0"]; nginx.Layer != "service" {
		t.Fatalf("nginx 的 layer 应为 service, got %q", nginx.Layer)
	}
	if tomcat := byKey["tomcat@9.0.31"]; tomcat.Layer != "service" {
		t.Fatalf("tomcat 的 layer 应为 service, got %q", tomcat.Layer)
	}
	// B3 已接上：php 8.3.12 落在 8.3 修复线(8.3.37)之前 → candidate，candidates>0。
	if php.Candidates < 1 {
		t.Fatalf("php 8.3.12 应命中候选（B3 已接 vulndb）, got candidates=%d", php.Candidates)
	}
	// 未入库产品不能凭"查不到"给出候选数。
	for _, key := range []string{"nginx@1.18.0", "tomcat@9.0.31"} {
		if byKey[key].Candidates != 0 {
			t.Fatalf("%s 未入库，candidates 应为 0, got %d", key, byKey[key].Candidates)
		}
	}
	if php.Assets == nil {
		t.Fatal("assets 应是空数组而不是 null（前端/planner 直接读）")
	}

	// 产品名大小写归一 + 非契约行不被误抽
	if _, ok := byKey["PHP@8.3.12"]; ok {
		t.Fatal("产品名应小写归一")
	}
	if _, ok := byKey["首页@200"]; ok {
		t.Fatal("没有 tech: 前缀的行不该被抽成版本事实")
	}
}

// TestSurfaceTechLayer 覆盖分层兜底：产品名优先，其次证据，最后 unknown。
func TestSurfaceTechLayer(t *testing.T) {
	cases := []struct{ product, evidence, want string }{
		{"php", "X-Powered-By", "runtime"},
		{"nginx", "", "service"},
		{"thinkphp", "404 页脚", "webapp"},
		{"mystery", "Server: something", "service"},
		{"mystery", "X-Powered-By", "runtime"},
		{"mystery", "报错页", "unknown"},
	}
	for _, c := range cases {
		if got := techLayer(c.product, c.evidence); got != c.want {
			t.Fatalf("techLayer(%q,%q)=%q want %q", c.product, c.evidence, got, c.want)
		}
	}
}

// TestGraphOverviewInjectsSurfaceAndTechMatrix 是 B2 的验收用例：3 条 fact（含
// "tech: php 8.3.12 (X-Powered-By)"）+ 2 个格子 → graph_overview 出来 tech_matrix
// 有 php 行、surface.gaps_top 按 EV 降序且 ≤8。
func TestGraphOverviewInjectsSurfaceAndTechMatrix(t *testing.T) {
	d := testDB(t)
	// 关连接必须【先】注册：t.Cleanup 是 LIFO，后注册的删数据清理会先跑。用
	// defer d.Close() 会让删数据落在已关闭的连接上（静默失败 → 测试垃圾漏进库里，
	// 2026-11-29 就在线上库漏过 3 个 exploration）。
	t.Cleanup(func() { d.Close() })

	expID, err := d.CreateExploration("b2-overview", "验证攻击面/版本矩阵注入")
	if err != nil {
		t.Fatal(err)
	}
	cleanupExec(t, d, `DELETE FROM explorations WHERE id=$1`, expID)
	es := d.Exploration(expID)

	var assetID int64
	if err := d.QueryRow(`INSERT INTO assets(type, domain) VALUES('subdomain',$1) RETURNING id`,
		fmt.Sprintf("b2-%d.example.com", time.Now().UnixNano())).Scan(&assetID); err != nil {
		t.Fatalf("insert asset: %v", err)
	}
	cleanupExec(t, d, `DELETE FROM assets WHERE id=$1`, assetID)

	for _, summary := range []string{
		"tech: php 8.3.12 (X-Powered-By)",
		"tech: nginx 1.18.0 (404 页脚)",
		"首页可访问，未见版本信息",
	} {
		if _, err := es.AddNode(db.KindFact, map[string]any{"summary": summary}, 0, "confirmed", "worker-1", []int64{assetID}); err != nil {
			t.Fatalf("add fact %q: %v", summary, err)
		}
	}
	// 2 个格子：sqli(参数已知, 0.15) 排在 xss(需凭证, 0.03) 前面
	if _, err := es.UpsertSurfaceCell(db.SurfaceCell{
		AssetID: assetID, EntryPoint: "GET /api/user/info?id=", VulnClass: "sqli", AuthState: db.SurfaceAuthAnon,
	}); err != nil {
		t.Fatalf("upsert cell 1: %v", err)
	}
	if _, err := es.UpsertSurfaceCell(db.SurfaceCell{
		AssetID: assetID, EntryPoint: "GET /profile", VulnClass: "xss", AuthState: db.SurfaceAuthUser,
	}); err != nil {
		t.Fatalf("upsert cell 2: %v", err)
	}

	overview := NewToolSet(es, "planner").graphOverviewData()

	// --- tech_matrix ---
	rows, ok := overview["tech_matrix"].([]TechRow)
	if !ok {
		t.Fatalf("tech_matrix 缺失或类型不对: %#v", overview["tech_matrix"])
	}
	var php *TechRow
	for i := range rows {
		if rows[i].Product == "php" {
			php = &rows[i]
		}
	}
	if php == nil {
		t.Fatalf("tech_matrix 应有 php 行: %+v", rows)
	}
	if php.Version != "8.3.12" || php.Layer != "runtime" {
		t.Fatalf("php 行字段不对: %+v", *php)
	}
	if php.AssetCount != 1 || len(php.Assets) != 1 || php.Assets[0] != assetID {
		t.Fatalf("php 行的资产聚合不对: %+v", *php)
	}

	// --- surface ---
	surf, ok := overview["surface"].(map[string]any)
	if !ok {
		t.Fatalf("surface 缺失或类型不对: %#v", overview["surface"])
	}
	if total, _ := surf["cells_total"].(int); total != 2 {
		t.Fatalf("cells_total want 2, got %v", surf["cells_total"])
	}
	byState, ok := surf["by_state"].(map[string]int)
	if !ok {
		t.Fatalf("by_state 缺失: %#v", surf["by_state"])
	}
	for _, st := range db.SurfaceStates { // 6 态必须齐全（缺的补 0）
		if _, ok := byState[st]; !ok {
			t.Fatalf("by_state 缺状态 %q: %+v", st, byState)
		}
	}
	if byState[db.SurfaceStateUntested] != 2 {
		t.Fatalf("untested 应为 2, got %+v", byState)
	}

	gaps, ok := surf["gaps_top"].([]Gap)
	if !ok {
		t.Fatalf("gaps_top 缺失或类型不对: %#v", surf["gaps_top"])
	}
	if len(gaps) != 2 {
		t.Fatalf("want 2 条 gap, got %d: %+v", len(gaps), gaps)
	}
	if len(gaps) > surfaceGapsTopCap {
		t.Fatalf("gaps_top 超过上限: %d", len(gaps))
	}
	if gaps[0].Class != "sqli" || gaps[1].Class != "xss" {
		t.Fatalf("gaps_top 未按 EV 降序: %+v", gaps)
	}
	if gaps[0].EV <= gaps[1].EV {
		t.Fatalf("EV 应递减: %+v", gaps)
	}
	if gaps[0].Asset != assetID || gaps[0].Auth != db.SurfaceAuthAnon || gaps[0].CellID == 0 {
		t.Fatalf("gap 字段不对: %+v", gaps[0])
	}
}

// TestWorkerOverviewHidesSurface 确认派活队列不进 worker 视图，但版本矩阵保留。
func TestWorkerOverviewHidesSurface(t *testing.T) {
	data := map[string]any{
		"coverage":    map[string]any{"pct": 0.5},
		"surface":     map[string]any{"gaps_top": []Gap{}},
		"tech_matrix": []TechRow{{Product: "php", Version: "8.3.12", Layer: "runtime"}},
		"facts":       3,
	}
	text := renderWorkerGraphOverview(data)
	keys := renderedOverviewKeys(t, text)
	if _, ok := keys["surface"]; ok {
		t.Fatalf("worker 视图不该包含 surface（派活队列）: %s", text)
	}
	if _, ok := keys["coverage"]; ok {
		t.Fatalf("worker 视图不该包含 coverage: %s", text)
	}
	if _, ok := keys["tech_matrix"]; !ok {
		t.Fatalf("worker 视图应保留 tech_matrix: %s", text)
	}
}

// cleanupExec 注册一条"删测试数据"的清理，失败不致命但必须留痕：静默失败会像
// 2026-11-29 那样把测试行漏进库里，而漏进线上库是本项目明令禁止的。
func cleanupExec(t *testing.T, d *db.DB, query string, args ...any) {
	t.Helper()
	t.Cleanup(func() {
		if _, err := d.Exec(query, args...); err != nil {
			t.Logf("测试数据清理失败（可能残留 args=%v）: %v", args, err)
		}
	})
}

// renderedOverviewKeys 把 renderWorkerGraphOverview 拼出来的 "说明文字{json}" 解析回 map。
func renderedOverviewKeys(t *testing.T, text string) map[string]any {
	t.Helper()
	start := strings.IndexByte(text, '{')
	end := strings.LastIndexByte(text, '}')
	if start < 0 || end <= start {
		t.Fatalf("渲染结果里没有 JSON 对象: %s", text)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(text[start:end+1]), &m); err != nil {
		t.Fatalf("渲染结果不是合法 JSON: %v; text=%s", err, text)
	}
	return m
}

// TestSurfaceTechMatrixLooseFallback 覆盖"没按 tech: 契约写"时的兜底：
// 版本只出现在意图 summary 或 fact detail 里，也必须能进矩阵。
// 验收实测就是这种情形——worker 写了 PHP 8.3.12 却没落 tech: 事实，矩阵因此为空。
func TestSurfaceTechMatrixLooseFallback(t *testing.T) {
	facts := []*db.Node{
		{ID: 1, Payload: json.RawMessage(`{"summary":"/api/export.php 未授权导出成立","detail":"响应头 X-Powered-By: PHP/8.3.12，Server: Apache/2.4.62"}`)},
		// 反例：正文里的普通数字不能被当成版本
		{ID: 2, Payload: json.RawMessage(`{"summary":"第 3 页共 2 条记录，无版本线索"}`)},
	}
	intents := []*db.Node{
		{ID: 3, Payload: json.RawMessage(`{"summary":"经 /phpinfo.php 与响应头确认 PHP 8.3.12，核查 session.serialize_handler"}`)},
	}
	rows, _ := surfaceTechMatrix(nil, facts, intents)
	byKey := map[string]TechRow{}
	for _, r := range rows {
		byKey[r.Product+"@"+r.Version] = r
	}
	for _, want := range []string{"php@8.3.12", "apache@2.4.62"} {
		if _, ok := byKey[want]; !ok {
			t.Fatalf("兜底缺 %s: %+v", want, rows)
		}
	}
	if len(byKey) != 2 {
		t.Fatalf("兜底不应多抓（防误判），实际 %d 行: %+v", len(byKey), rows)
	}
	if byKey["php@8.3.12"].Layer != "runtime" {
		t.Fatalf("php 的 layer 应为 runtime, got %q", byKey["php@8.3.12"].Layer)
	}
}
