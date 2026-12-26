package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/agent"
)

func TestXunjianLimitSettingsRoundTrip(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}

	oldScout, hadScout, _ := m.pg.GetSetting(settingXunjianScoutLimit)
	oldAttacker, hadAttacker, _ := m.pg.GetSetting(settingXunjianAttackerLimit)
	oldHook := agent.XunjianLimits
	t.Cleanup(func() {
		defer func() { _ = m.Close() }()
		agent.XunjianLimits = oldHook
		if hadScout {
			_ = m.pg.SetSetting(settingXunjianScoutLimit, oldScout)
		} else {
			_, _ = m.pg.Exec("DELETE FROM settings WHERE key=$1", settingXunjianScoutLimit)
		}
		if hadAttacker {
			_ = m.pg.SetSetting(settingXunjianAttackerLimit, oldAttacker)
		} else {
			_, _ = m.pg.Exec("DELETE FROM settings WHERE key=$1", settingXunjianAttackerLimit)
		}
	})

	if _, err := m.pg.Exec("DELETE FROM settings WHERE key IN ($1,$2)", settingXunjianScoutLimit, settingXunjianAttackerLimit); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := New(ctx, m, t.TempDir(), t.TempDir(), t.TempDir())

	getRes := httptest.NewRecorder()
	s.getSettings(getRes, httptest.NewRequest(http.MethodGet, "/api/settings", nil))
	if getRes.Code != http.StatusOK {
		t.Fatalf("GET /api/settings status=%d body=%s", getRes.Code, getRes.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(getRes.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if v, ok := payload["xunjian_scout_limit"].(float64); !ok || int(v) != 10 {
		t.Fatalf("default xunjian_scout_limit=%#v, want 10", payload["xunjian_scout_limit"])
	}
	if v, ok := payload["xunjian_attacker_limit"].(float64); !ok || int(v) != 30 {
		t.Fatalf("default xunjian_attacker_limit=%#v, want 30", payload["xunjian_attacker_limit"])
	}

	put := httptest.NewRecorder()
	s.putSettings(put, httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"xunjian_scout_limit":10,"xunjian_attacker_limit":20}`)))
	if put.Code != http.StatusOK {
		t.Fatalf("PUT status=%d body=%s", put.Code, put.Body.String())
	}
	if agent.XunjianLimits == nil {
		t.Fatal("agent.XunjianLimits not wired")
	}
	if sc, at := agent.XunjianLimits(); sc != 10 || at != 20 {
		t.Fatalf("limits=%d/%d, want 10/20", sc, at)
	}

	bad := httptest.NewRecorder()
	s.putSettings(bad, httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"xunjian_attacker_limit":0}`)))
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("PUT invalid status=%d, want 400", bad.Code)
	}
}

func TestXunjianExpandPromptBareTarget(t *testing.T) {
	s := &Server{}
	out := s.expandXunjianPrompt("cambodiapost.com.kh")
	if !strings.HasPrefix(out, "/xunjian full 全面评估 cambodiapost.com.kh") {
		t.Fatalf("expanded prompt missing header: %.120q", out)
	}
	if !strings.Contains(out, "/workspace/bin/queue_daemon.py") || !strings.Contains(out, "--sdir /workspace --skill-dir /workspace/.xunjian") {
		t.Fatalf("expanded prompt should use ARTEX workspace paths: %.300q", out)
	}
	if !strings.Contains(out, "scout10并发、attacker30并发（致命线索/CRITICAL 直通可另加 30 个 attacker，其余排队）") {
		t.Fatalf("limits placeholders not substituted: %.200q", out)
	}
	if strings.Contains(out, "{{") {
		t.Fatalf("unresolved placeholder in prompt")
	}
	for _, raw := range []string{"/xunjian full example.com", "全面评估 cambodiapost.com.kh", "hello world"} {
		if got := s.expandXunjianPrompt(raw); got != raw {
			t.Errorf("non-bare message %q should be unchanged, got %.80q", raw, got)
		}
	}
	if got := s.expandXunjianPrompt("1.2.3.4"); !strings.Contains(got, "全面评估 1.2.3.4") {
		t.Fatalf("IP target not expanded: %.80q", got)
	}
}

func TestXunjianRedLineTLDAndEgress(t *testing.T) {
	s := &Server{}
	for _, target := range []string{"example.cn", "sub.example.com.cn", "example.hk", "example.com.hk", "example.mo", "https://foo.hk/path", "xn--fiqs8s"} {
		if _, forbidden := s.xunjianTargetForbidden(target); !forbidden {
			t.Errorf("target %q should be forbidden", target)
		}
	}
	rules := hardcodedEgressRedLineRules()
	found := map[string]bool{}
	for _, r := range rules {
		if r.Kind == "suffix" && r.Enabled {
			found[r.Pattern] = true
		}
	}
	for _, want := range []string{"*.cn", "*.hk", "*.mo"} {
		if !found[want] {
			t.Errorf("hardcoded egress rule %q missing (have %v)", want, found)
		}
	}
}
