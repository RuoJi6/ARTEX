package vulndb

import (
	"os"
	"path/filepath"
	"testing"
)

// TestLookupPHP8312Candidate 是阶段 B3 的第一条验收：8.3.12 落在 8.3 分支修复线
// (8.3.37) 之前 → candidate，且必须命中 PHP2Shell 那批里的 CVE-2026-129289。
func TestLookupPHP8312Candidate(t *testing.T) {
	res, err := Lookup("php", "8.3.12")
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	if res.CoverageNote != CoverageCandidate {
		t.Fatalf("coverage_note want candidate, got %q (%+v)", res.CoverageNote, res)
	}
	if res.Branch != "8.3" || res.Layer != "runtime" {
		t.Fatalf("branch/layer 不对: %q/%q", res.Branch, res.Layer)
	}
	if res.MatchedTotal == 0 || len(res.Matched) == 0 {
		t.Fatalf("应命中若干条: %+v", res)
	}
	if len(res.Matched) > MaxMatches {
		t.Fatalf("一次最多返回 %d 条, got %d", MaxMatches, len(res.Matched))
	}
	found := false
	for _, m := range res.Matched {
		if m.ID == "CVE-2026-129289" {
			found = true
			if m.FixedIn != "8.3.37" {
				t.Fatalf("CVE-2026-129289 的 fixed_in want 8.3.37, got %q", m.FixedIn)
			}
			if m.AuthRequired {
				t.Fatal("CVE-2026-129289 应标为未授权可触发")
			}
			if m.CheckHint == "" || m.Impact == "" || m.CheckAvailable == "" {
				t.Fatalf("命中条目缺验证线索: %+v", m)
			}
		}
	}
	if !found {
		t.Fatalf("未命中 CVE-2026-129289: %+v", res.Matched)
	}
}

// TestLookupPHP8340Unaffected 是第二条验收：8.3.40 高于 8.3 分支修复线 → 无候选。
func TestLookupPHP8340Unaffected(t *testing.T) {
	res, err := Lookup("php", "8.3.40")
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	if res.CoverageNote != CoverageVersionUnaffected {
		t.Fatalf("coverage_note want version_unaffected, got %q", res.CoverageNote)
	}
	if len(res.Matched) != 0 || res.MatchedTotal != 0 {
		t.Fatalf("不该有命中: %+v", res.Matched)
	}
	if res.Note == "" {
		t.Fatal("unaffected 也要说明'不代表无洞'，不留一句 note 会被读成已清")
	}
}

// TestLookupPHP812BranchNotIndexed 是第三条验收：8.1 没有修复线数据，必须显式报缺口，
// 绝不能返回 version_unaffected（那会把整个老分支静默豁免）。
func TestLookupPHP812BranchNotIndexed(t *testing.T) {
	res, err := Lookup("php", "8.1.2")
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	if res.CoverageNote != CoverageBranchNotIndexed {
		t.Fatalf("coverage_note want branch_not_indexed, got %q", res.CoverageNote)
	}
	if len(res.Matched) != 0 {
		t.Fatalf("未跟踪分支不该给命中: %+v", res.Matched)
	}
	if len(res.TrackedBranches) == 0 {
		t.Fatal("必须告诉调用方哪些分支才是被跟踪的")
	}
	wantTracked := map[string]bool{"8.2": true, "8.3": true, "8.4": true, "8.5": true}
	for _, b := range res.TrackedBranches {
		if !wantTracked[b] {
			t.Fatalf("tracked_branches 出现意外分支 %q: %v", b, res.TrackedBranches)
		}
	}
	if len(res.TrackedBranches) != len(wantTracked) {
		t.Fatalf("tracked_branches want %v, got %v", wantTracked, res.TrackedBranches)
	}
	if res.Note == "" {
		t.Fatal("branch_not_indexed 必须带说明（README 的 untracked_branches_note）")
	}
}

