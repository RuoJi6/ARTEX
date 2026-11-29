package agent

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Autumn-27/artex/internal/vulndb"
)

// callLookupVuln 直接调工具并解回 map —— 走的是模型真正走的那条路（工具描述、
// schema、JSON 结果），不是绕过工具测底层函数。
func callLookupVuln(t *testing.T, product, version string) map[string]any {
	t.Helper()
	// lookup_vuln 不碰探索图，所以 nil store 也能构造真实工具。
	tool := NewToolSet(nil, "").lookupVuln()
	in, _ := json.Marshal(map[string]string{"product": product, "version": version})
	res, err := tool.Call(context.Background(), in, nil)
	if err != nil {
		t.Fatalf("Call(%s %s): %v", product, version, err)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(res.Flatten()), &out); err != nil {
		t.Fatalf("结果不是 JSON: %v; raw=%s", err, res.Flatten())
	}
	return out
}

// TestLookupVulnTool 是阶段 B3 的工具级验收：四条规格用例逐条对，
// 且 candidate 必须能在 matched 里看到 CVE-2026-129289。
func TestLookupVulnTool(t *testing.T) {
	// 1) php 8.3.12 → candidate + 命中 CVE-2026-129289
	res := callLookupVuln(t, "php", "8.3.12")
	if res["coverage_note"] != vulndb.CoverageCandidate {
		t.Fatalf("php 8.3.12 want candidate, got %v", res["coverage_note"])
	}
	matched, ok := res["matched"].([]any)
	if !ok || len(matched) == 0 {
		t.Fatalf("matched 应是数组且有内容: %#v", res["matched"])
	}
	if len(matched) > vulndb.MaxMatches {
		t.Fatalf("一次最多 %d 条, got %d", vulndb.MaxMatches, len(matched))
	}
	hit := false
	for _, raw := range matched {
		m, _ := raw.(map[string]any)
		if m["id"] == "CVE-2026-129289" {
			hit = true
			for _, k := range []string{"impact", "auth_required", "check_available", "destructive", "fixed_in", "check_hint"} {
				if _, ok := m[k]; !ok {
					t.Fatalf("候选条目缺字段 %q: %#v", k, m)
				}
			}
		}
	}
	if !hit {
		t.Fatalf("未命中 CVE-2026-129289: %#v", matched)
	}

	// 2) php 8.3.40 → version_unaffected
	if res := callLookupVuln(t, "php", "8.3.40"); res["coverage_note"] != vulndb.CoverageVersionUnaffected {
		t.Fatalf("php 8.3.40 want version_unaffected, got %v", res["coverage_note"])
	}

	// 3) php 8.1.2 → branch_not_indexed（不得退化成 version_unaffected）
	if res := callLookupVuln(t, "php", "8.1.2"); res["coverage_note"] != vulndb.CoverageBranchNotIndexed {
		t.Fatalf("php 8.1.2 want branch_not_indexed, got %v", res["coverage_note"])
	}

	// 4) weblogic 12.2 → product_not_indexed（不得静默空）
	res = callLookupVuln(t, "weblogic", "12.2")
	if res["coverage_note"] != vulndb.CoverageProductNotIndexed {
		t.Fatalf("weblogic want product_not_indexed, got %v", res["coverage_note"])
	}
	if prods, ok := res["indexed_products"].([]any); !ok || len(prods) == 0 {
		t.Fatalf("未入库时应列出已收录产品: %#v", res["indexed_products"])
	}
}

// TestLookupVulnRegistered 守住"新工具必须进目录"：不进 BuiltinToolSeeds 就不会被
// seed 进 tools 表，ToolResolve 会把它当无绑定工具丢掉，模型根本看不到。
func TestLookupVulnRegistered(t *testing.T) {
	var seed *ToolSeed
	seeds := BuiltinToolSeeds()
	for i := range seeds {
		if seeds[i].Key == "lookup_vuln" {
			seed = &seeds[i]
			break
		}
	}
	if seed == nil {
		t.Fatal("lookup_vuln 没进内置工具目录（BuiltinToolSeeds）")
	}
	if seed.Desc == "" || len(seed.Schema) == 0 {
		t.Fatalf("lookup_vuln 缺 desc/schema: %+v", seed)
	}
	want := map[string]bool{"worker": false, "planner": false}
	for _, a := range seed.Agents {
		if _, ok := want[a]; ok {
			want[a] = true
		}
	}
	for agentKey, ok := range want {
		if !ok {
			t.Errorf("lookup_vuln 应默认绑到 %s，实际绑定 %v", agentKey, seed.Agents)
		}
	}
	// 参数是必填：不填 product/version 就等于让模型瞎猜。
	req, _ := seed.Schema["required"].([]string)
	if len(req) != 2 {
		t.Fatalf("required want [product version], got %v", seed.Schema["required"])
	}
}
