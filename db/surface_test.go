package db

import (
	"strings"
	"testing"
)

// openSurfaceTestDB 打开库、建一个独立 exploration，并在结束时清掉它（级联删节点）。
// 连不上库就 skip（与 db 包其它测试同一套约定）。
// cleanupSurfaceRow 注册一条"删测试数据"的清理：失败不致命，但必须留痕——静默
// 失败会把测试行漏进库里（2026-11-29 就在线上库漏过），而测试只该往 artex_test 写。
func cleanupSurfaceRow(t *testing.T, d *DB, query string, args ...any) {
	t.Helper()
	t.Cleanup(func() {
		if _, err := d.Exec(query, args...); err != nil {
			t.Logf("测试数据清理失败（可能残留 args=%v）: %v", args, err)
		}
	})
}

func openSurfaceTestDB(t *testing.T) (*DB, int64) {
	t.Helper()
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	// 关连接必须先注册：t.Cleanup 是 LIFO，后注册的删数据清理才会先跑。
	t.Cleanup(func() { d.Close() })
	expID, err := d.CreateExploration("surface-test", "攻击面矩阵测试")
	if err != nil {
		t.Fatal(err)
	}
	cleanupSurfaceRow(t, d, `DELETE FROM explorations WHERE id=$1`, expID)
	return d, expID
}

// insertSurfaceTestAsset 插一个最小资产，用于格子的资产锚定/血缘断言。
func insertSurfaceTestAsset(t *testing.T, d *DB) int64 {
	t.Helper()
	var id int64
	if err := d.QueryRow(`INSERT INTO assets(type, domain) VALUES('subdomain',$1) RETURNING id`,
		"surface-test.example.com").Scan(&id); err != nil {
		t.Skipf("insert asset failed (%v) — skipping", err)
	}
	cleanupSurfaceRow(t, d, `DELETE FROM assets WHERE id=$1`, id)
	return id
}