// TestLookupWeblogicProductNotIndexed 是第四条验收：未入库产品必须显式返回，
// 且告诉调用方库里到底有什么。
func TestLookupWeblogicProductNotIndexed(t *testing.T) {
	res, err := Lookup("weblogic", "12.2")
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	if res.CoverageNote != CoverageProductNotIndexed {
		t.Fatalf("coverage_note want product_not_indexed, got %q", res.CoverageNote)
	}
	if len(res.IndexedProducts) == 0 {
		t.Fatal("必须列出已收录产品，别让调用方继续猜")
	}
	if res.Note == "" {
		t.Fatal("product_not_indexed 必须带说明（不许静默空）")
	}
}

// TestLookupAliasAndVersionShapes 覆盖别名解析与版本号形态。
func TestLookupAliasAndVersionShapes(t *testing.T) {
	cases := []struct {
		product, version string
		wantProduct      string
		wantNote         string
	}{
		{"php-fpm", "8.3.12", "php", CoverageCandidate},
		{"PHP-FPM", "8.3.12", "php", CoverageCandidate},
		{" php ", "8.3.12", "php", CoverageCandidate},
		{"mod_php", "8.4.0", "php", CoverageCandidate},
		// 两段版本按补丁位 0 处理 → 8.3.0 < 8.3.37 → candidate（缺信息时宁可多报）
		{"php", "8.3", "php", CoverageCandidate},
		{"php", "v8.3.12", "php", CoverageCandidate},
		{"php", "8.3.12-nts", "php", CoverageCandidate},
		{"php", "8.5.13", "php", CoverageVersionUnaffected},
		{"php", "9.0.0", "php", CoverageBranchNotIndexed},
		{"php", "not-a-version", "php", CoverageUnparsableVersion},
		{"php", "", "php", CoverageUnparsableVersion},
	}
	for _, c := range cases {
		res, err := Lookup(c.product, c.version)
		if err != nil {
			t.Fatalf("%s %s: %v", c.product, c.version, err)
		}
		if res.Product != c.wantProduct {
			t.Fatalf("%s: product want %q, got %q", c.product, c.wantProduct, res.Product)
		}
		if res.CoverageNote != c.wantNote {
			t.Fatalf("%s %s: coverage_note want %q, got %q", c.product, c.version, c.wantNote, res.CoverageNote)
		}
		if res.Matched == nil {
			t.Fatalf("%s %s: matched 应是 [] 而不是 null", c.product, c.version)
		}
	}
	if _, err := Lookup("", "1.0"); err == nil {
		t.Fatal("空产品名应报错")
	}
}

// TestSortMatchesPrecedence 锁定排序：未授权优先 → 影响高优先 → 非破坏优先。
func TestSortMatchesPrecedence(t *testing.T) {
	list := []Match{
		{ID: "C-0", AuthRequired: true, Impact: "rce_cmd"},
		{ID: "C-1", AuthRequired: false, Impact: "xss"},
		{ID: "C-2", AuthRequired: false, Impact: "rce_cmd", Destructive: true},
		{ID: "C-3", AuthRequired: false, Impact: "rce_cmd"},
		{ID: "C-4", AuthRequired: false, Impact: "sqli"},
	}
	sortMatches(list)
	want := []string{"C-3", "C-2", "C-4", "C-1", "C-0"}
	for i, id := range want {
		if list[i].ID != id {
			t.Fatalf("第 %d 位应是 %s, got %s（全体=%v）", i, id, list[i].ID, ids(list))
		}
	}
}

func ids(list []Match) []string {
	out := make([]string, len(list))
	for i, m := range list {
		out[i] = m.ID
	}
	return out
}

