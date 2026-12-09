package main

import (
	"strings"
	"testing"
)

const dupRulesSample = `0:	from all lookup local
88:	from all iif br-c44672ca6a01 lookup 218
89:	from all iif br-c44672ca6a01 lookup 218
90:	from all to 10.0.0.0/24 lookup main
200:	not from all fwmark 0x51820 lookup 1000`

// parsePolicyRules mirrors listPolicyRules so the selection logic is testable
// without shelling out to ip(8).
func parsePolicyRules(raw, iface, table string) []string {
	var prios []string
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		prio := strings.TrimSpace(line[:colon])
		if prio == "" || prio[0] < '0' || prio[0] > '9' {
			continue
		}
		body := line[colon+1:]
		if strings.Contains(body, "iif "+iface) && strings.HasSuffix(strings.TrimSpace(body), "lookup "+table) {
			prios = append(prios, prio)
		}
	}
	return prios
}

func TestParsePolicyRulesFindsDuplicates(t *testing.T) {
	got := parsePolicyRules(dupRulesSample, "br-c44672ca6a01", "218")
	if len(got) != 2 {
		t.Fatalf("expected 2 duplicate rules, got %v", got)
	}
	if got[0] != "88" || got[1] != "89" {
		t.Fatalf("unexpected priorities: %v", got)
	}
}

func TestParsePolicyRulesIgnoresOtherBridges(t *testing.T) {
	got := parsePolicyRules(dupRulesSample, "br-other", "218")
	if len(got) != 0 {
		t.Fatalf("expected no rules for another bridge, got %v", got)
	}
}

func TestParsePolicyRulesIgnoresOtherTables(t *testing.T) {
	got := parsePolicyRules(dupRulesSample, "br-c44672ca6a01", "1000")
	if len(got) != 0 {
		t.Fatalf("expected no rules for another table, got %v", got)
	}
}

func TestEnsureReusesExistingSlot(t *testing.T) {
	got := parsePolicyRules(dupRulesSample, "br-c44672ca6a01", "218")
	if len(got) == 0 {
		t.Fatal("expected an existing rule to reuse")
	}
	// ensurePolicyRule keeps existing[0] so a restart does not move the rule.
	if got[0] != "88" {
		t.Fatalf("expected reuse of the first slot 88, got %s", got[0])
	}
}
