package gate

import (
	"sync"
	"testing"
	"time"
)

func TestGetWithTypedNilStore(t *testing.T) {
	t.Cleanup(func() { SetStore(nil) })
	var s *memorySettings
	SetStore(s)
	if p := Get(); !p.Strict || !p.MCPRequireApproval || !p.FloorEnabled {
		t.Fatalf("expected defaults with a typed nil store: %+v", p)
	}
}

func TestGetWithExplicitEmptyOrigins(t *testing.T) {
	t.Cleanup(func() { SetStore(nil) })
	SetStore(&memorySettings{values: map[string]string{SettingConstraintOrigins: "[]"}})
	for range 2 {
		if got := Get().ConstraintOrigins; got == nil || len(got) != 0 {
			t.Fatalf("expected a non-nil empty list, got %#v", got)
		}
	}
}

type blockingSettings struct {
	*memorySettings
	started chan struct{}
	resume  chan struct{}
	once    sync.Once
}

func (s *blockingSettings) GetSetting(key string) (string, bool, error) {
	v, ok, err := s.memorySettings.GetSetting(key)
	if key == SettingTaskGateStrict {
		s.once.Do(func() {
			close(s.started)
			<-s.resume
		})
	}
	return v, ok, err
}

func TestGetRetriesAfterConcurrentInvalidate(t *testing.T) {
	t.Cleanup(func() { SetStore(nil) })
	s := &blockingSettings{
		memorySettings: &memorySettings{values: map[string]string{SettingTaskGateStrict: "false"}},
		started:        make(chan struct{}),
		resume:         make(chan struct{}),
	}
	SetStore(s)
	resume := sync.OnceFunc(func() { close(s.resume) })
	defer resume()
	result := make(chan Policy, 1)
	go func() { result <- Get() }()
	select {
	case <-s.started:
	case <-time.After(5 * time.Second):
		t.Fatal("settings read did not start")
	}
	s.mu.Lock()
	s.values[SettingTaskGateStrict] = "true"
	s.mu.Unlock()
	invalidated := make(chan struct{})
	go func() {
		Invalidate()
		close(invalidated)
	}()
	select {
	case <-invalidated:
	case <-time.After(5 * time.Second):
		t.Fatal("invalidation blocked behind the settings read")
	}
	resume()
	select {
	case p := <-result:
		if !p.Strict {
			t.Fatalf("in-flight Get returned the invalidated policy: %+v", p)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Get did not return after invalidation")
	}
}

type memorySettings struct {
	mu     sync.Mutex
	values map[string]string
	reads  int
}

func (m *memorySettings) GetSetting(key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reads++
	v, ok := m.values[key]
	return v, ok, nil
}

func TestGetDefaultsWithoutStore(t *testing.T) {
	SetStore(nil)
	p := Get()
	if !p.Strict || p.MaterialFilter || !p.MCPRequireApproval {
		t.Fatalf("unexpected enabled defaults: %+v", p)
	}
	if p.NoProgressTrip != 3 || p.JudgePolicy != "strict" || !p.FloorEnabled {
		t.Fatalf("unexpected defaults: %+v", p)
	}
	if len(p.ConstraintOrigins) != 3 || p.ConstraintOrigins[0] != "human" {
		t.Fatalf("unexpected origins: %#v", p.ConstraintOrigins)
	}
}

func TestGetReadsSettingsAndCaches(t *testing.T) {
	s := &memorySettings{values: map[string]string{
		SettingTaskGateStrict:       "true",
		SettingMaterialIntentFilter: "1",
		SettingNoProgressTrip:       "0",
		SettingConstraintOrigins:    `["human","operator"]`,
		SettingMCPRequireApproval:   "true",
		SettingJudgePolicy:          "strict",
	}}
	SetStore(s)
	p := Get()
	if !p.Strict || !p.MaterialFilter || !p.MCPRequireApproval || p.JudgePolicy != "strict" || p.NoProgressTrip != 1 {
		t.Fatalf("settings not applied: %+v", p)
	}
	p.ConstraintOrigins[0] = "mutated"
	_ = Get()
	s.mu.Lock()
	reads := s.reads
	s.mu.Unlock()
	if reads != 6 {
		t.Fatalf("expected one read per setting, got %d", reads)
	}
	if got := Get().ConstraintOrigins[0]; got != "human" {
		t.Fatalf("cached policy leaked slice mutation: %q", got)
	}
}

func TestInvalidateReloadsAndFloorCannotBeDisabled(t *testing.T) {
	s := &memorySettings{values: map[string]string{SettingTaskGateStrict: "false", "command_floor_enabled": "false"}}
	SetStore(s)
	if p := Get(); p.Strict || !p.FloorEnabled {
		t.Fatalf("initial policy: %+v", p)
	}
	s.mu.Lock()
	s.values[SettingTaskGateStrict] = "true"
	s.mu.Unlock()
	if Get().Strict {
		t.Fatal("policy changed before invalidation")
	}
	Invalidate()
	if p := Get(); !p.Strict || !p.FloorEnabled {
		t.Fatalf("policy did not reload: %+v", p)
	}
}
