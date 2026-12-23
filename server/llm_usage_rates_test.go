package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"iter"
	"math"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/llmrec"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/transcript"
	"github.com/google/uuid"
)

func apTPSInt(v int) *int    { return &v }
func apTPSBool(v bool) *bool { return &v }

// apUsage builds one llm_usage fixture row. hasTiming=true writes the full new
// measurement shape; false leaves the new columns NULL (old/Jev-style row).
func apUsage(taskID string, expID int64, worker, session, model, profile string, input, output, ttft, latency int, hasTiming, streaming, final bool, finish, status string) *db.LLMUsage {
	u := &db.LLMUsage{
		TaskID: taskID, ExplorationID: expID, Worker: worker, Model: model, ProfileName: profile,
		InputTokens: input, OutputTokens: output, LatencyMs: latency, Status: status,
		SessionID: session,
	}
	if finish != "" {
		u.FinishKind = finish
	}
	if hasTiming {
		u.Streaming = apTPSBool(streaming)
		u.UsageFinal = apTPSBool(final)
		u.TTFTMs = apTPSInt(ttft)
	}
	return u
}

func apGetJSON(t *testing.T, h http.Handler, token, path string, out any) map[string]any {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s status=%d body=%s", path, rec.Code, rec.Body.String())
	}
	raw := rec.Body.Bytes()
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("GET %s invalid JSON (%v): %s", path, err, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("GET %s decode typed (%v): %s", path, err, raw)
		}
	}
	return obj
}

func apFloat(t *testing.T, name string, got *float64, want float64) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s = nil, want %v", name, want)
	}
	if math.Abs(*got-want) > 1e-9*math.Max(1, math.Abs(want)) {
		t.Fatalf("%s = %v, want %v", name, *got, want)
	}
}

func apFloatJSON(t *testing.T, name string, got any, want float64) {
	t.Helper()
	v, ok := got.(float64)
	if !ok {
		t.Fatalf("%s = %v (%T), want number %v", name, got, got, want)
	}
	if math.Abs(v-want) > 1e-9*math.Max(1, math.Abs(want)) {
		t.Fatalf("%s = %v, want %v", name, v, want)
	}
}

func apEqualRate(t *testing.T, label string, got, want db.RateStats) {
	t.Helper()
	if got.Samples != want.Samples || got.Attempts != want.Attempts || got.OutputTokens != want.OutputTokens || got.DecodeMs != want.DecodeMs ||
		got.TTFTSamples != want.TTFTSamples || got.E2ESamples != want.E2ESamples || got.E2EAllTimeSamples != want.E2EAllTimeSamples {
		t.Fatalf("%s counters=%+v, want %+v", label, got, want)
	}
	check := func(name string, g, w *float64) {
		t.Helper()
		if (g == nil) != (w == nil) {
			t.Fatalf("%s %s nil mismatch: got=%v want=%v", label, name, g, w)
		}
		if g != nil && math.Abs(*g-*w) > 1e-9*math.Max(1, math.Abs(*w)) {
			t.Fatalf("%s %s=%v, want %v", label, name, *g, *w)
		}
	}
	check("output_tps", got.OutputTPS, want.OutputTPS)
	check("p50_tps", got.P50TPS, want.P50TPS)
	check("p90_tps", got.P90TPS, want.P90TPS)
	check("ttft_p50_ms", got.TTFTP50Ms, want.TTFTP50Ms)
	check("ttft_p90_ms", got.TTFTP90Ms, want.TTFTP90Ms)
	check("ttft_avg_ms", got.TTFTAvgMs, want.TTFTAvgMs)
	check("e2e_tps", got.E2ETPS, want.E2ETPS)
	check("e2e_all_time_tps", got.E2EAllTimeTPS, want.E2EAllTimeTPS)
}

func apRate(samples, attempts, output, decode int, tps, p50, p90 float64, ttftSamples int, ttftP50, ttftP90, ttftAvg float64, e2eSamples, e2eOutput, e2eLat, e2eAllSamples, e2eAllOutput, e2eAllLat int) db.RateStats {
	s := db.RateStats{
		Samples: samples, Attempts: attempts, OutputTokens: output, DecodeMs: decode,
		TTFTSamples: ttftSamples, E2ESamples: e2eSamples, E2EAllTimeSamples: e2eAllSamples,
	}
	fp := func(v float64) *float64 { return &v }
	if samples > 0 {
		s.OutputTPS = fp(float64(tps))
		s.P50TPS = fp(float64(p50))
		s.P90TPS = fp(float64(p90))
	}
	if ttftSamples > 0 {
		s.TTFTP50Ms = fp(float64(ttftP50))
		s.TTFTP90Ms = fp(float64(ttftP90))
		s.TTFTAvgMs = fp(float64(ttftAvg))
	}
	if e2eSamples > 0 {
		s.E2ETPS = fp(float64(e2eOutput) * 1000 / float64(e2eLat))
	}
	if e2eAllSamples > 0 {
		s.E2EAllTimeTPS = fp(float64(e2eAllOutput) * 1000 / float64(e2eAllLat))
	}
	return s
}

