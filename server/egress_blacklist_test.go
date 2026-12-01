package server

import (
	"testing"

	"github.com/Autumn-27/artex/db"
)

func TestTranslateAssetInterceptRules(t *testing.T) {
	in := []db.AssetInterceptRule{
		{ID: 1, Enabled: true, Kind: "exact_domain", Pattern: "Admin.Example.com", Note: "prod"},
		{ID: 2, Enabled: true, Kind: "fuzzy_domain", Pattern: "gov.cn", Note: "gov"},
		{ID: 3, Enabled: true, Kind: "exact_ip", Pattern: "198.51.100.9"},
		{ID: 4, Enabled: true, Kind: "cidr", Pattern: "203.0.113.0/24"},
		{ID: 5, Enabled: true, Kind: "exact_url", Pattern: "https://pay.example.org:8443/checkout"},
		{ID: 6, Enabled: false, Kind: "exact_domain", Pattern: "disabled.example.com"},
		{ID: 7, Enabled: true, Kind: "fuzzy_url", Pattern: "/admin/delete"},
	}
	got := translateAssetInterceptRules(in)
	if len(got) != 5 {
		t.Fatalf("translated %d rules, want 5: %+v", len(got), got)
	}
	want := []struct {
		kind    string
		pattern string
	}{
		{"domain", "admin.example.com"},
		{"suffix", "*.gov.cn"},
		{"ip", "198.51.100.9"},
		{"cidr", "203.0.113.0/24"},
		{"domain", "pay.example.org"},
	}
	for i, w := range want {
		if got[i].Kind != w.kind || got[i].Pattern != w.pattern || got[i].Source != "asset_intercept" {
			t.Fatalf("rule[%d] = %+v, want kind=%s pattern=%s source=asset_intercept", i, got[i], w.kind, w.pattern)
		}
	}
}
