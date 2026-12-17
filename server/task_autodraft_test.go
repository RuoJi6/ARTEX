package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
)

func TestAutoDraftExtractTargetURL(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "email_same_domain_before_bare_host",
			in:   "测试账号 admin@portal.example.com 目标站点 portal.example.com/home",
			want: "https://portal.example.com/home",
		},
		{
			name: "dotted_email_localpart_before_bare_host",
			in:   "测试账号 alice.qa1@mail.example.org 密码 DemoPass_2026 目标 billing.example.com",
			want: "https://billing.example.com",
		},
		{
			name: "explicit_https_with_dotted_email",
			in:   "账号 john.doe@company.example.com https://app.example.org/login，请测试",
			want: "https://app.example.org/login",
		},
		{
			name: "skip_loopback_control_plane",
			in:   "http://127.0.0.1:8787/api/llm and target.example.net",
			want: "https://target.example.net",
		},
		{
			name: "only_email_no_target",
			in:   "联系邮箱 john.doe@mail.example.com 密码 123456",
			want: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := extractTargetURL(tc.in); got != tc.want {
				t.Fatalf("extractTargetURL(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestAutoDraftSameRegistrableDomain(t *testing.T) {
	cases := []struct {
		cand   string
		target string
		want   bool
	}{
		{"portal.example.com", "portal.example.com", true},
		{"api.example.com", "www.example.com", true},
		{"com", "www.example.com", false},
		{"co.uk", "app.corp.co.uk", false},
		{"evil.co.uk", "app.corp.co.uk", false},
		{"api.corp.co.uk", "app.corp.co.uk", true},
		{"github.io", "tenant.github.io", false},
		{"other.github.io", "tenant.github.io", false},
		{"sub.tenant.github.io", "tenant.github.io", true},
		{"93.184.216.34", "93.184.216.34", true},
		{"93.184.216.35", "93.184.216.34", false},
	}
	for _, tc := range cases {
		if got := isSameRegistrableDomain(tc.cand, tc.target); got != tc.want {
			t.Fatalf("isSameRegistrableDomain(%q, %q) = %v, want %v", tc.cand, tc.target, got, tc.want)
		}
	}
}

func TestAutoDraftCheckURLBlocksSSRF(t *testing.T) {
	var s Server
	blocked := []string{
		"http://127.0.0.1:8787/api/health",
		"http://127.0.0.1:9999/",
		"http://localhost/admin",
		"http://[::1]:8787/",
		"http://169.254.169.254/latest/meta-data/",
		"http://2130706433:8787/",
		"http://0.0.0.0/",
		"ftp://example.com/file",
	}
	for _, raw := range blocked {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("parse %q: %v", raw, err)
		}
		if err := s.checkAutoDraftURL(u); err == nil {
			t.Fatalf("expected %q to be blocked, got nil", raw)
		}
	}
	u, _ := url.Parse("https://example.com/home")
	if err := s.checkAutoDraftURL(u); err != nil {
		t.Fatalf("expected public URL allowed, got %v", err)
	}
}

func TestAutoDraftProbeRaceFree(t *testing.T) {
	t.Setenv(repeaterAllowLocalEnv, "1")
	t.Setenv("PLAYWRIGHT_BROWSERS_PATH", "/nonexistent-pw-for-unit-test")
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><head><title>App</title><script src="/_next/static/app.js"></script></head><body>Hi</body></html>`))
	})
	mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("User-agent: *\nDisallow: /admin"))
	})
	mux.HandleFunc("/openapi.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"openapi":"3.0.0"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	var s Server
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			info := s.probeTargetBaseline(context.Background(), srv.URL, "")
			if info == nil || info.StatusCode != 200 {
				t.Errorf("unexpected probe result: %+v", info)
				return
			}
			if info.RobotsTxt == "" || info.APIDocsHint == "" {
				t.Errorf("expected robots and openapi populated: %+v", info)
			}
		}()
	}
	wg.Wait()
}

func TestAutoDraftResolveProxyDirectAndCustom(t *testing.T) {
	var s Server
	got, err := s.resolveAutoDraftProxy(&ProxyRouteInput{Mode: "direct"})
	if err != nil || got != "" {
		t.Fatalf("direct mode expected empty proxy and nil err, got %q, %v", got, err)
	}
	got, err = s.resolveAutoDraftProxy(nil)
	if err != nil || got != "" {
		t.Fatalf("nil route expected empty proxy and nil err, got %q, %v", got, err)
	}
	got, err = s.resolveAutoDraftProxy(&ProxyRouteInput{
		Mode:     "proxy",
		ProxyURL: "socks5://user:pass@127.0.0.1:1080",
	})
	if err != nil || got != "socks5://user:pass@127.0.0.1:1080" {
		t.Fatalf("explicit proxy expected socks5 URL, got %q, %v", got, err)
	}
	if _, err := s.resolveAutoDraftProxy(&ProxyRouteInput{Mode: "proxy"}); err == nil {
		t.Fatalf("expected validation error for empty mode=proxy")
	}
}

func TestAutoDraftExtractJSONObject(t *testing.T) {
	raw := "```json\n{\"name\":\"Portal Assessment\",\"description\":\"Scope: portal.example.com\",\"goal\":[\"1. Auth check\",\"2. IDOR check\"],\"remark\":\"entry\",\"summary\":\"HTTP 200\"}\n```"
	fields, ok := extractJSONObject(raw)
	if !ok {
		t.Fatalf("expected extractJSONObject ok=true")
	}
	if fields["goal"] != "1. Auth check\n2. IDOR check" {
		t.Fatalf("unexpected goal join: %q", fields["goal"])
	}
}