// TestSurfaceCellUpsertIdempotent 是 B1 的硬验收：同一 (asset, entry, class, auth)
// 连续 upsert 两次 → tries=2、节点数仍为 1。
func TestSurfaceCellUpsertIdempotent(t *testing.T) {
	d, expID := openSurfaceTestDB(t)
	assetID := insertSurfaceTestAsset(t, d)

	cell := SurfaceCell{
		AssetID:    assetID,
		EntryPoint: "get /api/user/info?id=",
		VulnClass:  "idor",
		AuthState:  "anon",
	}
	id1, err := d.UpsertSurfaceCell(expID, cell)
	if err != nil {
		t.Fatal(err)
	}
	// 同格第二次：入口点写法故意不同（大小写/多余空格），规范化后必须落到同一格。
	cell2 := cell
	cell2.EntryPoint = "  GET   /api/user/info?id= "
	id2, err := d.UpsertSurfaceCell(expID, cell2)
	if err != nil {
		t.Fatal(err)
	}
	if id1 != id2 {
		t.Fatalf("同一格应命中同一节点: id1=%d id2=%d", id1, id2)
	}

	cells, err := d.ListSurfaceCells(expID, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(cells) != 1 {
		t.Fatalf("want 1 个格子, got %d", len(cells))
	}
	got, err := ParseSurfaceCell(cells[0])
	if err != nil {
		t.Fatal(err)
	}
	if got.Tries != 2 {
		t.Fatalf("tries want 2, got %d", got.Tries)
	}
	if got.EntryPoint != "GET /api/user/info?id=" {
		t.Fatalf("entry_point 未规范化: %q", got.EntryPoint)
	}
	if got.AssetID != assetID || got.VulnClass != "idor" || got.AuthState != "anon" {
		t.Fatalf("格子字段被破坏: %+v", got)
	}
	if cells[0].Kind != KindSurface || cells[0].State != SurfaceStateUntested {
		t.Fatalf("节点 kind/state: %q/%q", cells[0].Kind, cells[0].State)
	}

	// 血缘：格子锚定到了资产。
	var anchors int
	if err := d.QueryRow(`SELECT count(*) FROM exploration_anchors WHERE node_id=$1 AND asset_id=$2`,
		id1, assetID).Scan(&anchors); err != nil {
		t.Fatal(err)
	}
	if anchors != 1 {
		t.Fatalf("want 1 条资产锚边, got %d", anchors)
	}

	// 汇总
	byState, total, err := d.SurfaceStats(expID)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || byState[SurfaceStateUntested] != 1 {
		t.Fatalf("stats: total=%d byState=%+v", total, byState)
	}
}

// TestSurfaceCellKeyParts 覆盖唯一键的每一维：任一维不同就是不同格子。
func TestSurfaceCellKeyParts(t *testing.T) {
	d, expID := openSurfaceTestDB(t)
	assetID := insertSurfaceTestAsset(t, d)

	base := SurfaceCell{AssetID: assetID, EntryPoint: "POST /login", VulnClass: "sqli", AuthState: "anon"}
	if _, err := d.UpsertSurfaceCell(expID, base); err != nil {
		t.Fatal(err)
	}
	variants := []SurfaceCell{
		{AssetID: assetID, EntryPoint: "POST /login", VulnClass: "xss", AuthState: "anon"},         // 换漏洞类
		{AssetID: assetID, EntryPoint: "POST /login", VulnClass: "sqli", AuthState: "user"},        // 换鉴权态
		{AssetID: assetID, EntryPoint: "POST /login?next=x", VulnClass: "sqli", AuthState: "anon"}, // 换入口点
		{AssetID: 0, EntryPoint: "POST /login", VulnClass: "sqli", AuthState: "anon"},              // 换资产
	}
	for i, v := range variants {
		if _, err := d.UpsertSurfaceCell(expID, v); err != nil {
			t.Fatalf("variant %d: %v", i, err)
		}
	}
	cells, err := d.ListSurfaceCells(expID, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(cells) != 1+len(variants) {
		t.Fatalf("want %d 个格子, got %d", 1+len(variants), len(cells))
	}
}

// TestSurfaceCellValidation 校验闭集与默认值：非法输入返回可读错误，不写库。
func TestSurfaceCellValidation(t *testing.T) {
	d, expID := openSurfaceTestDB(t)

	cases := []struct {
		name string
		cell SurfaceCell
		want string
	}{
		{"空入口点", SurfaceCell{VulnClass: "sqli"}, "entry_point"},
		{"缺漏洞类", SurfaceCell{EntryPoint: "GET /"}, "vuln_class"},
		{"闭集外漏洞类", SurfaceCell{EntryPoint: "GET /", VulnClass: "magic"}, "vuln_class"},
		{"非法鉴权态", SurfaceCell{EntryPoint: "GET /", VulnClass: "sqli", AuthState: "root"}, "auth_state"},
		{"非法状态", SurfaceCell{EntryPoint: "GET /", VulnClass: "sqli", State: "winning"}, "state"},
	}
	for _, c := range cases {
		if _, err := d.UpsertSurfaceCell(expID, c.cell); err == nil {
			t.Fatalf("%s: 期望报错", c.name)
		} else if !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: 错误文案应提到 %q, got %v", c.name, c.want, err)
		}
	}
	byState, total, err := d.SurfaceStats(expID)
	if err != nil {
		t.Fatal(err)
	}
	if total != 0 || len(byState) != 0 {
		t.Fatalf("非法输入不应写库: total=%d byState=%+v", total, byState)
	}

	// 默认值：auth_state 空 → anon，state 空 → untested。
	id, err := d.UpsertSurfaceCell(expID, SurfaceCell{EntryPoint: "GET /defaults", VulnClass: "xss"})
	if err != nil {
		t.Fatal(err)
	}
	n, err := d.Exploration(expID).GetNode(id)
	if err != nil || n == nil {
		t.Fatalf("读回格子失败: %v", err)
	}
	got, err := ParseSurfaceCell(*n)
	if err != nil {
		t.Fatal(err)
	}
	if got.AuthState != SurfaceAuthAnon || got.State != SurfaceStateUntested || got.Tries != 1 {
		t.Fatalf("默认值不对: %+v", got)
	}
}

// TestSurfaceCellVerdictWriteback 是 B4 会用到的那半条通路：verdict 回写让 state
// 变化且 tries +1；不存在的格子返回 false 而不是静默成功。
func TestSurfaceCellVerdictWriteback(t *testing.T) {
	d, expID := openSurfaceTestDB(t)
	cellID, err := d.UpsertSurfaceCell(expID, SurfaceCell{EntryPoint: "GET /a", VulnClass: "lfi_traversal"})
	if err != nil {
		t.Fatal(err)
	}
	ok, err := d.ApplySurfaceVerdict(expID, cellID, SurfaceStateNegative, 0)
	if err != nil || !ok {
		t.Fatalf("回写负结论: ok=%v err=%v", ok, err)
	}
	n, err := d.Exploration(expID).GetNode(cellID)
	if err != nil || n == nil {
		t.Fatalf("读回格子失败: %v", err)
	}
	if n.State != SurfaceStateNegative {
		t.Fatalf("state want negative, got %q", n.State)
	}
	got, _ := ParseSurfaceCell(*n)
	if got.Tries != 2 {
		t.Fatalf("tries want 2, got %d", got.Tries)
	}
	// payload.state 与行上 state 必须一致，避免两个来源互相打脸。
	var payloadState string
	if err := d.QueryRow(`SELECT payload->>'state' FROM exploration_nodes WHERE id=$1`, cellID).Scan(&payloadState); err != nil {
		t.Fatal(err)
	}
	if payloadState != SurfaceStateNegative {
		t.Fatalf("payload.state want negative, got %q", payloadState)
	}

	// 过滤列表按状态取
	neg, err := d.ListSurfaceCells(expID, SurfaceStateNegative, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(neg) != 1 || neg[0].ID != cellID {
		t.Fatalf("按状态过滤失败: %+v", neg)
	}
	if unst, _ := d.ListSurfaceCells(expID, SurfaceStateUntested, 10); len(unst) != 0 {
		t.Fatalf("untested 应为空, got %d", len(unst))
	}

	// 非法状态 / 不存在的格子
	if _, err := d.ApplySurfaceVerdict(expID, cellID, "definitely", 0); err == nil {
		t.Fatal("非法 state 应报错")
	}
	if ok, err := d.ApplySurfaceVerdict(expID, -1, SurfaceStateExploited, 0); err != nil || ok {
		t.Fatalf("不存在的格子应 ok=false, got ok=%v err=%v", ok, err)
	}
}

// TestSurfaceCellStateNotResetByBareUpsert 登记一次尝试不应把已有结论重置成 untested。
func TestSurfaceCellStateNotResetByBareUpsert(t *testing.T) {
	d, expID := openSurfaceTestDB(t)
	cell := SurfaceCell{EntryPoint: "GET /b", VulnClass: "ssrf"}
	id, err := d.UpsertSurfaceCell(expID, cell)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := d.ApplySurfaceVerdict(expID, id, SurfaceStateExploited, 0); err != nil || !ok {
		t.Fatalf("回写: ok=%v err=%v", ok, err)
	}
	if _, err := d.UpsertSurfaceCell(expID, cell); err != nil { // 只再来一次尝试，没给 state
		t.Fatal(err)
	}
	n, err := d.Exploration(expID).GetNode(id)
	if err != nil || n == nil {
		t.Fatalf("读回格子失败: %v", err)
	}
	if n.State != SurfaceStateExploited {
		t.Fatalf("裸 upsert 不应重置结论, state=%q", n.State)
	}
	got, _ := ParseSurfaceCell(*n)
	if got.Tries != 3 {
		t.Fatalf("tries want 3, got %d", got.Tries)
	}
}

// TestSurfaceVulnClassClosedSet 锁定闭集本身：B1 规格里那 22 个类一个不多一个不少。
func TestSurfaceVulnClassClosedSet(t *testing.T) {
	want := []string{
		"sqli", "nosql", "ssti", "xxe", "ssrf", "rce_cmd", "deser", "upload",
		"lfi_traversal", "xss", "csrf", "idor", "auth_bypass", "jwt", "misconfig",
		"leak_file", "leak_backup", "creds_exposure", "weak_pwd", "privesc_local",
		"container_escape", "smuggling",
	}
	if len(SurfaceVulnClasses) != len(want) {
		t.Fatalf("want %d 个漏洞类, got %d", len(want), len(SurfaceVulnClasses))
	}
	seen := map[string]bool{}
	for _, c := range SurfaceVulnClasses {
		if seen[c] {
			t.Fatalf("漏洞类重复: %q", c)
		}
		seen[c] = true
		if !ValidSurfaceVulnClass(c) {
			t.Fatalf("ValidSurfaceVulnClass 未识别 %q", c)
		}
	}
	for _, c := range want {
		if !seen[c] {
			t.Fatalf("闭集缺 %q", c)
		}
	}
	if ValidSurfaceVulnClass("SQLI") || ValidSurfaceVulnClass("") {
		t.Fatal("闭集校验太松")
	}
}

// TestNormalizeSurfaceEntryPoint 规范化必须幂等且不动路径里的内容。
func TestNormalizeSurfaceEntryPoint(t *testing.T) {
	cases := map[string]string{
		"get /api/user/info?id=":      "GET /api/user/info?id=",
		"  GET   /api/user/info?id= ": "GET /api/user/info?id=",
		"/api/user/info?id=":          "/api/user/info?id=",
		"Post  /login":                "POST /login",
		"WEIRD /x":                    "WEIRD /x",
		"":                            "",
		"   ":                         "",
	}
	for in, want := range cases {
		if got := NormalizeSurfaceEntryPoint(in); got != want {
			t.Fatalf("normalize(%q): want %q, got %q", in, want, got)
		}
	}
	if got := NormalizeSurfaceEntryPoint(NormalizeSurfaceEntryPoint("get  /a")); got != "GET /a" {
		t.Fatalf("规范化应幂等, got %q", got)
	}
}
