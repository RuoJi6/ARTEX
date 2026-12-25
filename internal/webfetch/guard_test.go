package webfetch

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	actool "github.com/Autumn-27/norma/tool"
)

func resultText(res actool.Result) string {
	var b strings.Builder
	for _, c := range res.Content {
		b.WriteString(c.Text)
	}
	return b.String()
}

func guardedTool(cfg actool.WebFetchConfig, guard TargetGuard) actool.CoreTool {
	return NewGuarded(cfg, guard)
}

func blockedGuard(pattern string) TargetGuard {
	return func(_ context.Context, rawURL string) string {
		if strings.Contains(rawURL, pattern) {
			return "目标 " + pattern + " 被出站黑名单拦截"
		}
		return ""
	}
}

// The guard must refuse before any request leaves the process.
func TestTargetGuardBlocksBeforeRequest(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("<html><body>ok</body></html>"))
	}))
	defer srv.Close()

	tool := guardedTool(actool.WebFetchConfig{}, func(_ context.Context, rawURL string) string {
		return "blocked by policy"
	})
	res := callFetch(t, tool, srv.URL, false)

	if !res.IsError {
		t.Fatal("guarded fetch succeeded; expected a tool error")
	}
	if !strings.Contains(resultText(res), "blocked by policy") {
		t.Fatalf("error does not carry the reason: %q", resultText(res))
	}
	if hits.Load() != 0 {
		t.Fatalf("request reached the server %d times; the guard must run first", hits.Load())
	}
}

// A guard that stays silent must not change behaviour.
func TestTargetGuardAllowsWhenSilent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html><body>allowed</body></html>"))
	}))
	defer srv.Close()

	tool := guardedTool(actool.WebFetchConfig{}, func(context.Context, string) string { return "" })
	res := callFetch(t, tool, srv.URL, false)

	if res.IsError {
		t.Fatalf("allowed fetch failed: %q", resultText(res))
	}
	if !strings.Contains(resultText(res), "allowed") {
		t.Fatalf("body not returned: %q", resultText(res))
	}
}

// Without a guard the tool behaves exactly as before.
func TestNilGuardUnchanged(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html><body>plain</body></html>"))
	}))
	defer srv.Close()

	res := callFetch(t, New(actool.WebFetchConfig{}), srv.URL, false)
	if res.IsError {
		t.Fatalf("unguarded fetch failed: %q", resultText(res))
	}
}

// A redirect must be re-checked: the first hop is allowed, the second is not.
func TestTargetGuardBlocksRedirectHop(t *testing.T) {
	var targetHits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
		_, _ = w.Write([]byte("should not be reached"))
	}))
	defer target.Close()

	// The redirect points at a host the guard refuses. net/http runs
	// CheckRedirect before dialing the new URL, so the address never resolves.
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://blocked.example/secret", http.StatusFound)
	}))
	defer redirector.Close()

	guard := blockedGuard("blocked.example")
	tool := guardedTool(actool.WebFetchConfig{}, guard)
	res := callFetch(t, tool, redirector.URL, false)

	if !res.IsError {
		t.Fatal("redirect to a blocked host was followed")
	}
	if !strings.Contains(resultText(res), "blocked.example") {
		t.Fatalf("error does not name the blocked host: %q", resultText(res))
	}
	if targetHits.Load() != 0 {
		t.Fatalf("blocked target was reached %d times", targetHits.Load())
	}
}

// The redirect cap must match net/http's default rather than silently lifting it.
func TestGuardRedirectsCapsHops(t *testing.T) {
	guard := blockedGuard("never-matches")
	g := guardRedirects(guard)
	if g == nil {
		t.Fatal("guardRedirects returned nil for a non-nil guard")
	}
	req, err := http.NewRequest(http.MethodGet, "http://ok.example/", nil)
	if err != nil {
		t.Fatal(err)
	}
	via := make([]*http.Request, maxFetchRedirects)
	if err := g(req, via); err == nil {
		t.Fatalf("guard followed %d redirects without stopping", maxFetchRedirects)
	}
}

func TestGuardRedirectsNilGuard(t *testing.T) {
	if guardRedirects(nil) != nil {
		t.Fatal("nil guard must not install a CheckRedirect hook")
	}
}

// Sanity: the JSON contract the guard sees is the rendered url field.
func TestGuardSeesRenderedURL(t *testing.T) {
	var seen string
	tool := guardedTool(actool.WebFetchConfig{}, func(_ context.Context, rawURL string) string {
		seen = rawURL
		return "stop"
	})
	input, _ := json.Marshal(map[string]any{"url": "https://seen.example/path", "extract": false})
	_, _ = tool.Call(context.Background(), input, nil)
	if seen != "https://seen.example/path" {
		t.Fatalf("guard saw %q, want the request URL", seen)
	}
}