// TestImpactScoreTable 守住影响分表：闭集 22 类都要显式打分，且与 B2 的 EV 档位一致。
func TestImpactScoreTable(t *testing.T) {
	closedSet := []string{
		"sqli", "nosql", "ssti", "xxe", "ssrf", "rce_cmd", "deser", "upload",
		"lfi_traversal", "xss", "csrf", "idor", "auth_bypass", "jwt", "misconfig",
		"leak_file", "leak_backup", "creds_exposure", "weak_pwd", "privesc_local",
		"container_escape", "smuggling",
	}
	for _, c := range closedSet {
		if _, ok := ScoredClass(c); !ok {
			t.Fatalf("漏洞类 %q 缺影响分（会退化成兜底值，排序失真）", c)
		}
	}
	for class, want := range map[string]float64{
		"rce_cmd": 1.0, "privesc_local": 1.0, "leak_file": 1.0,
		"sqli": 0.9, "ssrf": 0.9, "deser": 0.9,
		"lfi_traversal": 0.8, "idor": 0.7, "auth_bypass": 0.7, "misconfig": 0.4,
	} {
		if got := ImpactScore(class); got != want {
			t.Fatalf("ImpactScore(%q)=%v want %v", class, got, want)
		}
	}
	if got := ImpactScore("not-a-class"); got != unknownImpact {
		t.Fatalf("闭集外应给兜底 %v, got %v", unknownImpact, got)
	}
	if got := ImpactScore("  RCE_CMD "); got != 1.0 {
		t.Fatalf("大小写/空白应归一, got %v", got)
	}
}

// TestEmbeddedDataMatchesRepository 是内嵌副本与 data/vulndb 的漂移闸门：
// 采集脚本往 data/vulndb 加了 CVE 却忘了同步 internal/vulndb/data，这里直接失败
// ——否则线上二进制会一直用旧数据回答，还看不出来。
func TestEmbeddedDataMatchesRepository(t *testing.T) {
	repoDir := filepath.Join("..", "..", "data", "vulndb")
	index, err := loadIndex()
	if err != nil {
		t.Fatalf("load index: %v", err)
	}
	files := make([]string, 0, len(index.Products)+1)
	files = append(files, "index.json")
	for _, meta := range index.Products {
		files = append(files, meta.File)
	}
	for _, name := range files {
		repoRaw, err := os.ReadFile(filepath.Join(repoDir, name))
		if err != nil {
			t.Fatalf("读仓库数据 %s: %v", name, err)
		}
		embeddedRaw, err := dataFS.ReadFile("data/" + name)
		if err != nil {
			t.Fatalf("读内嵌数据 %s: %v", name, err)
		}
		if string(repoRaw) != string(embeddedRaw) {
			t.Fatalf("%s 与 data/vulndb/%s 不一致：改完 data/vulndb 记得同步到 internal/vulndb/data（embed 用的是内嵌副本）", name, name)
		}
	}
}

// TestEmbeddedCVEsAreWellFormed 守住数据契约：必填字段齐全、impact 落在闭集语义、
// check_available 三档合法。数据坏了要在测试里炸，别等工具返回半条记录。
func TestEmbeddedCVEsAreWellFormed(t *testing.T) {
	index, err := loadIndex()
	if err != nil {
		t.Fatalf("load index: %v", err)
	}
	for product := range index.Products {
		pf, err := loadProduct(product)
		if err != nil {
			t.Fatalf("load %s: %v", product, err)
		}
		seen := map[string]bool{}
		for _, c := range pf.CVEs {
			if c.ID == "" || c.Title == "" || c.Impact == "" || c.CheckAvailable == "" {
				t.Fatalf("%s 有条目缺必填字段: %+v", product, c)
			}
			if seen[c.ID] {
				t.Fatalf("%s 里 %s 重复", product, c.ID)
			}
			seen[c.ID] = true
			switch c.CheckAvailable {
			case "template", "semi", "none":
			default:
				t.Fatalf("%s 的 check_available 非法: %q", c.ID, c.CheckAvailable)
			}
			if c.CheckAvailable == "template" && c.Template == "" {
				t.Fatalf("%s 标了 template 却没给模板路径", c.ID)
			}
			if _, ok := ScoredClass(c.Impact); !ok {
				t.Fatalf("%s 的 impact %q 不在影响分表里（会退化成兜底值）", c.ID, c.Impact)
			}
		}
		if len(pf.CVEs) == 0 {
			t.Fatalf("%s 没有任何 CVE 条目", product)
		}
	}
}
