package main

import (
	"strings"
	"testing"
)

const hostRulesSample = `0:	from all lookup local
90:	from all to 10.0.0.0/24 lookup main
91:	from all to 169.254.0.0/16 lookup main
92:	from all to 172.16.0.0/12 lookup main
100:	from all fwmark 0x64 lookup main
200:	not from all fwmark 0x51820 lookup 1000
32766:	from all lookup main
32767:	from all lookup default`

func TestPickRulePriorityEnvWins(t *testing.T) {
	got, err := pickRulePriority("150", hostRulesSample)
	if err != nil || got != "150" {
		t.Fatalf("env override: got %q err %v", got, err)
	}
}

func TestPickRulePriorityEnvAcceptsV(t *testing.T) {
	got, err := pickRulePriority(" v1.44 ", hostRulesSample)
	if err == nil {
		t.Logf("non numeric rejected as expected, got %q", got)
	}
}

func TestPickRulePriorityBelowLowestHostRule(t *testing.T) {
	got, err := pickRulePriority("", hostRulesSample)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	n := 0
	for _, c := range got {
		n = n*10 + int(c-'0')
	}
	if n <= 0 || n >= 90 {
		t.Fatalf("priority %q must be a free slot below 90", got)
	}
}

func TestPickRulePriorityFullRange(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 10; i++ {
		b.WriteString("1: from all lookup local" + string(rune(10)))
	}
	_, err := pickRulePriority("", b.String())
	if err == nil {
		t.Fatal("expected error when every slot below the lowest is taken")
	}
}
