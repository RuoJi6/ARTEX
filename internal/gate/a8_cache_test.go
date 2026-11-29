package gate

import "testing"

// A8（设计 §4 验收）——settings 改完必须"下一次调用就生效"，不能等重启。
// 这里验证的是 API 路径依赖的两个行为：缓存命中不重读、Invalidate 立即丢弃缓存。
func TestInvalidateMakesNewSettingsVisibleImmediately(t *testing.T) {
	t.Cleanup(func() { SetStore(nil) })
	store := &memorySettings{values: map[string]string{SettingTaskGateStrict: "true"}}
	SetStore(store)
	Invalidate()

	if !Get().Strict {
		t.Fatal("初始应为严格模式")
	}
	// 直接改底层 settings（相当于 SQL 直改）：缓存期内仍应返回旧值。
	store.set(SettingTaskGateStrict, "false")
	if !Get().Strict {
		t.Fatal("缓存期内不应重读 settings（应仍为严格模式）")
	}
	// PUT /api/settings 的路径：写库 + Invalidate → 下一次调用立刻生效。
	Invalidate()
	if Get().Strict {
		t.Fatal("Invalidate 之后应立即读到新值")
	}
}

// 迁移会写多条 settings；SetStore 也要让旧缓存立即失效（启动期接线顺序无关）。
func TestSetStoreResetsCache(t *testing.T) {
	t.Cleanup(func() { SetStore(nil) })
	SetStore(&memorySettings{values: map[string]string{SettingJudgePolicy: "strict"}})
	if got := Get().JudgePolicy; got != "strict" {
		t.Fatalf("judge policy=%q", got)
	}
	SetStore(&memorySettings{values: map[string]string{SettingJudgePolicy: "offensive"}})
	if got := Get().JudgePolicy; got != "offensive" {
		t.Fatalf("换 store 后应立即读到新值，得到 %q", got)
	}
}

// set writes a setting under the store lock (tests would otherwise race with Get).
func (m *memorySettings) set(key, value string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.values == nil {
		m.values = map[string]string{}
	}
	m.values[key] = value
}
