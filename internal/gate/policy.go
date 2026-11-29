package gate

import (
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	SettingTaskGateStrict       = "task_gate_strict"
	SettingMaterialIntentFilter = "gate_material_intent_filter"
	SettingNoProgressTrip       = "gate_no_progress_trip"
	SettingConstraintOrigins    = "constraints_inject_origins"
	SettingMCPRequireApproval   = "mcp_tool_require_approval"
	SettingJudgePolicy          = "llm_judge_policy"
)

const policyCacheTTL = 5 * time.Second

// SettingsStore is the small part of db.DB needed by the policy engine.
// Keeping this interface here avoids coupling callers and makes the cache testable.
type SettingsStore interface {
	GetSetting(key string) (value string, ok bool, err error)
}

type Policy struct {
	Strict             bool
	MaterialFilter     bool
	NoProgressTrip     int
	ConstraintOrigins  []string
	MCPRequireApproval bool
	JudgePolicy        string
	FloorEnabled       bool
}

var (
	mu         sync.RWMutex
	refreshMu  sync.Mutex
	store      SettingsStore
	cached     *Policy
	cachedAt   time.Time
	generation uint64
)

// SetStore installs the process-wide settings source used by Get. It also
// invalidates the cached policy so a newly opened database is observed at once.
// Nil stores, including nil pointers, use the built-in defaults.
func SetStore(s SettingsStore) {
	v := reflect.ValueOf(s)
	if v.Kind() == reflect.Ptr && v.IsNil() {
		s = nil
	}
	mu.Lock()
	store = s
	cached = nil
	cachedAt = time.Time{}
	generation++
	mu.Unlock()
}

// Configure is an alias for SetStore for startup wiring.
func Configure(s SettingsStore) { SetStore(s) }

// Invalidate forces the next Get call to reread settings.
func Invalidate() {
	mu.Lock()
	cached = nil
	cachedAt = time.Time{}
	generation++
	mu.Unlock()
}

// Get returns the current policy. Settings are reread at most once per five
// seconds. A missing or malformed setting uses the documented default.
func Get() Policy {
	mu.RLock()
	if cached != nil && time.Since(cachedAt) < policyCacheTTL {
		p := *cached
		mu.RUnlock()
		return clone(p)
	}
	mu.RUnlock()

	// Serialize refreshes while allowing Invalidate and SetStore to proceed
	// during a settings read.
	refreshMu.Lock()
	defer refreshMu.Unlock()
	for {
		mu.RLock()
		if cached != nil && time.Since(cachedAt) < policyCacheTTL {
			p := *cached
			mu.RUnlock()
			return clone(p)
		}
		s, gen := store, generation
		mu.RUnlock()

		p := load(s)
		mu.Lock()
		if gen != generation {
			mu.Unlock()
			continue
		}
		cached = &p
		cachedAt = time.Now()
		mu.Unlock()
		return clone(p)
	}
}

func defaults() Policy {
	return Policy{
		Strict:             true,
		MCPRequireApproval: true,
		NoProgressTrip:     3,
		ConstraintOrigins:  []string{"human", "goals", "system"},
		JudgePolicy:        "strict",
		FloorEnabled:       true,
	}
}

func load(s SettingsStore) Policy {
	p := defaults()
	if s == nil {
		return p
	}
	p.Strict = getBool(s, SettingTaskGateStrict, p.Strict)
	p.MaterialFilter = getBool(s, SettingMaterialIntentFilter, p.MaterialFilter)
	p.NoProgressTrip = getInt(s, SettingNoProgressTrip, p.NoProgressTrip)
	if p.NoProgressTrip < 1 {
		p.NoProgressTrip = 1
	}
	p.ConstraintOrigins = getOrigins(s, p.ConstraintOrigins)
	p.MCPRequireApproval = getBool(s, SettingMCPRequireApproval, p.MCPRequireApproval)
	if v, ok := get(s, SettingJudgePolicy); ok {
		v = strings.ToLower(strings.TrimSpace(v))
		if v == "strict" || v == "offensive" {
			p.JudgePolicy = v
		}
	}
	// The execution floor is deliberately not a UI setting.
	p.FloorEnabled = true
	return p
}

func get(s SettingsStore, key string) (string, bool) {
	v, ok, err := s.GetSetting(key)
	if err != nil || !ok {
		return "", false
	}
	return v, true
}

func getBool(s SettingsStore, key string, def bool) bool {
	v, ok := get(s, key)
	if !ok {
		return def
	}
	parsed, err := strconv.ParseBool(strings.TrimSpace(v))
	if err != nil {
		return def
	}
	return parsed
}

func getInt(s SettingsStore, key string, def int) int {
	v, ok := get(s, key)
	if !ok {
		return def
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return def
	}
	return n
}

func getOrigins(s SettingsStore, def []string) []string {
	v, ok := get(s, SettingConstraintOrigins)
	if !ok {
		return def
	}
	var origins []string
	if json.Unmarshal([]byte(v), &origins) == nil {
		if origins == nil { // JSON null uses the default.
			return def
		}
	} else {
		origins = nil
		for _, item := range strings.Split(v, ",") {
			if item = strings.TrimSpace(item); item != "" {
				origins = append(origins, item)
			}
		}
		if len(origins) == 0 {
			return def
		}
	}
	for i := range origins {
		origins[i] = strings.TrimSpace(origins[i])
	}
	return origins
}

func clone(p Policy) Policy {
	p.ConstraintOrigins = slices.Clone(p.ConstraintOrigins)
	return p
}
