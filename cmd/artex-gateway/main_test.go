package main

import (
	"slices"
	"testing"
)

func TestNormalizeBlockedCIDRsExcludesSandboxAndDeduplicates(t *testing.T) {
	got := normalizeBlockedCIDRs(
		[]string{"172.30.0.0/16", "172.19.0.4/16", "172.19.0.0/16", "invalid", "10.20.0.1/24"},
		"172.30.0.0/16",
	)
	want := []string{"10.20.0.0/24", "172.19.0.0/16"}
	if !slices.Equal(got, want) {
		t.Fatalf("normalizeBlockedCIDRs = %v, want %v", got, want)
	}

	parsed := parseBlockedCIDRList("172.19.0.0/16, 172.30.0.0/16 ; 172.20.0.0/16", "172.30.0.0/16")
	wantParsed := []string{"172.19.0.0/16", "172.20.0.0/16"}
	if !slices.Equal(parsed, wantParsed) {
		t.Fatalf("parseBlockedCIDRList = %v, want %v", parsed, wantParsed)
	}
}
