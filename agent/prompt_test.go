package agent

import (
	"strings"
	"testing"
)

func TestRenderSystemOverrideAndFallback(t *testing.T) {
	t.Cleanup(func() {
		PromptOverride = nil
		ProhibitedTargetsEnabled = nil
		OpsecEnabled = nil
	})
	ProhibitedTargetsEnabled = nil
	OpsecEnabled = nil
	wantSuffix := "\n\n" + prohibitedTargetsPromptBlock

	// no override → built-in default + mandatory prohibited-targets red line
	PromptOverride = nil
	if got := renderSystem("planner", "DEFAULT", PlannerVars{Goal: "g"}); got != "DEFAULT"+wantSuffix {
		t.Fatalf("no override should give default + compliance tail, got %q", got)
	}

	// override → rendered with vars + mandatory prohibited-targets red line
	PromptOverride = func(k string) (string, bool) {
		if k == "planner" {
			return "目标:{{.Goal}} 范围:{{.Scope}}", true
		}
		return "", false
	}
	if got := renderSystem("planner", "DEFAULT", PlannerVars{Goal: "拿下X", Scope: "*.x.com"}); got != "目标:拿下X 范围:*.x.com"+wantSuffix {
		t.Fatalf("override render: %q", got)
	}

	// override referencing a non-catalog var → execution error → fallback to default
	PromptOverride = func(k string) (string, bool) { return "{{.NotInCatalog}}", true }
	if got := renderSystem("planner", "DEFAULT", PlannerVars{Goal: "x"}); got != "DEFAULT"+wantSuffix {
		t.Fatalf("bad var should fall back to default + compliance tail, got %q", got)
	}

	// full plannerSystem path: DB body [A] is honored, then the code-owned tail
	// [C] (中间产物输出规约) is ALWAYS appended — editing the body can't drop it.
	PromptOverride = func(k string) (string, bool) { return "PLANNER {{.Goal}}", true }
	got := plannerSystem("拿下X", "/data", "/data")
	if !strings.HasPrefix(got, "PLANNER 拿下X") {
		t.Fatalf("plannerSystem body not honored: %q", got)
	}
	if !strings.Contains(got, "中间产物输出规约") || !strings.Contains(got, "/data") {
		t.Fatalf("plannerSystem missing code-owned artifact tail: %q", got)
	}

	// worker dual-text via {{if .ProxyAddr}} in a user template, plus the code tail:
	// [B] trafficTool present only when RECORDING (caCert set — the MITM is on, so
	// the traffic_* tools exist), [C] artifact spec always present. The trafficTool
	// block is gated on the CA (arg 2), NOT on ProxyAddr — a global egress proxy
	// with capture off routes traffic but records nothing.
	PromptOverride = func(k string) (string, bool) {
		return "{{if .ProxyAddr}}走代理 {{.ProxyAddr}}{{else}}手动{{end}}", true
	}
	recording := workerSystem("127.0.0.1:8080", "/ca.pem", "/data", "/data", 0)
	if !strings.HasPrefix(recording, "走代理 127.0.0.1:8080") {
		t.Fatalf("worker proxy branch body: %q", recording)
	}
	if !strings.Contains(recording, "traffic_search") {
		t.Fatalf("worker while recording should inject trafficTool: %q", recording)
	}
	if strings.Contains(recording, "traffic_refs") {
		t.Fatalf("worker bypassed shared optional evidence policy: %q", recording)
	}
	if !strings.Contains(recording, "中间产物输出规约") {
		t.Fatalf("worker missing artifact tail: %q", recording)
	}
	// Egress proxy set but capture OFF (no CA): the ProxyAddr template branch still
	// renders, but the trafficTool block must NOT — those tools are not registered.
	egressOnly := workerSystem("127.0.0.1:8080", "", "/data", "/data", 0)
	if !strings.HasPrefix(egressOnly, "走代理 127.0.0.1:8080") {
		t.Fatalf("worker egress-only branch body: %q", egressOnly)
	}
	if strings.Contains(egressOnly, "traffic_search") {
		t.Fatalf("worker without recording must NOT inject trafficTool: %q", egressOnly)
	}
	noProxy := workerSystem("", "", "/data", "/data", 0)
	if !strings.HasPrefix(noProxy, "手动") {
		t.Fatalf("worker no-proxy branch body: %q", noProxy)
	}
	if strings.Contains(noProxy, "traffic_search") {
		t.Fatalf("worker without proxy must NOT inject trafficTool: %q", noProxy)
	}
}

func TestProhibitedTargetsBlockToggle(t *testing.T) {
	t.Cleanup(func() {
		PromptOverride = nil
		ProhibitedTargetsEnabled = nil
		OpsecEnabled = nil
	})
	PromptOverride = func(string) (string, bool) { return "CUSTOM_BODY", true }
	OpsecEnabled = func() bool { return false }

	collectAll := func() []struct {
		name string
		got  string
	} {
		return []struct {
			name string
			got  string
		}{
			{"planner", plannerSystem("goal", "/data", "/work")},
			{"worker", workerSystem("", "", "/data", "/work", 0)},
			{"mainagent", mainAgentSystem("goal", "/data", "/work")},
			{"goals", goalsSystemPrompt("/data", true)},
			{"chat_pentest", chatSystem("pentest", "/data", "/work")},
			{"chat_custom", chatSystem("custom_agent", "/data", "/work")},
		}
	}

	// Default (nil hook) and explicit true both inject the compliance red line across all roles.
	for _, tc := range []struct {
		label string
		hook  func() bool
	}{
		{"nil_default", nil},
		{"enabled_true", func() bool { return true }},
	} {
		ProhibitedTargetsEnabled = tc.hook
		for _, role := range collectAll() {
			for _, want := range []string{"禁止目标红线", "*.gov", "*.edu", "*.mil", "*.int"} {
				if !strings.Contains(role.got, want) {
					t.Errorf("[%s] %s prompt missing %q", tc.label, role.name, want)
				}
			}
			if strings.Contains(role.got, "OPSEC 准则") {
				t.Errorf("[%s] %s prompt unexpectedly included opsec block when disabled", tc.label, role.name)
			}
		}
	}

	// Explicit false disables injection across all roles while leaving OPSEC independent.
	ProhibitedTargetsEnabled = func() bool { return false }
	for _, role := range collectAll() {
		if strings.Contains(role.got, "禁止目标红线") {
			t.Errorf("[disabled] %s prompt unexpectedly included prohibited targets block", role.name)
		}
	}

	OpsecEnabled = func() bool { return true }
	withOpsecOnly := workerSystem("", "", "/data", "/work", 0)
	if strings.Contains(withOpsecOnly, "禁止目标红线") || !strings.Contains(withOpsecOnly, "OPSEC 准则") {
		t.Fatalf("worker prompt with compliance disabled and opsec enabled should carry only opsec block")
	}

	ProhibitedTargetsEnabled = func() bool { return true }
	withBoth := workerSystem("", "", "/data", "/work", 0)
	if !strings.Contains(withBoth, "禁止目标红线") || !strings.Contains(withBoth, "OPSEC 准则") {
		t.Fatalf("worker prompt with both enabled must carry both compliance and opsec blocks")
	}
}
