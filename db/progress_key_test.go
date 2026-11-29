package db

import (
	"strings"
	"testing"
)

func TestProgressKeyIgnoresWording(t *testing.T) {
	a := ProgressKey(7, "get /api/user?id=", "IDOR")
	b := ProgressKey(7, "GET  /api/user?id=", "idor ")
	if a != b {
		t.Fatalf("equivalent surfaces must share a key: %q vs %q", a, b)
	}
	if ProgressKey(7, "GET /api/user?id=", "sqli") == a {
		t.Fatal("different vulnerability class must not share a key")
	}
	if ProgressKey(8, "GET /api/user?id=", "idor") == a {
		t.Fatal("different asset must not share a key")
	}
	if ProgressKey(0, "", "") == "" {
		t.Fatal("key must be stable even without a surface")
	}
}

func TestDetailSignatureCollapsesNoise(t *testing.T) {
	base := DetailSignature("目录  为空\n无新增材料")
	if base != DetailSignature("目录 为空 无新增材料") {
		t.Fatal("whitespace differences must collapse")
	}
	if base != DetailSignature("  目录 为空 无新增材料  ") {
		t.Fatal("surrounding whitespace must collapse")
	}
	if base == DetailSignature("目录包含 3 个备份文件") {
		t.Fatal("different observations must not collapse")
	}
}

func TestNoProgressCountsExemptions(t *testing.T) {
	cases := []struct {
		name                 string
		origin, verdict, det string
		want                 bool
	}{
		{"planner empty output", "planner", "", "目录为空", true},
		{"no new material", "worker", "", "没有新材料", true},
		{"unchanged", "worker", "", "UNCHANGED", true},
		{"real progress", "worker", "", "拿到 3 个账号", false},
		{"human intent exempt", "human", "", "目录为空", false},
		{"inconclusive exempt", "worker", "inconclusive", "目录为空", false},
		{"confirmed not progress-neutral", "worker", "confirmed", "目录为空", true},
	}
	for _, tc := range cases {
		if got := NoProgressCounts(tc.origin, tc.verdict, tc.det); got != tc.want {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
}

func TestProgressKeyMatchesSurfaceIdentity(t *testing.T) {
	// The progress key must not drift from the surface matrix normalization, or the
	// same cell could be counted under two identities and never trip the breaker.
	cell := SurfaceCell{AssetID: 42, EntryPoint: "post /login", VulnClass: "sqli"}
	if err := cell.normalize(); err != nil {
		t.Fatal(err)
	}
	if ProgressKey(cell.AssetID, cell.EntryPoint, cell.VulnClass) != ProgressKey(42, "POST /login", "sqli") {
		t.Fatal("progress key diverged from surface normalization")
	}
	if !strings.Contains(cell.EntryPoint, "POST /login") {
		t.Fatalf("unexpected surface normalization: %q", cell.EntryPoint)
	}
}
