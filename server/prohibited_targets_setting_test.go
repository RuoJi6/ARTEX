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

func TestProhibitedTargetsSettingRoundTrip(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	defer m.Close()

	oldVal, wasSet, _ := m.pg.GetSetting(settingProhibitedTargetsEnabled)
	oldHook := agent.ProhibitedTargetsEnabled
	t.Cleanup(func() {
		agent.ProhibitedTargetsEnabled = oldHook
		if wasSet {
			_ = m.pg.SetSetting(settingProhibitedTargetsEnabled, oldVal)
		} else {
			_, _ = m.pg.Exec("DELETE FROM settings WHERE key=$1", settingProhibitedTargetsEnabled)
		}
	})

	if _, err := m.pg.Exec("DELETE FROM settings WHERE key=$1", settingProhibitedTargetsEnabled); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := New(ctx, m, t.TempDir(), t.TempDir(), t.TempDir())

	// Unset in DB → defaults to true in both API response and agent hook.
	getRes := httptest.NewRecorder()
	s.getSettings(getRes, httptest.NewRequest(http.MethodGet, "/api/settings", nil))
	if getRes.Code != http.StatusOK {
		t.Fatalf("GET /api/settings status=%d body=%s", getRes.Code, getRes.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(getRes.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if v, ok := payload["prohibited_targets_enabled"].(bool); !ok || !v {
		t.Fatalf("default prohibited_targets_enabled=%#v, want true", payload["prohibited_targets_enabled"])
	}
	if agent.ProhibitedTargetsEnabled == nil || !agent.ProhibitedTargetsEnabled() {
		t.Fatalf("agent.ProhibitedTargetsEnabled should default to true")
	}

	// PUT false → persists false and disables agent hook.
	putOff := httptest.NewRecorder()
	s.putSettings(putOff, httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"prohibited_targets_enabled":false}`)))
	if putOff.Code != http.StatusOK {
		t.Fatalf("PUT false status=%d body=%s", putOff.Code, putOff.Body.String())
	}
	if err := json.Unmarshal(putOff.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if v, ok := payload["prohibited_targets_enabled"].(bool); !ok || v {
		t.Fatalf("after PUT false prohibited_targets_enabled=%#v, want false", payload["prohibited_targets_enabled"])
	}
	if agent.ProhibitedTargetsEnabled() {
		t.Fatalf("agent.ProhibitedTargetsEnabled should be false after PUT false")
	}

	// PUT true → restores true.
	putOn := httptest.NewRecorder()
	s.putSettings(putOn, httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"prohibited_targets_enabled":true}`)))
	if putOn.Code != http.StatusOK {
		t.Fatalf("PUT true status=%d body=%s", putOn.Code, putOn.Body.String())
	}
	if !agent.ProhibitedTargetsEnabled() {
		t.Fatalf("agent.ProhibitedTargetsEnabled should be true after PUT true")
	}
}
