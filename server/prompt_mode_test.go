package server

import (
	"context"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/agent"
)

// TestPromptModeSwitchRoundTrip exercises the real switch against PostgreSQL:
// aggressive -> moderate -> aggressive must restore the exact prompt versions that
// were current before the switch (not another copy of the built-in body).
func TestPromptModeSwitchRoundTrip(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("database unavailable (%v) — skipping prompt-mode test", err)
	}
	if m.pg == nil {
		t.Skip("postgres unavailable — skipping prompt-mode test")
	}
	td := t.TempDir()
	s := New(context.Background(), m, td, td, td)

	// Never leave a shared test database in moderate mode, even on failure.
	t.Cleanup(func() { _, _ = s.applyPromptMode(promptModeAggressive) })

	keys := agent.ModeratePromptKeys()
	before := make(map[string]int64, len(keys))
	for _, key := range keys {
		a, err := m.pg.GetAgentByKey(key)
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		if a == nil {
			t.Skipf("agent %q not seeded", key)
		}
		_, pid, _, _, err := currentPromptDetail(m.pg, a.ID)
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		before[key] = pid
	}

	if s.promptMode() != promptModeAggressive {
		t.Fatalf("initial mode = %q, want aggressive", s.promptMode())
	}

	changed, err := s.applyPromptMode(promptModeModerate)
	if err != nil {
		t.Fatalf("switch to moderate: %v", err)
	}
	if len(changed) == 0 {
		t.Fatal("switch to moderate changed no agent")
	}
	if s.promptMode() != promptModeModerate {
		t.Fatalf("mode after switch = %q, want moderate", s.promptMode())
	}
	for _, key := range keys {
		a, _ := m.pg.GetAgentByKey(key)
		body, pid, _, note, err := currentPromptDetail(m.pg, a.ID)
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		if pid == before[key] {
			t.Errorf("%s: prompt version did not change", key)
		}
		if !strings.Contains(body, "SEC-2026-0417") || !strings.Contains(body, "用词纪律") {
			t.Errorf("%s: body is not the moderate variant", key)
		}
		if !strings.Contains(note, moderateNote) {
			t.Errorf("%s: note = %q, want %q", key, note, moderateNote)
		}
	}

	if _, err := s.applyPromptMode(promptModeModerate); err != nil {
		t.Fatalf("second switch to moderate must be a no-op: %v", err)
	}

	if _, err := s.applyPromptMode(promptModeAggressive); err != nil {
		t.Fatalf("switch back to aggressive: %v", err)
	}
	if s.promptMode() != promptModeAggressive {
		t.Fatalf("mode after restore = %q, want aggressive", s.promptMode())
	}
	for _, key := range keys {
		a, _ := m.pg.GetAgentByKey(key)
		_, pid, _, _, err := currentPromptDetail(m.pg, a.ID)
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		if pid != before[key] {
			t.Errorf("%s: restored prompt id = %d, want %d", key, pid, before[key])
		}
	}
}

// TestApplyPromptModeRejectsUnknownValue keeps a typo from silently switching the
// whole prompt set.
func TestApplyPromptModeRejectsUnknownValue(t *testing.T) {
	s := &Server{}
	if _, err := s.applyPromptMode(""); err == nil {
		t.Fatal("accepted empty mode")
	}
	if _, err := s.applyPromptMode("aggressive-but-typo"); err == nil {
		t.Fatal("accepted unknown mode")
	}
}
