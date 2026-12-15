package server

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/traffic"
)

func TestCustomToolTargetParsesHostAndScheme(t *testing.T) {
	cases := []struct {
		rawURL string
		host   string
		scheme string
	}{
		{"https://api.example.com/v1/x?y=1", "api.example.com", "https"},
		{"http://api.example.com:8080/x", "api.example.com:8080", "http"},
		{"  HTTPS://API.EXAMPLE.COM/Path  ", "API.EXAMPLE.COM", "https"},
		{"http://[::1]:8787/api", "[::1]:8787", "http"},
	}
	for _, tc := range cases {
		host, scheme, err := customToolTarget(tc.rawURL)
		if err != nil {
			t.Errorf("customToolTarget(%q) error: %v", tc.rawURL, err)
			continue
		}
		if host != tc.host || scheme != tc.scheme {
			t.Errorf("customToolTarget(%q) = (%q, %q), want (%q, %q)", tc.rawURL, host, scheme, tc.host, tc.scheme)
		}
	}
}

func TestCustomToolTargetRejectsURLWithoutHost(t *testing.T) {
	for _, raw := range []string{"", "   ", "/relative/path", "??", "http://", "http:///onlypath"} {
		if _, _, err := customToolTarget(raw); err == nil {
			t.Errorf("customToolTarget(%q) accepted a URL with no host", raw)
		}
	}
}

func domainRule(kind, pattern string, port int) traffic.EgressBlacklistRule {
	return traffic.EgressBlacklistRule{
		ID: "test", Enabled: true, Kind: kind, Pattern: pattern, Port: port,
	}
}

func TestCustomToolEgressReasonBlocksGlobalDomainRule(t *testing.T) {
	rules := []traffic.EgressBlacklistRule{domainRule("domain", "blocked.example", 0)}

	reason := customToolEgressReason(rules, nil, "", "blocked.example", "https")
	if reason == "" {
		t.Fatal("exact domain rule did not block the destination")
	}
	if !strings.Contains(reason, "blocked.example") {
		t.Fatalf("reason does not name the destination: %q", reason)
	}

	if got := customToolEgressReason(rules, nil, "", "allowed.example", "https"); got != "" {
		t.Fatalf("unrelated host was blocked: %q", got)
	}
}

func TestCustomToolEgressReasonBlocksSuffixRule(t *testing.T) {
	rules := []traffic.EgressBlacklistRule{domainRule("suffix", "*.internal.test", 0)}

	for _, host := range []string{"internal.test", "a.internal.test", "deep.a.internal.test"} {
		if customToolEgressReason(rules, nil, "", host, "https") == "" {
			t.Errorf("suffix rule did not block %q", host)
		}
	}
	if got := customToolEgressReason(rules, nil, "", "notinternal.test", "https"); got != "" {
		t.Fatalf("suffix rule matched a non-suffix host: %q", got)
	}
}

func TestCustomToolEgressReasonHonoursPortScope(t *testing.T) {
	rules := []traffic.EgressBlacklistRule{domainRule("domain", "scoped.example", 8080)}

	if customToolEgressReason(rules, nil, "", "scoped.example:8080", "http") == "" {
		t.Error("port-scoped rule did not block the matching port")
	}
	if got := customToolEgressReason(rules, nil, "", "scoped.example:9090", "http"); got != "" {
		t.Fatalf("port-scoped rule blocked a different port: %q", got)
	}
}

func TestCustomToolEgressReasonIgnoresDisabledRules(t *testing.T) {
	rule := domainRule("domain", "blocked.example", 0)
	rule.Enabled = false

	if got := customToolEgressReason([]traffic.EgressBlacklistRule{rule}, nil, "", "blocked.example", "https"); got != "" {
		t.Fatalf("disabled rule blocked the destination: %q", got)
	}
}

func TestCustomToolEgressReasonAppliesTaskRules(t *testing.T) {
	called := 0
	var sawTaskID, sawHost string
	check := func(taskID, host, scheme string) (string, string) {
		called++
		sawTaskID, sawHost = taskID, host
		if taskID == "7" && host == "blocked.example" {
			return "task #7 intercept rule: denied by test", "blocked.example"
		}
		return "", ""
	}

	if got := customToolEgressReason(nil, check, "7", "blocked.example", "https"); got == "" {
		t.Fatal("task rule did not block the destination")
	}
	if called != 1 || sawTaskID != "7" || sawHost != "blocked.example" {
		t.Fatalf("task checker saw (taskID=%q host=%q calls=%d), want (7, blocked.example, 1)", sawTaskID, sawHost, called)
	}

	// A task checker that stays silent must not block.
	if got := customToolEgressReason(nil, check, "7", "allowed.example", "https"); got != "" {
		t.Fatalf("task checker blocked an unlisted host: %q", got)
	}

	// Without a task id the checker is not consulted (calls stays at 2).
	called = 0
	if got := customToolEgressReason(nil, check, "", "blocked.example", "https"); got != "" {
		t.Fatalf("checker blocked a call with no task id: %q", got)
	}
	if called != 0 {
		t.Fatalf("checker ran for a call with no task id (%d calls)", called)
	}
}

func TestCustomToolEgressReasonWithoutRulesAllows(t *testing.T) {
	if got := customToolEgressReason(nil, nil, "", "anything.example", "https"); got != "" {
		t.Fatalf("no rules blocked the destination: %q", got)
	}
}

func mustParseURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	return u
}

func TestCustomToolRedirectGuardAllowsCleanHop(t *testing.T) {
	guard := customToolRedirectGuard(func(string) string { return "" })
	if err := guard(&http.Request{URL: mustParseURL(t, "http://ok.example/path")}, nil); err != nil {
		t.Fatalf("allowed hop rejected: %v", err)
	}
}

func TestCustomToolRedirectGuardBlocksHop(t *testing.T) {
	guard := customToolRedirectGuard(func(u string) string {
		if strings.Contains(u, "blocked.example") {
			return "目标 blocked.example 被出站黑名单拦截"
		}
		return ""
	})
	err := guard(&http.Request{URL: mustParseURL(t, "http://blocked.example/x")}, nil)
	if err == nil {
		t.Fatal("guard allowed a redirect to a blocked host")
	}
	if !strings.Contains(err.Error(), "blocked.example") {
		t.Fatalf("error does not name the blocked host: %v", err)
	}
}

func TestCustomToolRedirectGuardCapsHops(t *testing.T) {
	guard := customToolRedirectGuard(func(string) string { return "" })
	req := &http.Request{URL: mustParseURL(t, "http://ok.example/")}
	via := make([]*http.Request, maxCustomToolRedirects)
	if err := guard(req, via); err == nil {
		t.Fatalf("guard followed %d redirects without stopping", maxCustomToolRedirects)
	}
}