// apAPIEnv starts a PG-backed manager + HTTP mux with a cancelled server context
// (no background engine work) and returns the DB, handler and a signed JWT.
func apAPIEnv(t *testing.T) (*Manager, http.Handler, string) {
	t.Helper()
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	t.Cleanup(func() { _ = m.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	td := t.TempDir()
	s := New(ctx, m, td, td, td)
	tok, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}
	return m, s.Handler(), tok
}

func apCreateConversation(t *testing.T, m *Manager, title string) *db.Conversation {
	t.Helper()
	c, err := m.pg.CreateConversation("reporter", title, nil)
	if err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	t.Cleanup(func() { _, _ = m.pg.Exec(`DELETE FROM conversations WHERE id=$1`, c.ID) })
	return c
}

// TestTokenRatesAndTaskAPIsPG exercises the three new/extended token-rate
// endpoints over real PostgreSQL rows: global /api/tokens/rates, task overview
// /api/llm/records/by-model (task_id-only per contract B) and task Sessions
// /api/exploration/tokens (task_id OR exploration_id rates + session mapping).
func TestTokenRatesAndTaskAPIsPG(t *testing.T) {
	m, h, tok := apAPIEnv(t)
	task, err := m.CreateTask("tps api task", "verify rate endpoints", nil, 0, 0)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	taskIDNum, err := strconv.ParseInt(task.ID, 10, 64)
	if err != nil {
		t.Fatalf("task id %q: %v", task.ID, err)
	}
	t.Cleanup(func() { _ = m.pg.DeleteTask(taskIDNum) })
	profile := "tps-api-" + uuid.NewString()
	t.Cleanup(func() { _, _ = m.pg.Exec(`DELETE FROM llm_usage WHERE profile_name=$1`, profile) })

	exp := task.ExpID
	mainSession := fmt.Sprintf("exp%d-main", exp)
	intent5Session := fmt.Sprintf("exp%d-worker-i5", exp)
	intent9Session := fmt.Sprintf("exp%d-worker-i9", exp)
	planSession := fmt.Sprintf("exp%d-planner", exp)

	rows := []*db.LLMUsage{
		// r1: main qualified, 100 output / decode 200ms → 500 tps.
		apUsage(task.ID, exp, "main", mainSession, "model-a", profile, 10, 100, 100, 300, true, true, true, db.FinishKindOK, "ok"),
		// r2: worker intent qualified, 200 / 500ms → 400 tps.
		apUsage(task.ID, exp, "worker", intent5Session, "model-b", profile, 20, 200, 100, 600, true, true, true, db.FinishKindOK, "ok"),
		// r3: judge on main's session, task-linked: aux in Sessions, normal row in by-model.
		apUsage(task.ID, exp, "judge", mainSession, "model-a", profile, 4, 30, 10, 100, true, true, true, db.FinishKindOK, "ok"),
		// r4: planner → plan, 50 / 100ms → 500 tps.
		apUsage(task.ID, exp, "planner", planSession, "model-b", profile, 5, 50, 50, 150, true, true, true, db.FinishKindOK, "ok"),
		// r5: old row in intent:9 → attempts + e2e all-time only.
		apUsage(task.ID, exp, "worker", intent9Session, "model-a", profile, 0, 60, 0, 200, false, false, false, "", "ok"),
	}
	for _, u := range rows {
		if err := m.pg.InsertLLMUsage(u); err != nil {
			t.Fatalf("insert usage row: %v", err)
		}
	}

	// Expected aggregate for the five rows (all share the unique profile).
	totalWant := apRate(4, 5, 380, 890, 380000.0/890.0, 450, 500, 4, 75, 100, 65, 4, 380, 1150, 5, 440, 1350)
	modelAWant := apRate(2, 3, 130, 290, 130000.0/290.0, 416.6666666666667, 483.3333333333333, 2, 55, 91, 55, 2, 130, 400, 3, 190, 600)
	modelBWant := apRate(2, 2, 250, 600, 250000.0/600.0, 450, 490, 2, 75, 95, 75, 2, 250, 750, 2, 250, 750)

	// --- GET /api/llm/records/by-model?task=... (contract B: task_id-only) ---
	var byModel struct {
		Models []struct {
			Model            string       `json:"model"`
			Calls            int          `json:"calls"`
			InputTokens      int          `json:"input_tokens"`
			OutputTokens     int          `json:"output_tokens"`
			CacheReadTokens  int          `json:"cache_read_tokens"`
			CacheWriteTokens int          `json:"cache_write_tokens"`
			Rate             db.RateStats `json:"rate"`
		} `json:"models"`
		Total db.RateStats `json:"total"`
	}
	byModelObj := apGetJSON(t, h, tok, "/api/llm/records/by-model?task="+task.ID, &byModel)
	if len(byModel.Models) != 2 {
		t.Fatalf("by-model returned %d models, want 2: %v", len(byModel.Models), byModelObj)
	}
	// Existing ordering: SUM(input+output) DESC → model-b (275) before model-a (204).
	if byModel.Models[0].Model != "model-b" || byModel.Models[1].Model != "model-a" {
		t.Fatalf("by-model order=%q,%q, want model-b,model-a", byModel.Models[0].Model, byModel.Models[1].Model)
	}
	mb, ma := byModel.Models[0], byModel.Models[1]
	if mb.Calls != 2 || mb.InputTokens != 25 || mb.OutputTokens != 250 || mb.CacheReadTokens != 0 || mb.CacheWriteTokens != 0 {
		t.Fatalf("model-b legacy fields=%+v", mb)
	}
	if ma.Calls != 3 || ma.InputTokens != 14 || ma.OutputTokens != 190 {
		t.Fatalf("model-a legacy fields=%+v", ma)
	}
	apEqualRate(t, "by-model model-b", mb.Rate, modelBWant)
	apEqualRate(t, "by-model model-a", ma.Rate, modelAWant)
	apEqualRate(t, "by-model total", byModel.Total, totalWant)
	// top-level total is RateStats, not the legacy TokenTotal shape.
	totalObj, _ := byModelObj["total"].(map[string]any)
	if _, ok := totalObj["samples"]; !ok {
		t.Fatalf("by-model total is not RateStats: %v", totalObj)
	}
	if _, ok := totalObj["calls"]; ok {
		t.Fatalf("by-model total unexpectedly has legacy calls field: %v", totalObj)
	}
	// Empty/archived task → empty models and zero/null total (all keys present).
	var emptyByModel struct {
		Models []json.RawMessage `json:"models"`
		Total  db.RateStats      `json:"total"`
	}
	apGetJSON(t, h, tok, "/api/llm/records/by-model?task=tps-missing-"+uuid.NewString(), &emptyByModel)
	if emptyByModel.Models == nil || len(emptyByModel.Models) != 0 || emptyByModel.Total.Samples != 0 || emptyByModel.Total.OutputTPS != nil {
		t.Fatalf("missing task by-model=%+v", emptyByModel)
	}

	// --- GET /api/exploration/tokens?task=... (rates: OR scope + session mapping) ---
	var tokensResp struct {
		Workers  []json.RawMessage `json:"workers"`
		Sessions []json.RawMessage `json:"sessions"`
		Total    map[string]any    `json:"total"`
		Rates    db.TaskRateStats  `json:"rates"`
	}
	tokensObj := apGetJSON(t, h, tok, "/api/exploration/tokens?task="+task.ID, &tokensResp)
	// Legacy token fields remain untouched (no activity result rows → empty/zero).
	if tokensResp.Workers == nil || len(tokensResp.Workers) != 0 || tokensResp.Sessions == nil || len(tokensResp.Sessions) != 0 {
		t.Fatalf("legacy token arrays changed: workers=%v sessions=%v", tokensResp.Workers, tokensResp.Sessions)
	}
	for _, legacyKey := range []string{"workers", "sessions", "total", "rates"} {
		if _, ok := tokensObj[legacyKey]; !ok {
			t.Errorf("exploration/tokens missing top-level %q: %v", legacyKey, tokensObj)
		}
	}
	apEqualRate(t, "sessions total", tokensResp.Rates.Total, totalWant)
	if len(tokensResp.Rates.Sessions) != 4 {
		t.Fatalf("rates.sessions keys=%v, want main:0,intent:5,intent:9,plan", tokensResp.Rates.Sessions)
	}
	sessionWants := map[string]db.RateStats{
		"main:0":   apRate(1, 1, 100, 200, 500, 500, 500, 1, 100, 100, 100, 1, 100, 300, 1, 100, 300),
		"intent:5": apRate(1, 1, 200, 500, 400, 400, 400, 1, 100, 100, 100, 1, 200, 600, 1, 200, 600),
		"plan":     apRate(1, 1, 50, 100, 500, 500, 500, 1, 50, 50, 50, 1, 50, 150, 1, 50, 150),
		"intent:9": apRate(0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 60, 200),
	}
	for key, want := range sessionWants {
		got, ok := tokensResp.Rates.Sessions[key]
		if !ok {
			t.Fatalf("rates.sessions missing key %q (got %v)", key, tokensResp.Rates.Sessions)
		}
		apEqualRate(t, "session "+key, got, want)
	}
	auxWant := apRate(1, 1, 30, 90, 30000.0/90.0, 30000.0/90.0, 30000.0/90.0, 1, 10, 10, 10, 1, 30, 100, 1, 30, 100)
	apEqualRate(t, "sessions aux (judge)", tokensResp.Rates.Aux, auxWant)
	// Total must reconcile with sessions + aux (attempts; the weighted sums only
	// include qualified rows, so compare samples/output/decode too).
	sumAttempts, sumSamples, sumOutput, sumDecode := tokensResp.Rates.Aux.Attempts, tokensResp.Rates.Aux.Samples, tokensResp.Rates.Aux.OutputTokens, tokensResp.Rates.Aux.DecodeMs
	for _, s := range tokensResp.Rates.Sessions {
		sumAttempts += s.Attempts
		sumSamples += s.Samples
		sumOutput += s.OutputTokens
		sumDecode += s.DecodeMs
	}
	if sumAttempts != tokensResp.Rates.Total.Attempts || sumSamples != tokensResp.Rates.Total.Samples ||
		sumOutput != tokensResp.Rates.Total.OutputTokens || sumDecode != tokensResp.Rates.Total.DecodeMs {
		t.Fatalf("sessions+aux do not reconcile with total: %d/%d %d/%d %d/%d %d/%d",
			sumAttempts, tokensResp.Rates.Total.Attempts, sumSamples, tokensResp.Rates.Total.Samples,
			sumOutput, tokensResp.Rates.Total.OutputTokens, sumDecode, tokensResp.Rates.Total.DecodeMs)
	}
	// aux must never leak into a visible session key.
	if _, ok := tokensResp.Rates.Sessions["aux"]; ok {
		t.Fatalf("aux leaked into sessions: %v", tokensResp.Rates.Sessions)
	}

	// Missing/unresolvable task still returns a complete zero rates block; sessions
	// is an empty JSON object, not null.
	missingObj := apGetJSON(t, h, tok, "/api/exploration/tokens?task=tps-missing-"+uuid.NewString(), nil)
	missingRates, ok := missingObj["rates"].(map[string]any)
	if !ok {
		t.Fatalf("missing task rates=%v", missingObj["rates"])
	}
	if sess, ok := missingRates["sessions"].(map[string]any); !ok || len(sess) != 0 {
		t.Fatalf("missing task rates.sessions=%v, want empty object", missingRates["sessions"])
	}
	for _, key := range []string{"total", "aux"} {
		obj, ok := missingRates[key].(map[string]any)
		if !ok || obj["samples"] != float64(0) || obj["attempts"] != float64(0) || obj["output_tps"] != nil {
			t.Fatalf("missing task rates.%s=%v", key, missingRates[key])
		}
	}

	// --- GET /api/tokens/rates (global + per-profile; weighted, not averaged) ---
	var globalResp struct {
		Rate      db.RateStats          `json:"rate"`
		ByProfile []db.ProfileRateStats `json:"by_profile"`
	}
	globalObj := apGetJSON(t, h, tok, "/api/tokens/rates", &globalResp)
	if _, ok := globalObj["rate"].(map[string]any); !ok {
		t.Fatalf("tokens/rates missing rate object: %v", globalObj)
	}
	names := make([]string, 0, len(globalResp.ByProfile))
	var ours *db.RateStats
	for i := range globalResp.ByProfile {
		p := &globalResp.ByProfile[i]
		names = append(names, p.ProfileName)
		if p.ProfileName == profile {
			ours = &p.Rate
		}
	}
	if !sort.StringsAreSorted(names) {
		t.Fatalf("by_profile not sorted by profile_name: %v", names)
	}
	if ours == nil {
		t.Fatalf("global by_profile missing unique profile %q", profile)
	}
	apEqualRate(t, "global by_profile "+profile, *ours, totalWant)
	if globalResp.Rate.Attempts < 5 || globalResp.Rate.Samples < 4 || globalResp.Rate.OutputTokens < 380 || globalResp.Rate.DecodeMs < 890 {
		t.Fatalf("global rate=%+v, want at least the five fixture rows", globalResp.Rate)
	}
	// Global TPS is the weighted ratio of its own sums, never a mean of profiles.
	if globalResp.Rate.OutputTPS == nil || globalResp.Rate.DecodeMs <= 0 {
		t.Fatalf("global output_tps missing: %+v", globalResp.Rate)
	}
	apFloat(t, "global weighted tps", globalResp.Rate.OutputTPS, float64(globalResp.Rate.OutputTokens)*1000/float64(globalResp.Rate.DecodeMs))
}

// TestConversationMessagesRateAPIPG verifies both branches of
// GET /api/conversations/{id}/messages (history and ?since incremental) carry
// the conversation-scoped rate, with worker-empty filtering (judge excluded) and
// zero/null stats when there are no rows.
func TestConversationMessagesRateAPIPG(t *testing.T) {
	m, h, tok := apAPIEnv(t)
	conv := apCreateConversation(t, m, "tps chat rate")
	emptyConv := apCreateConversation(t, m, "tps chat empty")
	profile := "tps-chat-" + uuid.NewString()
	t.Cleanup(func() { _, _ = m.pg.Exec(`DELETE FROM llm_usage WHERE profile_name=$1`, profile) })

	session := fmt.Sprintf("conv-%d", conv.ID)
	// Chat row (worker empty) qualified: 100 output / decode 200ms → 500 tps.
	if err := m.pg.InsertLLMUsage(apUsage("", 0, "", session, "m", profile, 5, 100, 20, 220, true, true, true, db.FinishKindOK, "ok")); err != nil {
		t.Fatal(err)
	}
	// Chat old row (worker empty): attempts + all-time e2e only.
	if err := m.pg.InsertLLMUsage(apUsage("", 0, "", session, "m", profile, 0, 50, 0, 150, false, false, false, "", "ok")); err != nil {
		t.Fatal(err)
	}
	// Judge in the same conversation session: must be excluded from chat rate.
	if err := m.pg.InsertLLMUsage(apUsage("", 0, "judge", session, "m", profile, 3, 30, 10, 100, true, true, true, db.FinishKindOK, "ok")); err != nil {
		t.Fatal(err)
	}
	// A different conversation's chat row must not leak in.
	otherSession := fmt.Sprintf("conv-%d", emptyConv.ID)
	if err := m.pg.InsertLLMUsage(apUsage("", 0, "", otherSession, "m", profile, 1, 999, 10, 1000, true, true, true, db.FinishKindOK, "ok")); err != nil {
		t.Fatal(err)
	}
	// Remove that row again so emptyConv is genuinely row-less (the test above
	// only proves the session predicate excludes conv-<other> from conv's rate).
	if _, err := m.pg.Exec(`DELETE FROM llm_usage WHERE profile_name=$1 AND session_id=$2`, profile, otherSession); err != nil {
		t.Fatal(err)
	}

	wantRate := apRate(1, 2, 100, 200, 500, 500, 500, 1, 20, 20, 20, 1, 100, 220, 2, 150, 370)
	type convResp struct {
		Items   []json.RawMessage `json:"items"`
		Cursor  any               `json:"cursor"`
		Running bool              `json:"running"`
		HasMore *bool             `json:"hasMore"`
		Rate    db.RateStats      `json:"rate"`
	}
	for _, path := range []string{
		fmt.Sprintf("/api/conversations/%d/messages", conv.ID),
		fmt.Sprintf("/api/conversations/%d/messages?since=0", conv.ID),
	} {
		var resp convResp
		obj := apGetJSON(t, h, tok, path, &resp)
		for _, key := range []string{"items", "cursor", "running", "hasMore", "rate"} {
			if _, ok := obj[key]; !ok {
				t.Errorf("%s missing %q: %v", path, key, obj)
			}
		}
		if resp.Items == nil || len(resp.Items) != 0 {
			t.Fatalf("%s items=%v, want empty array", path, resp.Items)
		}
		if resp.Running {
			t.Fatalf("%s running=true, want false", path)
		}
		apEqualRate(t, "messages rate "+path, resp.Rate, wantRate)
	}

	// Conversation with no metered rows: rate key exists with all-null stats.
	emptyObj := apGetJSON(t, h, tok, fmt.Sprintf("/api/conversations/%d/messages", emptyConv.ID), nil)
	rateObj, ok := emptyObj["rate"].(map[string]any)
	if !ok {
		t.Fatalf("empty conversation messages missing rate object: %v", emptyObj)
	}
	for _, key := range []string{"samples", "attempts", "output_tokens", "decode_ms", "ttft_samples", "e2e_samples", "e2e_all_time_samples"} {
		if rateObj[key] != float64(0) {
			t.Errorf("empty conversation rate.%s=%v, want 0", key, rateObj[key])
		}
	}
	for _, key := range []string{"output_tps", "p50_tps", "p90_tps", "ttft_p50_ms", "ttft_p90_ms", "ttft_avg_ms", "e2e_tps", "e2e_all_time_tps"} {
		if v, exists := rateObj[key]; !exists || v != nil {
			t.Errorf("empty conversation rate.%s=%v (exists=%v), want null", key, v, exists)
		}
	}
}

// TestTokenRatesNilPG covers the no-database fallback shapes: endpoints still
// return the new fields (rate + empty arrays), not undefined/missing keys.
func TestTokenRatesNilPG(t *testing.T) {
	s := &Server{m: &Manager{}}

	rec := httptest.NewRecorder()
	s.pgTokenRates(rec, httptest.NewRequest(http.MethodGet, "/api/tokens/rates", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("pgTokenRates status=%d", rec.Code)
	}
	var global struct {
		Rate      db.RateStats          `json:"rate"`
		ByProfile []db.ProfileRateStats `json:"by_profile"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &global); err != nil {
		t.Fatalf("decode global: %v (%s)", err, rec.Body.String())
	}
	if global.ByProfile == nil || len(global.ByProfile) != 0 || global.Rate.Attempts != 0 || global.Rate.OutputTPS != nil {
		t.Fatalf("nil-pg global rates=%+v", global)
	}

	rec = httptest.NewRecorder()
	s.pgTokenByModel(rec, httptest.NewRequest(http.MethodGet, "/api/llm/records/by-model?task=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("pgTokenByModel status=%d", rec.Code)
	}
	var byModel struct {
		Models []json.RawMessage `json:"models"`
		Total  db.RateStats      `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &byModel); err != nil {
		t.Fatalf("decode by-model: %v (%s)", err, rec.Body.String())
	}
	if byModel.Models == nil || len(byModel.Models) != 0 || byModel.Total.Attempts != 0 || byModel.Total.OutputTPS != nil {
		t.Fatalf("nil-pg by-model=%+v", byModel)
	}
}

// TestNewManagerFailsOnLLMUsageMigrationErrorPG runs NewManager against a fresh
// scratch database where llm_usage is a view (so the idempotent ALTER/index
// migration fails). Startup must return an error instead of continuing to run
// against a table that cannot accept the new explicit-column INSERT.
func TestNewManagerFailsOnLLMUsageMigrationErrorPG(t *testing.T) {
	base, _, err := db.DSN()
	if err != nil {
		t.Skipf("no database config (%v)", err)
	}
	name := fmt.Sprintf("artex_tps_migfail_%d", time.Now().UnixNano())
	dsn := scratchDSN(t, base, name)

	// Let db.Open create the database + base schema, then occupy llm_usage with a
	// view. Open itself never calls EnsureLLMUsageTable.
	pg, err := db.Open(dsn)
	if err != nil {
		t.Skipf("cannot create scratch database (%v) — skipping", err)
	}
	if _, err := pg.Exec(`CREATE VIEW llm_usage AS SELECT 1::bigint AS id`); err != nil {
		_ = pg.Close()
		t.Fatalf("create conflicting view: %v", err)
	}
	if err := pg.Close(); err != nil {
		t.Fatalf("close scratch db: %v", err)
	}

	t.Setenv("ARTEX_PG_DSN", dsn)
	m, err := NewManager(t.TempDir(), "")
	if err == nil {
		if m != nil {
			_ = m.Close()
		}
		t.Fatal("NewManager succeeded with an un-migratable llm_usage; migration error must be fatal")
	}
	if m != nil {
		t.Fatalf("NewManager returned non-nil manager alongside error: %v", err)
	}
	if !containsAll(err.Error(), "llm_usage", "ensure") {
		t.Fatalf("NewManager error=%q, want wrapped ensure llm_usage failure", err)
	}
	t.Logf("NewManager failed fast: %v", err)
}

func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		found := false
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// keep database/sql imported for scratch DSN helpers referenced from sibling
// test files even if this file's direct references change.
var _ = sql.ErrNoRows

// apMismatchedTask creates a task whose registry id differs from its exploration
// id (real installs have independent sequences; failed task transactions and
// standalone explorations can also make them diverge). Extra standalone
// explorations advance the exploration sequence before each attempt; a retry
// after an equal-id collision is enough to guarantee divergence.
func apMismatchedTask(t *testing.T, m *Manager) *Task {
	t.Helper()
	for attempt := 0; attempt < 3; attempt++ {
		extraExp, err := m.pg.CreateExploration("tps scope divergence", "advance exploration id sequence")
		if err != nil {
			t.Fatalf("create extra exploration: %v", err)
		}
		extraExpID := extraExp
		t.Cleanup(func() { _, _ = m.pg.Exec(`DELETE FROM explorations WHERE id=$1`, extraExpID) })
		task, err := m.CreateTask("tps mismatched ids", "verify unified task scope", nil, 0, 0)
		if err != nil {
			t.Fatalf("create task: %v", err)
		}
		taskIDNum, err := strconv.ParseInt(task.ID, 10, 64)
		if err != nil {
			t.Fatalf("task id %q: %v", task.ID, err)
		}
		t.Cleanup(func() { _ = m.pg.DeleteTask(taskIDNum) })
		if task.ID != fmt.Sprintf("%d", task.ExpID) {
			return task
		}
		// Equal ids: drop this task and retry (the next attempt advances the
		// exploration sequence one further, so the difference becomes non-zero).
		_ = m.pg.DeleteTask(taskIDNum)
	}
	t.Fatal("could not create a task with task id != exploration id")
	return nil
}

// TestTaskScopeConsistencyAPIWithMismatchedIDsPG proves the task-overview
// by-model response and the Sessions rates response use the same task OR
// exploration scope when tasks.id != exploration_id. It includes a recorder
// fallback row (task_id = parsed exploration id, no explicit WithTaskID) and a
// row matching only through exploration_id; both APIs must cover all six
// in-scope rows, with identical attempts/samples/output/decode.
func TestTaskScopeConsistencyAPIWithMismatchedIDsPG(t *testing.T) {
	m, h, tok := apAPIEnv(t)
	task := apMismatchedTask(t, m)
	profile := "tps-scope-" + uuid.NewString()
	t.Cleanup(func() { _, _ = m.pg.Exec(`DELETE FROM llm_usage WHERE profile_name=$1`, profile) })

	exp := task.ExpID
	otherExp := exp + 1
	missingExp := exp + 1000
	missingTask := "tps-missing-task-" + uuid.NewString()
	otherTask := "tps-other-task-" + uuid.NewString()
	fallbackTaskID := fmt.Sprintf("%d", exp) // what Recorder writes without explicit WithTaskID
	if fallbackTaskID == task.ID {
		t.Fatalf("precondition: task id %q must differ from exploration id %d", task.ID, exp)
	}
	mainSession := fmt.Sprintf("exp%d-main", exp)
	intentSession := fmt.Sprintf("exp%d-worker-i5", exp)
	plannerSession := fmt.Sprintf("exp%d-planner", exp)
	oldIntentSession := fmt.Sprintf("exp%d-worker-i9", exp)
	otherExpGoals := fmt.Sprintf("exp%d-goals", otherExp)
	otherExpMain := fmt.Sprintf("exp%d-main", otherExp)

	rows := []*db.LLMUsage{
		// r1: task_id + exploration both match; main qualified 500 tps.
		apUsage(task.ID, exp, "main", mainSession, "m1", profile, 10, 100, 100, 300, true, true, true, db.FinishKindOK, "ok"),
		// r2: judge row recorded before task context was available: task_id is the
		// parsed exploration id (fallbackTaskID != task.ID), exploration_id matches.
		// Only the OR scope includes it; judge on main's session → aux.
		apUsage(fallbackTaskID, exp, "judge", mainSession, "m2", profile, 4, 30, 10, 100, true, true, true, db.FinishKindOK, "ok"),
		// r3: task_id + exploration match; worker intent qualified 400 tps.
		apUsage(task.ID, exp, "worker", intentSession, "m1", profile, 20, 200, 100, 600, true, true, true, db.FinishKindOK, "ok"),
		// r4: unrelated task_id but exploration_id matches; planner → plan; m2.
		// Only the OR scope includes it.
		apUsage(otherTask, exp, "planner", plannerSession, "m2", profile, 5, 50, 50, 150, true, true, true, db.FinishKindOK, "ok"),
		// r5: task_id matches, but exploration/session belongs to another exp;
		// goals on exp<otherExp>-goals → aux (mapping is scoped to task expansion id).
		apUsage(task.ID, otherExp, "goals", otherExpGoals, "m1", profile, 4, 40, 40, 140, true, true, true, db.FinishKindOK, "ok"),
		// r6: unrelated task + exploration → out of scope for both APIs.
		apUsage(otherTask, otherExp, "worker", otherExpMain, "m1", profile, 99, 999, 100, 1000, true, true, true, db.FinishKindOK, "ok"),
		// r7: task_id + exploration match, old row → attempts only.
		apUsage(task.ID, exp, "worker", oldIntentSession, "m1", profile, 0, 60, 0, 200, false, false, false, "", "ok"),
	}
	for _, u := range rows {
		if err := m.pg.InsertLLMUsage(u); err != nil {
			t.Fatalf("insert scope fixture: %v", err)
		}
	}
	// r8 belongs to a truly missing task (resolvable to no exploration): the
	// by-model handler must fall back to task_id-only and still return it.
	if err := m.pg.InsertLLMUsage(apUsage(missingTask, missingExp, "worker", fmt.Sprintf("exp%d-worker-i1", missingExp), "m-missing", profile, 3, 10, 5, 50, true, true, true, db.FinishKindOK, "ok")); err != nil {
		t.Fatalf("insert missing-task fixture: %v", err)
	}

	// Scoped expectations: r1,r2,r3,r4,r5,r7 = 6 attempts, 5 qualified samples.
	// output=420, decode=990 → 424.2424 weighted (old task_id-only scope would
	// see only r1,r3,r5,r7 = 4 attempts / 340 output / 800 decode).
	totalWant := apRate(5, 6, 420, 990, 420000.0/990.0, 400, 500, 5, 50, 100, 60, 5, 420, 1290, 6, 480, 1490)
	m1Want := apRate(3, 4, 340, 800, 425, 400, 480, 3, 100, 100, 80, 3, 340, 1040, 4, 400, 1240)
	m2Want := apRate(2, 2, 80, 190, 80000.0/190.0, 416.6666666666667, 483.3333333333333, 2, 30, 46, 30, 2, 80, 250, 2, 80, 250)

	// --- by-model API ---
	var byModel struct {
		Models []struct {
			Model            string       `json:"model"`
			Calls            int          `json:"calls"`
			InputTokens      int          `json:"input_tokens"`
			OutputTokens     int          `json:"output_tokens"`
			CacheReadTokens  int          `json:"cache_read_tokens"`
			CacheWriteTokens int          `json:"cache_write_tokens"`
			Rate             db.RateStats `json:"rate"`
		} `json:"models"`
		Total db.RateStats `json:"total"`
	}
	byModelObj := apGetJSON(t, h, tok, "/api/llm/records/by-model?task="+task.ID, &byModel)
	if len(byModel.Models) != 2 {
		t.Fatalf("by-model returned %d models, want 2 (m1, m2): %v", len(byModel.Models), byModelObj)
	}
	// Ordering by SUM(input+output) DESC: m1=434 (34+400), m2=89 (9+80).
	if byModel.Models[0].Model != "m1" || byModel.Models[1].Model != "m2" {
		t.Fatalf("by-model order=%q,%q, want m1,m2", byModel.Models[0].Model, byModel.Models[1].Model)
	}
	bm1, bm2 := byModel.Models[0], byModel.Models[1]
	if bm1.Calls != 4 || bm1.InputTokens != 34 || bm1.OutputTokens != 400 {
		t.Fatalf("by-model m1 legacy fields=%+v, want calls4/input34/output400 (scope must include r4/r5)", bm1)
	}
	if bm2.Calls != 2 || bm2.InputTokens != 9 || bm2.OutputTokens != 80 {
		t.Fatalf("by-model m2 legacy fields=%+v, want calls2/input9/output80 (scope must include fallback r2 and r4)", bm2)
	}
	apEqualRate(t, "by-model m1", bm1.Rate, m1Want)
	apEqualRate(t, "by-model m2", bm2.Rate, m2Want)
	apEqualRate(t, "by-model total", byModel.Total, totalWant)
	// Legacy token calls and scoped rate attempts partition the same rows.
	if got := bm1.Calls + bm2.Calls; got != byModel.Total.Attempts {
		t.Fatalf("sum(models[].calls)=%d, by-model total.attempts=%d; scopes diverge", got, byModel.Total.Attempts)
	}

	// --- Sessions API ---
	var tokensResp struct {
		Rates db.TaskRateStats `json:"rates"`
	}
	apGetJSON(t, h, tok, "/api/exploration/tokens?task="+task.ID, &tokensResp)
	sessions := tokensResp.Rates
	apEqualRate(t, "sessions total", sessions.Total, totalWant)
	// The two task-level totals must match exactly (same rows, same qualification).
	apEqualRate(t, "by-model total == sessions total", byModel.Total, sessions.Total)

	if len(sessions.Sessions) != 4 {
		t.Fatalf("sessions keys=%v, want main:0, intent:5, plan, intent:9", sessions.Sessions)
	}
	wantSessions := map[string]db.RateStats{
		"main:0":   apRate(1, 1, 100, 200, 500, 500, 500, 1, 100, 100, 100, 1, 100, 300, 1, 100, 300),
		"intent:5": apRate(1, 1, 200, 500, 400, 400, 400, 1, 100, 100, 100, 1, 200, 600, 1, 200, 600),
		"plan":     apRate(1, 1, 50, 100, 500, 500, 500, 1, 50, 50, 50, 1, 50, 150, 1, 50, 150),
		"intent:9": apRate(0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 60, 200),
	}
	for key, want := range wantSessions {
		got, ok := sessions.Sessions[key]
		if !ok {
			t.Fatalf("sessions missing %q: %v", key, sessions.Sessions)
		}
		apEqualRate(t, "session "+key, got, want)
	}
	// aux = judge fallback r2 + goals other-exp r5 (70 output / 190 decode).
	auxWant := apRate(2, 2, 70, 190, 70000.0/190.0, 366.6666666666667, 393.3333333333333, 2, 25, 37, 25, 2, 70, 240, 2, 70, 240)
	apEqualRate(t, "sessions aux", sessions.Aux, auxWant)
	// sessions + aux attempts reconcile with total and with by-model calls.
	sumAttempts, sumSamples, sumOutput, sumDecode := sessions.Aux.Attempts, sessions.Aux.Samples, sessions.Aux.OutputTokens, sessions.Aux.DecodeMs
	for _, s := range sessions.Sessions {
		sumAttempts += s.Attempts
		sumSamples += s.Samples
		sumOutput += s.OutputTokens
		sumDecode += s.DecodeMs
	}
	if sumAttempts != byModel.Total.Attempts || sumAttempts != 6 || sumSamples != 5 || sumOutput != 420 || sumDecode != 990 {
		t.Fatalf("scope reconciliation failed: sum=%d/%d/%d/%d byModel=%d sessions=%d", sumAttempts, sumSamples, sumOutput, sumDecode, byModel.Total.Attempts, sessions.Total.Attempts)
	}

	// Missing task → ResolveTask nil → by-model falls back to task_id-only. r8
	// (task_id=missingTask, exploration=missingExp) is still returned; none of
	// the task-scoped r1..r7 rows leak into it.
	var missing struct {
		Models []struct {
			Model string       `json:"model"`
			Calls int          `json:"calls"`
			Rate  db.RateStats `json:"rate"`
		} `json:"models"`
		Total db.RateStats `json:"total"`
	}
	apGetJSON(t, h, tok, "/api/llm/records/by-model?task="+missingTask, &missing)
	if len(missing.Models) != 1 || missing.Models[0].Model != "m-missing" || missing.Models[0].Calls != 1 {
		t.Fatalf("missing-task fallback models=%+v, want m-missing calls1", missing.Models)
	}
	if missing.Total.Attempts != 1 || missing.Total.Samples != 1 || missing.Total.OutputTokens != 10 || missing.Total.DecodeMs != 45 {
		t.Fatalf("missing-task fallback total=%+v, want attempts1/samples1/output10/decode45", missing.Total)
	}
}

// apAutoTitleProvider is a scripted non-streaming provider for the auto-title
// context test. It sleeps briefly so the recorded Complete latency is positive
// and the row is E2E-eligible (non-streaming rows never enter TPS/TTFT).
type apAutoTitleProvider struct {
	title string
	delay time.Duration
}

func (p apAutoTitleProvider) Stream(context.Context, llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(func(llm.StreamEvent, error) bool) {}
}

func (p apAutoTitleProvider) Complete(context.Context, llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	if p.delay > 0 {
		time.Sleep(p.delay)
	}
	return llm.Message{
		Role:    llm.RoleAssistant,
		Content: []llm.ContentBlock{llm.TextBlock(p.title)},
	}, "stop", llm.Usage{InputTokens: 20, OutputTokens: 8}, nil
}

// TestTaskAutoTitleLaneIsAuxPG verifies the S2 fix: task auto-title keeps the
// caller's task/session (token attribution unchanged) but is tagged
// worker='auto_title', so its non-streaming row lands in aux instead of
// polluting the visible agent lane's attempts/E2E. Chat auto-title is already
// context.Background() (no session/task); the chat test's auto_title row checks
// it never enters conversation rates.
func TestTaskAutoTitleLaneIsAuxPG(t *testing.T) {
	m, h, tok := apAPIEnv(t)
	task, err := m.CreateTask("tps auto title", "verify aux lane", nil, 0, 0)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	taskIDNum, err := strconv.ParseInt(task.ID, 10, 64)
	if err != nil {
		t.Fatalf("task id %q: %v", task.ID, err)
	}
	t.Cleanup(func() { _ = m.pg.DeleteTask(taskIDNum) })
	profile := "tps-autotitle-" + uuid.NewString()
	t.Cleanup(func() { _, _ = m.pg.Exec(`DELETE FROM llm_usage WHERE profile_name=$1`, profile) })

	exp := task.ExpID
	mainSession := fmt.Sprintf("exp%d-main", exp)
	// One real qualified streaming main call: 100 output / decode 200ms → 500 tps.
	if err := m.pg.InsertLLMUsage(apUsage(task.ID, exp, "main", mainSession, "main-model", profile, 10, 100, 100, 300, true, true, true, db.FinishKindOK, "ok")); err != nil {
		t.Fatalf("insert main call: %v", err)
	}

	// The create-task tool's context inherits the calling agent's task + session.
	ctx := transcript.WithSessionID(context.Background(), mainSession)
	ctx = llmrec.WithTaskID(ctx, task.ID)
	titleCtx, cancel := taskAutoTitleContext(ctx)
	defer cancel()
	titleProv := llmrec.Wrap(
		apAutoTitleProvider{title: "Auto Title", delay: 10 * time.Millisecond},
		m.pg, "auto-title-model", profile, "", "", func() bool { return false },
	)
	gotTitle, err := agent.GenerateAutoTitle(titleCtx, titleProv, "task description\ntask goal")
	if err != nil {
		t.Fatalf("GenerateAutoTitle: %v", err)
	}
	if gotTitle != "Auto Title" {
		t.Fatalf("auto title=%q, want Auto Title", gotTitle)
	}

	// Persisted row: caller task/session preserved, worker overridden to the aux
	// lane, Complete semantics (streaming=false, ttft/last/usage_final NULL).
	var (
		worker, session, taskID, finish string
		streaming                       bool
		ttft, last                      *int
		usageFinal                      *bool
		output, latency                 int
	)
	if err := m.pg.QueryRow(`SELECT COALESCE(worker,''), COALESCE(session_id,''), COALESCE(task_id,''), COALESCE(finish_kind,''),
		streaming, ttft_ms, last_output_ms, usage_final, output_tokens, latency_ms
		FROM llm_usage WHERE profile_name=$1 AND worker='auto_title'`, profile).
		Scan(&worker, &session, &taskID, &finish, &streaming, &ttft, &last, &usageFinal, &output, &latency); err != nil {
		t.Fatalf("query auto_title row: %v", err)
	}
	if session != mainSession || taskID != task.ID || worker != "auto_title" {
		t.Fatalf("attribution worker=%q session=%q task=%q, want auto_title/%q/%q", worker, session, taskID, mainSession, task.ID)
	}
	if streaming || finish != db.FinishKindOK || ttft != nil || last != nil || usageFinal != nil || output != 8 {
		t.Fatalf("auto-title row shape: streaming=%v finish=%q ttft=%v last=%v usage_final=%v output=%d", streaming, finish, ttft, last, usageFinal, output)
	}
	if latency <= 0 {
		t.Fatalf("auto-title latency=%d, want >0 (fixture must be E2E-eligible)", latency)
	}

	// Sessions rates: auto-title is an aux attempt, never added to main:0; its
	// non-streaming status=ok/output>0 row contributes only to E2E, not TPS/TTFT.
	var tokensResp struct {
		Rates db.TaskRateStats `json:"rates"`
	}
	apGetJSON(t, h, tok, "/api/exploration/tokens?task="+task.ID, &tokensResp)
	r := tokensResp.Rates
	if len(r.Sessions) != 1 {
		t.Fatalf("sessions=%v, want only main:0", r.Sessions)
	}
	main := r.Sessions["main:0"]
	mainWant := apRate(1, 1, 100, 200, 500, 500, 500, 1, 100, 100, 100, 1, 100, 300, 1, 100, 300)
	apEqualRate(t, "main:0 must exclude auto-title", main, mainWant)
	if main.Attempts != 1 || main.E2ESamples != 1 || main.E2EAllTimeSamples != 1 {
		t.Fatalf("main:0 polluted by auto-title: %+v", main)
	}
	if r.Aux.Attempts != 1 || r.Aux.Samples != 0 || r.Aux.TTFTSamples != 0 || r.Aux.OutputTokens != 0 || r.Aux.DecodeMs != 0 || r.Aux.OutputTPS != nil {
		t.Fatalf("aux should hold only the non-streaming auto-title attempt: %+v", r.Aux)
	}
	if r.Aux.E2ESamples != 1 || r.Aux.E2EAllTimeSamples != 1 || r.Aux.E2ETPS == nil {
		t.Fatalf("aux should include the auto-title E2E row: %+v", r.Aux)
	}
	if r.Total.Attempts != 2 || r.Total.Samples != 1 || r.Total.OutputTokens != 100 || r.Total.DecodeMs != 200 ||
		r.Total.TTFTSamples != 1 || r.Total.E2ESamples != 2 || r.Total.E2EAllTimeSamples != 2 {
		t.Fatalf("total with auto-title=%+v, want attempts2/samples1/output100/decode200/ttft1/e2e2", r.Total)
	}
	approxFloat := func(name string, got *float64, want float64) {
		t.Helper()
		if got == nil || math.Abs(*got-want) > 1e-9*math.Max(1, math.Abs(want)) {
			t.Fatalf("%s=%v, want %v", name, got, want)
		}
	}
	approxFloat("main:0 e2e_tps", main.E2ETPS, 100000.0/300.0)
	approxFloat("total output_tps", r.Total.OutputTPS, 500)

	// by-model now shares the same OR scope: the auto-title row (task_id kept)
	// is an attempt/token row in its own model bucket and in total, matching
	// Sessions total attempts; it is not a TPS sample.
	var byModel struct {
		Models []struct {
			Model string       `json:"model"`
			Calls int          `json:"calls"`
			Rate  db.RateStats `json:"rate"`
		} `json:"models"`
		Total db.RateStats `json:"total"`
	}
	apGetJSON(t, h, tok, "/api/llm/records/by-model?task="+task.ID, &byModel)
	if byModel.Total.Attempts != 2 || byModel.Total.Samples != 1 || byModel.Total.E2ESamples != 2 {
		t.Fatalf("by-model total=%+v, want attempts2/samples1/e2e_since2 (aligned with Sessions)", byModel.Total)
	}
	calls := 0
	for _, mm := range byModel.Models {
		calls += mm.Calls
	}
	if calls != r.Total.Attempts {
		t.Fatalf("by-model calls=%d, sessions attempts=%d", calls, r.Total.Attempts)
	}
}
