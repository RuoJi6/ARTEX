package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
)

func tpsBool(v bool) *bool            { return &v }
func tpsInt(v int) *int               { return &v }
func tpsFloat(v float64) *float64     { return &v }
func tpsQInt(v int) sql.NullInt64     { return sql.NullInt64{Int64: int64(v), Valid: true} }
func tpsQBool(v bool) sql.NullBool    { return sql.NullBool{Bool: v, Valid: true} }
func tpsQStr(v string) sql.NullString { return sql.NullString{String: v, Valid: true} }

// tpsRow builds a rateRow in the shape a normal successful streaming call would
// produce. Tests mutate the returned struct to construct excluded/old cases.
func tpsRow(output int, ttft, latency *int, finishKind string, streaming, usageFinal *bool) rateRow {
	r := rateRow{
		profileName:  "profile-a",
		worker:       "worker",
		sessionID:    "exp7-worker-i1",
		model:        "model-a",
		status:       "ok",
		outputTokens: output,
	}
	if ttft != nil {
		r.ttftMs = tpsQInt(*ttft)
	}
	if latency != nil {
		r.latencyMs = tpsQInt(*latency)
	}
	if finishKind != "" {
		r.finishKind = tpsQStr(finishKind)
	}
	if streaming != nil {
		r.streaming = tpsQBool(*streaming)
	}
	if usageFinal != nil {
		r.usageFinal = tpsQBool(*usageFinal)
	}
	return r
}

func approxFloat(t *testing.T, name string, got *float64, want float64) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s = nil, want %v", name, want)
	}
	if math.Abs(*got-want) > 1e-9*math.Max(1, math.Abs(want)) {
		t.Fatalf("%s = %v, want %v", name, *got, want)
	}
}

func TestRateQualificationAndWeightedTPS(t *testing.T) {
	okBool := tpsBool(true)
	notFinal := tpsBool(false)

	rows := []rateRow{
		// 4 qualified calls. Per-call TPS: 500, 100, 400, 500.
		// Weighted = 450*1000 / (200+1000+500+100=1800) = 250, not mean(375).
		tpsRow(100, tpsInt(100), tpsInt(300), FinishKindOK, okBool, okBool),
		tpsRow(100, tpsInt(100), tpsInt(1100), FinishKindOK, okBool, okBool),
		tpsRow(200, tpsInt(50), tpsInt(550), FinishKindOK, okBool, okBool),
		tpsRow(50, tpsInt(10), tpsInt(110), FinishKindOK, okBool, okBool),
	}
	excluded := []struct {
		name string
		row  rateRow
	}{
		{"provider error with output", func() rateRow {
			r := tpsRow(999, tpsInt(10), tpsInt(500), FinishKindProviderError, okBool, okBool)
			r.status = "error"
			return r
		}()},
		{"canceled with output", func() rateRow {
			r := tpsRow(777, tpsInt(10), tpsInt(500), FinishKindCanceled, okBool, okBool)
			r.status = "error"
			return r
		}()},
		{"consumer stopped keeps legacy ok status but not eligible", tpsRow(77, tpsInt(20), tpsInt(200), FinishKindConsumerStopped, okBool, notFinal)},
		{"non-streaming Complete", tpsRow(300, nil, tpsInt(600), FinishKindOK, tpsBool(false), nil)},
		{"usage_final false", tpsRow(88, tpsInt(30), tpsInt(300), FinishKindOK, okBool, notFinal)},
		{"usage_final NULL", tpsRow(55, tpsInt(40), tpsInt(250), FinishKindOK, okBool, nil)},
		{"zero output", tpsRow(0, tpsInt(60), tpsInt(200), FinishKindOK, okBool, okBool)},
		{"ttft NULL", tpsRow(50, nil, tpsInt(200), FinishKindOK, okBool, okBool)},
		{"decode zero", tpsRow(50, tpsInt(100), tpsInt(100), FinishKindOK, okBool, okBool)},
		{"decode negative", tpsRow(50, tpsInt(120), tpsInt(100), FinishKindOK, okBool, okBool)},
		{"old ok row", tpsRow(60, nil, tpsInt(500), "", nil, nil)},
		{"old error row", func() rateRow {
			r := tpsRow(30, nil, tpsInt(200), "", nil, nil)
			r.status = "error"
			return r
		}()},
		{"old zero output", tpsRow(0, nil, tpsInt(100), "", nil, nil)},
		{"old zero latency", tpsRow(10, nil, tpsInt(0), "", nil, nil)},
	}
	for _, ex := range excluded {
		rows = append(rows, ex.row)
	}

	got := aggregateRates(rows)
	if got.Attempts != 18 {
		t.Fatalf("attempts=%d, want 18 (all rows including excluded/old)", got.Attempts)
	}
	if got.Samples != 4 {
		t.Fatalf("samples=%d, want 4", got.Samples)
	}
	if got.OutputTokens != 450 || got.DecodeMs != 1800 {
		t.Fatalf("output/decode = %d/%d, want 450/1800 (qualified only)", got.OutputTokens, got.DecodeMs)
	}
	approxFloat(t, "output_tps", got.OutputTPS, 250)
	// per-call [100,400,500,500]: p50 = 400 + .5*(500-400) = 450; p90 = 500.
	approxFloat(t, "p50_tps", got.P50TPS, 450)
	approxFloat(t, "p90_tps", got.P90TPS, 500)

	// TTFT is independent: 4 qualified + usage_final false + usage_final NULL +
	// zero output + decode zero + decode negative = 9; it excludes errors,
	// cancellation, early stop, non-streaming, old rows and missing ttft.
	// sorted [10,30,40,50,60,100,100,100,120] → p50=60, p90=100+.2*(120-100)=104.
	if got.TTFTSamples != 9 {
		t.Fatalf("ttft_samples=%d, want 9", got.TTFTSamples)
	}
	approxFloat(t, "ttft_p50_ms", got.TTFTP50Ms, 60)
	approxFloat(t, "ttft_p90_ms", got.TTFTP90Ms, 104)
	// Equal-weight mean over the same 9 independent TTFT samples:
	// (10+30+40+50+60+100+100+100+120)/9 = 610/9.
	approxFloat(t, "ttft_avg_ms", got.TTFTAvgMs, 610.0/9.0)

	// E2E since upgrade: 4 qualified + Complete ok + usage_final false + usage_final
	// NULL + ttft NULL + decode zero + decode negative = 10 rows; output 1043,
	// latency 3610. E2E all-time adds the old ok row (60/500) → 11 rows, 1103/4110.
	if got.E2ESamples != 10 || got.E2EAllTimeSamples != 11 {
		t.Fatalf("e2e samples since/all=%d/%d, want 10/11", got.E2ESamples, got.E2EAllTimeSamples)
	}
	approxFloat(t, "e2e_tps", got.E2ETPS, 1043.0*1000/3610.0)
	approxFloat(t, "e2e_all_time_tps", got.E2EAllTimeTPS, 1103.0*1000/4110.0)
}

func TestRateEmptyStatsMarshalNulls(t *testing.T) {
	got := aggregateRates(nil)
	if got.Attempts != 0 || got.Samples != 0 || got.OutputTokens != 0 || got.DecodeMs != 0 ||
		got.TTFTSamples != 0 || got.E2ESamples != 0 || got.E2EAllTimeSamples != 0 {
		t.Fatalf("empty stats counters not zero: %+v", got)
	}
	if got.OutputTPS != nil || got.P50TPS != nil || got.P90TPS != nil ||
		got.TTFTP50Ms != nil || got.TTFTP90Ms != nil || got.TTFTAvgMs != nil || got.E2ETPS != nil || got.E2EAllTimeTPS != nil {
		t.Fatalf("empty stats must have nil pointers: %+v", got)
	}

	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"samples", "attempts", "output_tokens", "decode_ms", "output_tps", "p50_tps", "p90_tps",
		"ttft_samples", "ttft_p50_ms", "ttft_p90_ms", "ttft_avg_ms", "e2e_samples", "e2e_tps", "e2e_all_time_samples", "e2e_all_time_tps"} {
		if _, ok := obj[key]; !ok {
			t.Errorf("JSON field %q missing from empty RateStats: %s", key, raw)
		}
	}
	for _, key := range []string{"output_tps", "p50_tps", "p90_tps", "ttft_p50_ms", "ttft_p90_ms", "ttft_avg_ms", "e2e_tps", "e2e_all_time_tps"} {
		if obj[key] != nil {
			t.Errorf("JSON %q = %v, want null", key, obj[key])
		}
	}
	if obj["samples"] != float64(0) || obj["attempts"] != float64(0) {
		t.Errorf("numeric zeros not serialized as 0: %s", raw)
	}

	// Non-empty field names must match the contract exactly as well.
	full := aggregateRates([]rateRow{
		tpsRow(100, tpsInt(100), tpsInt(300), FinishKindOK, tpsBool(true), tpsBool(true)),
	})
	raw, err = json.Marshal(full)
	if err != nil {
		t.Fatal(err)
	}
	obj = nil
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	wantKeys := map[string]float64{
		"samples": 1, "attempts": 1, "output_tokens": 100, "decode_ms": 200, "output_tps": 500,
		"p50_tps": 500, "p90_tps": 500, "ttft_samples": 1, "ttft_p50_ms": 100, "ttft_p90_ms": 100, "ttft_avg_ms": 100,
		"e2e_samples": 1, "e2e_tps": 100000.0 / 300.0, "e2e_all_time_samples": 1, "e2e_all_time_tps": 100000.0 / 300.0,
	}
	for key, want := range wantKeys {
		got, ok := obj[key].(float64)
		if !ok || math.Abs(got-want) > 1e-9 {
			t.Errorf("JSON %s = %v, want %v (body %s)", key, obj[key], want, raw)
		}
	}
	if len(obj) != len(wantKeys) {
		t.Errorf("RateStats has %d JSON fields, want %d: %s", len(obj), len(wantKeys), raw)
	}
}

func TestTaskSessionRateKey(t *testing.T) {
	const exp = int64(7)
	cases := []struct {
		name, worker, session string
		want                  string
	}{
		{"main original", "main", "exp7-main", "main:0"},
		{"main segment 2", "main", "exp7-main-s2", "main:2"},
		{"main segment 0 folds to original", "main", "exp7-main-s0", "main:0"},
		{"main segment leading zeros canonical", "main", "exp7-main-s09", "main:9"},
		{"planner", "planner", "exp7-planner", "plan"},
		{"goals shares plan", "goals", "exp7-goals", "plan"},
		{"worker intent", "worker", "exp7-worker-i42", "intent:42"},
		{"worker intent leading zeros canonical", "worker", "exp7-worker-i007", "intent:7"},
		{"judge on main session is aux", "judge", "exp7-main", ""},
		{"judge on worker session is aux", "judge", "exp7-worker-i42", ""},
		{"auto_title on main session is aux", "auto_title", "exp7-main", ""},
		{"auto_title on worker session is aux", "auto_title", "exp7-worker-i42", ""},
		{"compactor", "compactor", "exp7-compactor", ""},
		{"btw", "btw", "exp7-btw-abc", ""},
		{"credential", "credential_processor", "credential-1-abc", ""},
		{"empty worker main session", "", "exp7-main", ""},
		{"mainagent worker is not main", "mainagent", "exp7-main", ""},
		{"planner worker wrong session", "planner", "exp7-goals", ""},
		{"goals worker wrong session", "goals", "exp7-planner", ""},
		{"other exploration main", "main", "exp8-main", ""},
		{"other exploration planner", "planner", "exp8-planner", ""},
		{"prefix collision exp70", "main", "exp70-main", ""},
		{"main malformed segment", "main", "exp7-main-sX", ""},
		{"main missing segment", "main", "exp7-main-s", ""},
		{"main negative segment", "main", "exp7-main-s-1", ""},
		{"worker missing intent id", "worker", "exp7-worker-i", ""},
		{"worker malformed intent id", "worker", "exp7-worker-i12x", ""},
		{"worker negative intent id", "worker", "exp7-worker-i-1", ""},
		{"worker intent zero is not an agent session", "worker", "exp7-worker-i0", ""},
		{"worker with wrong role prefix", "worker", "exp7-worker-x1", ""},
		{"empty session", "main", "", ""},
		{"null-like session", "worker", "conv-5", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := taskSessionRateKey(tc.worker, tc.session, exp); got != tc.want {
				t.Fatalf("taskSessionRateKey(%q,%q,%d)=%q want %q", tc.worker, tc.session, exp, got, tc.want)
			}
		})
	}
	if got := taskSessionRateKey("main", "exp0-main", 0); got != "" {
		t.Fatalf("invalid exploration id must not map: %q", got)
	}
}

func TestAggregateTaskSessionRatesGrouping(t *testing.T) {
	okBool := tpsBool(true)
	asMain := func(r rateRow) rateRow {
		r.sessionID, r.worker = "exp7-main", "main"
		return r
	}
	rows := []rateRow{
		// main:0 → two qualified (500 + 100 tps) + one old row.
		asMain(tpsRow(100, tpsInt(100), tpsInt(300), FinishKindOK, okBool, okBool)),
		asMain(tpsRow(100, tpsInt(100), tpsInt(1100), FinishKindOK, okBool, okBool)),
		func() rateRow {
			r := tpsRow(50, nil, tpsInt(500), "", nil, nil)
			r.sessionID = "exp7-main"
			r.worker = "main"
			return r
		}(),
		// main:2
		func() rateRow {
			r := tpsRow(200, tpsInt(50), tpsInt(250), FinishKindOK, okBool, okBool)
			r.sessionID, r.worker = "exp7-main-s2", "main"
			return r
		}(),
		// plan = planner ∪ goals
		func() rateRow {
			r := tpsRow(60, tpsInt(30), tpsInt(130), FinishKindOK, okBool, okBool)
			r.sessionID, r.worker = "exp7-planner", "planner"
			return r
		}(),
		func() rateRow {
			r := tpsRow(40, tpsInt(20), tpsInt(120), FinishKindOK, okBool, okBool)
			r.sessionID, r.worker = "exp7-goals", "goals"
			return r
		}(),
		// intent:42
		func() rateRow {
			r := tpsRow(80, tpsInt(40), tpsInt(140), FinishKindOK, okBool, okBool)
			r.sessionID, r.worker = "exp7-worker-i42", "worker"
			return r
		}(),
		// --- aux rows ---
		// judge shares main's exp7-main session but lane=judge → aux (still qualified there).
		func() rateRow {
			r := tpsRow(30, tpsInt(10), tpsInt(100), FinishKindOK, okBool, okBool)
			r.sessionID, r.worker = "exp7-main", "judge"
			return r
		}(),
		// compactor old row.
		func() rateRow {
			r := tpsRow(20, nil, tpsInt(100), "", nil, nil)
			r.sessionID, r.worker = "exp7-compactor", "compactor"
			return r
		}(),
		// credential Complete row.
		func() rateRow {
			r := tpsRow(10, nil, tpsInt(50), FinishKindOK, tpsBool(false), nil)
			r.sessionID, r.worker = "credential-1-hash", "credential_processor"
			return r
		}(),
		// chat conversation row with empty worker.
		func() rateRow {
			r := tpsRow(5, nil, tpsInt(100), "", nil, nil)
			r.sessionID, r.worker = "conv-9", ""
			return r
		}(),
		// old worker row with NULL session.
		func() rateRow {
			r := tpsRow(7, nil, tpsInt(100), "", nil, nil)
			r.sessionID, r.worker = "", "worker"
			return r
		}(),
		// different exploration id whose session looks like a valid main session for exp8.
		func() rateRow {
			r := tpsRow(9, tpsInt(9), tpsInt(90), FinishKindOK, okBool, okBool)
			r.sessionID, r.worker = "exp8-main", "main"
			return r
		}(),
		// malformed main segment.
		func() rateRow {
			r := tpsRow(9, tpsInt(9), tpsInt(90), FinishKindOK, okBool, okBool)
			r.sessionID, r.worker = "exp7-main-sX", "main"
			return r
		}(),
		// legacy worker value "mainagent" is not the ledger's "main" lane.
		func() rateRow {
			r := tpsRow(9, tpsInt(9), tpsInt(90), FinishKindOK, okBool, okBool)
			r.sessionID, r.worker = "exp7-main", "mainagent"
			return r
		}(),
	}
	got := aggregateTaskSessionRates(rows, 7)

	wantKeys := []string{"main:0", "main:2", "plan", "intent:42"}
	sort.Strings(wantKeys)
	gotKeys := make([]string, 0, len(got.Sessions))
	for key := range got.Sessions {
		gotKeys = append(gotKeys, key)
	}
	sort.Strings(gotKeys)
	if fmt.Sprint(gotKeys) != fmt.Sprint(wantKeys) {
		t.Fatalf("session keys=%v, want %v", gotKeys, wantKeys)
	}

	// main:0 = 2 samples (100/200=500tps, 100/1000=100tps), 200 output, 1200 decode,
	// weighted 166.67; p50 of [100,500]=300, p90=100+.9*(500-100)=460.
	m0 := got.Sessions["main:0"]
	if m0.Attempts != 3 || m0.Samples != 2 || m0.OutputTokens != 200 || m0.DecodeMs != 1200 {
		t.Fatalf("main:0 = %+v", m0)
	}
	approxFloat(t, "main:0 output_tps", m0.OutputTPS, 200000.0/1200.0)
	approxFloat(t, "main:0 p50", m0.P50TPS, 300)
	approxFloat(t, "main:0 p90", m0.P90TPS, 460)
	if m0.TTFTSamples != 2 {
		t.Fatalf("main:0 ttft samples=%d, want 2", m0.TTFTSamples)
	}
	approxFloat(t, "main:0 ttft_avg_ms", m0.TTFTAvgMs, 100) // (100+100)/2

	m2 := got.Sessions["main:2"]
	if m2.Attempts != 1 || m2.Samples != 1 || m2.OutputTokens != 200 || m2.DecodeMs != 200 {
		t.Fatalf("main:2 = %+v", m2)
	}
	approxFloat(t, "main:2 tps", m2.OutputTPS, 1000)

	// plan merges planner (600 tps) + goals (400 tps): weighted 500, p50 500, p90 580.
	plan := got.Sessions["plan"]
	if plan.Attempts != 2 || plan.Samples != 2 || plan.OutputTokens != 100 || plan.DecodeMs != 200 {
		t.Fatalf("plan = %+v", plan)
	}
	approxFloat(t, "plan output_tps", plan.OutputTPS, 500)
	approxFloat(t, "plan p50", plan.P50TPS, 500)
	approxFloat(t, "plan p90", plan.P90TPS, 580)
	approxFloat(t, "plan ttft_avg_ms", plan.TTFTAvgMs, 25) // (30+20)/2

	intent := got.Sessions["intent:42"]
	if intent.Attempts != 1 || intent.Samples != 1 || intent.OutputTokens != 80 || intent.DecodeMs != 100 {
		t.Fatalf("intent:42 = %+v", intent)
	}
	approxFloat(t, "intent:42 tps", intent.OutputTPS, 800)
	approxFloat(t, "intent:42 ttft_avg_ms", intent.TTFTAvgMs, 40)

	// aux: 8 rows; judge + the otherwise-qualified exp8/bad-segment/mainagent rows
	// aggregate there (4 samples) but never enter a visible session.
	if got.Aux.Attempts != 8 {
		t.Fatalf("aux attempts=%d, want 8: %+v", got.Aux.Attempts, got.Aux)
	}
	// judge: 30/90; exp8 + bad segment + mainagent: 9/(90-9=81) each.
	if got.Aux.Samples != 4 || got.Aux.OutputTokens != 57 || got.Aux.DecodeMs != 333 {
		t.Fatalf("aux = %+v", got.Aux)
	}
	approxFloat(t, "aux tps", got.Aux.OutputTPS, 57000.0/333.0)
	if got.Aux.TTFTSamples != 4 {
		t.Fatalf("aux ttft samples=%d, want 4", got.Aux.TTFTSamples)
	}
	approxFloat(t, "aux ttft_avg_ms", got.Aux.TTFTAvgMs, 37.0/4.0) // (10+9+9+9)/4 = 9.25

	// Total is the union of all rows, not an average of sessions.
	if got.Total.Attempts != 15 || got.Total.Samples != 10 || got.Total.OutputTokens != 637 || got.Total.DecodeMs != 2033 {
		t.Fatalf("total = %+v", got.Total)
	}
	approxFloat(t, "total output_tps (weighted)", got.Total.OutputTPS, 637000.0/2033.0)
	// Total TTFT avg is the equal-weight mean over all 10 TTFT samples:
	// (100+100+50+30+20+40+10+9+9+9)/10 = 377/10 = 37.7 (not a mean of bucket means).
	if got.Total.TTFTSamples != 10 {
		t.Fatalf("total ttft samples=%d, want 10", got.Total.TTFTSamples)
	}
	approxFloat(t, "total ttft_avg_ms", got.Total.TTFTAvgMs, 377.0/10.0)
	// moments of individual sessions must reconcile with the total, never average.
	sumSamples := got.Aux.Samples
	sumOutput, sumDecode := got.Aux.OutputTokens, got.Aux.DecodeMs
	for _, s := range got.Sessions {
		sumSamples += s.Samples
		sumOutput += s.OutputTokens
		sumDecode += s.DecodeMs
	}
	if sumSamples != got.Total.Samples || sumOutput != got.Total.OutputTokens || sumDecode != got.Total.DecodeMs {
		t.Fatalf("sessions+aux do not reconcile with total: samples %d/%d output %d/%d decode %d/%d",
			sumSamples, got.Total.Samples, sumOutput, got.Total.OutputTokens, sumDecode, got.Total.DecodeMs)
	}
	// total output TPS must differ from a naive mean of visible session rates.
	mean := 0.0
	n := 0
	for _, s := range got.Sessions {
		if s.OutputTPS != nil {
			mean += *s.OutputTPS
			n++
		}
	}
	mean /= float64(n)
	if math.Abs(*got.Total.OutputTPS-mean) < 1 {
		t.Fatalf("total TPS unexpectedly equals mean of session TPS: total=%v mean=%v", *got.Total.OutputTPS, mean)
	}

	// Empty scope: sessions must be a non-nil empty object and total=aux=0/null.
	empty := aggregateTaskSessionRates(nil, 7)
	if empty.Sessions == nil || len(empty.Sessions) != 0 {
		t.Fatalf("empty sessions=%v, want non-nil empty map", empty.Sessions)
	}
	if empty.Total.Attempts != 0 || empty.Aux.Attempts != 0 || empty.Total.OutputTPS != nil || empty.Aux.OutputTPS != nil {
		t.Fatalf("empty grouping=%+v", empty)
	}
}

func TestAggregateModelRates(t *testing.T) {
	okBool := tpsBool(true)
	rows := []rateRow{
		// model-a: qualified 100/200 = 500 tps; old row adds an attempt only.
		func() rateRow {
			r := tpsRow(100, tpsInt(100), tpsInt(300), FinishKindOK, okBool, okBool)
			r.model = "model-a"
			return r
		}(),
		func() rateRow {
			r := tpsRow(50, nil, tpsInt(200), "", nil, nil)
			r.model = "model-a"
			return r
		}(),
		// model-b: two qualified 200/500=400 and 40/100=400.
		func() rateRow {
			r := tpsRow(200, tpsInt(100), tpsInt(600), FinishKindOK, okBool, okBool)
			r.model = "model-b"
			return r
		}(),
		func() rateRow {
			r := tpsRow(40, tpsInt(40), tpsInt(140), FinishKindOK, okBool, okBool)
			r.model = "model-b"
			return r
		}(),
		// empty/NULL model normalizes to "(unknown)" like TokenByModel.
		func() rateRow {
			r := tpsRow(10, tpsInt(10), tpsInt(110), FinishKindOK, okBool, okBool)
			r.model = ""
			return r
		}(),
	}
	total, byModel := aggregateModelRates(rows)
	if total.Attempts != 5 || total.Samples != 4 || total.OutputTokens != 350 || total.DecodeMs != 900 {
		t.Fatalf("total=%+v", total)
	}
	approxFloat(t, "model total tps", total.OutputTPS, 350000.0/900.0)

	if len(byModel) != 3 {
		t.Fatalf("models=%v, want 3 buckets", byModel)
	}
	ma := byModel["model-a"]
	if ma.Attempts != 2 || ma.Samples != 1 || ma.OutputTokens != 100 || ma.DecodeMs != 200 {
		t.Fatalf("model-a=%+v", ma)
	}
	approxFloat(t, "model-a tps", ma.OutputTPS, 500)
	mb := byModel["model-b"]
	if mb.Attempts != 2 || mb.Samples != 2 || mb.OutputTokens != 240 || mb.DecodeMs != 600 {
		t.Fatalf("model-b=%+v", mb)
	}
	approxFloat(t, "model-b tps", mb.OutputTPS, 400)
	mu := byModel["(unknown)"]
	if mu.Attempts != 1 || mu.Samples != 1 || mu.OutputTokens != 10 || mu.DecodeMs != 100 {
		t.Fatalf("unknown=%+v", mu)
	}
	approxFloat(t, "unknown tps", mu.OutputTPS, 100)

	// Reconciliation across model buckets: rows are partitioned, so attempts and
	// weighted moments must sum to the total.
	sumAttempts, sumOutput, sumDecode := 0, 0, 0
	for _, m := range byModel {
		sumAttempts += m.Attempts
		sumOutput += m.OutputTokens
		sumDecode += m.DecodeMs
	}
	if sumAttempts != total.Attempts || sumOutput != total.OutputTokens || sumDecode != total.DecodeMs {
		t.Fatalf("model buckets do not reconcile: %d/%d %d/%d %d/%d", sumAttempts, total.Attempts, sumOutput, total.OutputTokens, sumDecode, total.DecodeMs)
	}

	emptyTotal, emptyModels := aggregateModelRates(nil)
	if emptyModels == nil || len(emptyModels) != 0 || emptyTotal.Attempts != 0 || emptyTotal.OutputTPS != nil {
		t.Fatalf("empty model aggregate=%+v %v", emptyTotal, emptyModels)
	}
}

func TestAggregateProfileRates(t *testing.T) {
	okBool := tpsBool(true)
	mk := func(profile, session, worker string, output int, ttft, latency *int, finish string, streaming, final *bool) rateRow {
		r := tpsRow(output, ttft, latency, finish, streaming, final)
		r.profileName, r.sessionID, r.worker = profile, session, worker
		return r
	}
	rows := []rateRow{
		// p1: 500 tps; p2: 100 tps → global weighted = 200*1000/1200 = 166.67 (not mean 300).
		mk("p1", "exp1-worker-i1", "worker", 100, tpsInt(100), tpsInt(300), FinishKindOK, okBool, okBool),
		mk("p2", "exp1-planner", "planner", 100, tpsInt(100), tpsInt(1100), FinishKindOK, okBool, okBool),
		// NULL profile → "" bucket with one old non-qualifying row.
		mk("", "", "", 50, nil, tpsInt(500), "", nil, nil),
	}
	global, byProfile := aggregateProfileRates(rows)
	if global.Attempts != 3 || global.Samples != 2 || global.OutputTokens != 200 || global.DecodeMs != 1200 {
		t.Fatalf("global=%+v", global)
	}
	approxFloat(t, "global weighted tps", global.OutputTPS, 200000.0/1200.0)
	if global.OutputTPS != nil && math.Abs(*global.OutputTPS-300) < 1 {
		t.Fatalf("global TPS equals naive average of profile rates: %v", *global.OutputTPS)
	}

	if len(byProfile) != 3 {
		t.Fatalf("by_profile=%+v, want 3", byProfile)
	}
	// Stable ascending profile-name order, NULL/empty profile first.
	if byProfile[0].ProfileName != "" || byProfile[1].ProfileName != "p1" || byProfile[2].ProfileName != "p2" {
		t.Fatalf("by_profile order=%q,%q,%q", byProfile[0].ProfileName, byProfile[1].ProfileName, byProfile[2].ProfileName)
	}
	if byProfile[0].Rate.Attempts != 1 || byProfile[0].Rate.Samples != 0 || byProfile[0].Rate.OutputTPS != nil {
		t.Fatalf("empty profile bucket=%+v", byProfile[0])
	}
	if byProfile[1].Rate.Attempts != 1 || byProfile[1].Rate.Samples != 1 || byProfile[1].Rate.OutputTokens != 100 || byProfile[1].Rate.DecodeMs != 200 {
		t.Fatalf("p1=%+v", byProfile[1])
	}
	approxFloat(t, "p1 tps", byProfile[1].Rate.OutputTPS, 500)
	approxFloat(t, "p2 tps", byProfile[2].Rate.OutputTPS, 100)

	emptyGlobal, emptyProfiles := aggregateProfileRates(nil)
	if emptyGlobal.Attempts != 0 || emptyGlobal.OutputTPS != nil || emptyProfiles == nil || len(emptyProfiles) != 0 {
		t.Fatalf("empty profile aggregate=%+v %v", emptyGlobal, emptyProfiles)
	}
}

// --- PostgreSQL-backed tests (skipped automatically when ARTEX_PG_DSN is unset) ---

type tpsInsertRow struct {
	taskID, expIDStr, worker, session, model, status, finish string
	profile                                                  string
	input, output, latency                                   int
	ttft                                                     *int
	streaming, final                                         *bool
	expID                                                    int64
}

func insertTPSRow(t *testing.T, d *DB, r tpsInsertRow) {
	t.Helper()
	u := &LLMUsage{
		TaskID: r.taskID, ExplorationID: r.expID, Worker: r.worker, Model: r.model,
		ProfileName: r.profile, LatencyMs: r.latency, InputTokens: r.input, OutputTokens: r.output,
		Status: r.status, SessionID: r.session, FinishKind: r.finish,
		Streaming: r.streaming, UsageFinal: r.final, TTFTMs: r.ttft,
	}
	if r.finish != "" || r.streaming != nil || r.final != nil || r.ttft != nil {
		u.OutputTokens = r.output
	}
	if err := d.InsertLLMUsage(u); err != nil {
		t.Fatalf("insert fixture row %+v: %v", r, err)
	}
}

func TestTaskRatesFromDB(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	// Register Close first and row cleanup later: t.Cleanup is LIFO, so the
	// DELETE runs while the pool is still open (a deferred Close would run
	// before t.Cleanup and silently make the cleanup fail).
	t.Cleanup(func() { _ = d.Close() })
	if err := d.EnsureLLMUsageTable(); err != nil {
		t.Fatal(err)
	}

	suffix := time.Now().UnixNano()
	profile := "tps-task-" + uuid.NewString()
	taskID := "tps-task-" + uuid.NewString()
	otherTask := "tps-other-" + uuid.NewString()
	expID := int64(700000000000 + suffix%1000000000)
	otherExp := expID + 1
	taskIDNumeric := strconv.FormatInt(expID, 10)
	if taskIDNumeric == taskID {
		t.Fatal("fixture precondition: task id must differ from exploration id")
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM llm_usage WHERE profile_name=$1`, profile) })

	okBool := tpsBool(true)
	mainSession := fmt.Sprintf("exp%d-main", expID)
	workerSession := fmt.Sprintf("exp%d-worker-i42", expID)
	plannerSession := fmt.Sprintf("exp%d-planner", expID)
	otherExpGoals := fmt.Sprintf("exp%d-goals", otherExp)
	otherExpMain := fmt.Sprintf("exp%d-main", otherExp)

	// r1: task_id match, main qualified 500 tps.
	insertTPSRow(t, d, tpsInsertRow{taskID: taskID, expID: expID, worker: "main", session: mainSession, model: "m1", profile: profile, input: 10, output: 100, latency: 300, ttft: tpsInt(100), finish: FinishKindOK, streaming: okBool, final: okBool, status: "ok"})
	// r2: task_id match, intent qualified 400 tps.
	insertTPSRow(t, d, tpsInsertRow{taskID: taskID, expID: expID, worker: "worker", session: workerSession, model: "m2", profile: profile, input: 20, output: 200, latency: 600, ttft: tpsInt(100), finish: FinishKindOK, streaming: okBool, final: okBool, status: "ok"})
	// r3: parsed-exploration fallback task_id (judge on a non-equal registry id):
	// only the OR exploration_id predicate sees it for Sessions; aux.
	insertTPSRow(t, d, tpsInsertRow{taskID: taskIDNumeric, expID: expID, worker: "judge", session: mainSession, model: "judge-model", profile: profile, input: 4, output: 30, latency: 100, ttft: tpsInt(10), finish: FinishKindOK, streaming: okBool, final: okBool, status: "ok"})
	// r4: exploration_id match with an unrelated task_id, planner → plan.
	insertTPSRow(t, d, tpsInsertRow{taskID: otherTask, expID: expID, worker: "planner", session: plannerSession, model: "m1", profile: profile, input: 5, output: 50, latency: 150, ttft: tpsInt(50), finish: FinishKindOK, streaming: okBool, final: okBool, status: "ok"})
	// r5: task_id match but exploration_id/other-session belongs to another exp → aux.
	insertTPSRow(t, d, tpsInsertRow{taskID: taskID, expID: expID, worker: "goals", session: otherExpGoals, model: "m2", profile: profile, input: 4, output: 40, latency: 140, ttft: tpsInt(40), finish: FinishKindOK, streaming: okBool, final: okBool, status: "ok"})
	// r6: unrelated task+exploration → never in scope.
	insertTPSRow(t, d, tpsInsertRow{taskID: otherTask, expID: otherExp, worker: "worker", session: otherExpMain, model: "m1", profile: profile, output: 999, latency: 1000, ttft: tpsInt(100), finish: FinishKindOK, streaming: okBool, final: okBool, status: "ok"})
	// r7: task_id match, old row with session in an intent bucket → attempts only.
	insertTPSRow(t, d, tpsInsertRow{taskID: taskID, expID: expID, worker: "worker", session: fmt.Sprintf("exp%d-worker-i7", expID), model: "m1", profile: profile, output: 60, latency: 200, status: "ok"})

	got, err := d.TaskSessionRates(taskID, expID)
	if err != nil {
		t.Fatalf("TaskSessionRates: %v", err)
	}
	// Scope: r1,r2,r3,r4,r5,r7 = 6 rows; r6 excluded. Samples: 5 qualified.
	if got.Total.Attempts != 6 || got.Total.Samples != 5 || got.Total.OutputTokens != 420 || got.Total.DecodeMs != 990 {
		t.Fatalf("total=%+v, want attempts 6 samples 5 output 420 decode 990", got.Total)
	}
	approxFloat(t, "task total weighted tps", got.Total.OutputTPS, 420000.0/990.0)

	wantSessions := map[string]struct {
		attempts, samples, output, decode int
		tps                               float64
	}{
		"main:0":    {1, 1, 100, 200, 500},
		"intent:42": {1, 1, 200, 500, 400},
		"plan":      {1, 1, 50, 100, 500},
		"intent:7":  {1, 0, 0, 0, 0},
	}
	if len(got.Sessions) != len(wantSessions) {
		t.Fatalf("sessions=%v, want keys %v", got.Sessions, wantSessions)
	}
	for key, want := range wantSessions {
		s, ok := got.Sessions[key]
		if !ok {
			t.Fatalf("missing session key %q in %v", key, got.Sessions)
		}
		if s.Attempts != want.attempts || s.Samples != want.samples || s.OutputTokens != want.output || s.DecodeMs != want.decode {
			t.Fatalf("session %q=%+v, want %+v", key, s, want)
		}
		if want.samples > 0 {
			approxFloat(t, key+" tps", s.OutputTPS, want.tps)
		} else if s.OutputTPS != nil {
			t.Fatalf("session %q with 0 samples must have nil tps, got %v", key, *s.OutputTPS)
		}
	}
	// aux: judge fallback row + other-exp goals row.
	if got.Aux.Attempts != 2 || got.Aux.Samples != 2 || got.Aux.OutputTokens != 70 || got.Aux.DecodeMs != 190 {
		t.Fatalf("aux=%+v, want attempts 2 samples 2 output 70 decode 190", got.Aux)
	}
	approxFloat(t, "aux weighted tps", got.Aux.OutputTPS, 70000.0/190.0)

	// A widely different (or absent) task id/exp has no rows → zero/null stats.
	none, err := d.TaskSessionRates("tps-missing-"+uuid.NewString(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if none.Total.Attempts != 0 || none.Total.Samples != 0 || none.Total.OutputTPS != nil || none.Aux.Attempts != 0 || none.Sessions == nil || len(none.Sessions) != 0 {
		t.Fatalf("missing task rates=%+v", none)
	}

	// By-model is now scoped like Sessions/archive: task_id OR exploration_id.
	// r3 (fallback task_id=expID) and r4 (other task_id but exploration matches)
	// are included, so the by-model total equals the Sessions total exactly.
	total, byModel, err := d.TaskModelRatesScoped(taskID, expID)
	if err != nil {
		t.Fatalf("TaskModelRatesScoped: %v", err)
	}
	// Scope: r1,r2,r3,r4,r5,r7 = 6 attempts; 5 qualified (r7 old); output 420,
	// decode 990 — identical to got.Total above.
	if total.Attempts != got.Total.Attempts || total.Samples != got.Total.Samples ||
		total.OutputTokens != got.Total.OutputTokens || total.DecodeMs != got.Total.DecodeMs {
		t.Fatalf("model total=%+v, want same scope totals as Sessions %+v", total, got.Total)
	}
	approxFloat(t, "model total weighted tps", total.OutputTPS, 420000.0/990.0)
	if len(byModel) != 3 {
		t.Fatalf("by-model keys=%v, want m1, m2, judge-model", byModel)
	}
	// m1: r1 qualified 500, r4 qualified 500, r7 old → attempts 3/samples 2/output 150/decode 300.
	m1 := byModel["m1"]
	if m1.Attempts != 3 || m1.Samples != 2 || m1.OutputTokens != 150 || m1.DecodeMs != 300 {
		t.Fatalf("m1=%+v", m1)
	}
	approxFloat(t, "m1 tps", m1.OutputTPS, 500)
	// m2: r2 (200/500) + r5 (40/100) → attempts 2/samples 2/output 240/decode 600.
	m2 := byModel["m2"]
	if m2.Attempts != 2 || m2.Samples != 2 || m2.OutputTokens != 240 || m2.DecodeMs != 600 {
		t.Fatalf("m2=%+v", m2)
	}
	approxFloat(t, "m2 tps", m2.OutputTPS, 400)
	// judge-model: only r3 (fallback task_id=expID, exploration matches) → attempts 1/samples 1/output 30/decode 90.
	judgeModel := byModel["judge-model"]
	if judgeModel.Attempts != 1 || judgeModel.Samples != 1 || judgeModel.OutputTokens != 30 || judgeModel.DecodeMs != 90 {
		t.Fatalf("judge-model=%+v", judgeModel)
	}
	approxFloat(t, "judge-model tps", judgeModel.OutputTPS, 30000.0/90.0)
	// Model buckets partition the scoped rows: attempts/samples/sums reconcile.
	sumAttempts, sumSamples, sumOutput, sumDecode := 0, 0, 0, 0
	for _, m := range byModel {
		sumAttempts += m.Attempts
		sumSamples += m.Samples
		sumOutput += m.OutputTokens
		sumDecode += m.DecodeMs
	}
	if sumAttempts != total.Attempts || sumSamples != total.Samples || sumOutput != total.OutputTokens || sumDecode != total.DecodeMs {
		t.Fatalf("model buckets do not reconcile with scoped total: %d/%d %d/%d %d/%d %d/%d",
			sumAttempts, total.Attempts, sumSamples, total.Samples, sumOutput, total.OutputTokens, sumDecode, total.DecodeMs)
	}

	// Scoped old token fields cover the same 6 rows: m1(r1,r4,r7: calls 3,
	// input 15, output 210), m2(r2,r5: calls 2, input 24, output 240),
	// judge-model(r3: calls 1, input 4, output 30). The fallback row r3 and
	// other-task-id row r4 are now included (they were missing under task_id-only).
	scopedModels, err := d.TokenByModelScoped(taskID, expID)
	if err != nil {
		t.Fatalf("TokenByModelScoped: %v", err)
	}
	if len(scopedModels) != 3 {
		t.Fatalf("scoped models=%+v, want 3", scopedModels)
	}
	scopedByModel := map[string]ModelTokenStat{}
	scopedCalls, scopedInput, scopedOutput := 0, 0, 0
	for _, m := range scopedModels {
		scopedByModel[m.Model] = m
		scopedCalls += m.Calls
		scopedInput += m.InputTokens
		scopedOutput += m.OutputTokens
	}
	if scopedCalls != 6 || scopedInput != 43 || scopedOutput != 480 {
		t.Fatalf("scoped token totals calls/input/output=%d/%d/%d, want 6/43/480", scopedCalls, scopedInput, scopedOutput)
	}
	if m := scopedByModel["m1"]; m.Calls != 3 || m.InputTokens != 15 || m.OutputTokens != 210 {
		t.Fatalf("scoped m1=%+v, want calls3/input15/output210", m)
	}
	if m := scopedByModel["m2"]; m.Calls != 2 || m.InputTokens != 24 || m.OutputTokens != 240 {
		t.Fatalf("scoped m2=%+v, want calls2/input24/output240", m)
	}
	if m := scopedByModel["judge-model"]; m.Calls != 1 || m.InputTokens != 4 || m.OutputTokens != 30 {
		t.Fatalf("scoped judge-model=%+v, want calls1/input4/output30", m)
	}

	// Legacy unscoped methods remain available for callers without an
	// exploration id (and as the missing-task fallback): task_id-only scope.
	legacyTotal, legacyByModel, err := d.TaskModelRates(taskID)
	if err != nil {
		t.Fatalf("legacy TaskModelRates: %v", err)
	}
	// task_id-only: r1(m1), r2(m2), r5(m2), r7(old m1) → attempts 4/samples 3/output 340/decode 800.
	if legacyTotal.Attempts != 4 || legacyTotal.Samples != 3 || legacyTotal.OutputTokens != 340 || legacyTotal.DecodeMs != 800 {
		t.Fatalf("legacy model total=%+v, want attempts4/samples3/output340/decode800", legacyTotal)
	}
	if len(legacyByModel) != 2 || legacyByModel["m1"].Attempts != 2 || legacyByModel["m2"].Attempts != 2 {
		t.Fatalf("legacy by-model=%+v, want m1/m2 each 2 attempts", legacyByModel)
	}
	legacyModels, err := d.TokenByModel(taskID)
	if err != nil {
		t.Fatalf("legacy TokenByModel: %v", err)
	}
	if len(legacyModels) != 2 {
		t.Fatalf("legacy models=%+v, want m1/m2 only", legacyModels)
	}
}

func TestConversationRateFromDB(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := d.EnsureLLMUsageTable(); err != nil {
		t.Fatal(err)
	}
	profile := "tps-conv-" + uuid.NewString()
	convID := int64(700000000000 + time.Now().UnixNano()%1000000000)
	session := fmt.Sprintf("conv-%d", convID)
	otherSession := fmt.Sprintf("conv-%d", convID+1)
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM llm_usage WHERE profile_name=$1`, profile) })

	okBool := tpsBool(true)
	// Chat row (worker empty) qualified: 100/200 = 500 tps.
	insertTPSRow(t, d, tpsInsertRow{taskID: "", worker: "", session: session, model: "m", profile: profile, output: 100, latency: 220, ttft: tpsInt(20), finish: FinishKindOK, streaming: okBool, final: okBool, status: "ok"})
	// Chat old row (worker empty, no measurement): attempts + all-time e2e only.
	insertTPSRow(t, d, tpsInsertRow{worker: "", session: session, model: "m", profile: profile, output: 50, latency: 150, status: "ok"})
	// Judge and worker rows on the same session must be excluded from chat rate.
	insertTPSRow(t, d, tpsInsertRow{worker: "judge", session: session, model: "m", profile: profile, output: 30, latency: 100, ttft: tpsInt(10), finish: FinishKindOK, streaming: okBool, final: okBool, status: "ok"})
	insertTPSRow(t, d, tpsInsertRow{worker: "worker", session: session, model: "m", profile: profile, output: 30, latency: 100, ttft: tpsInt(10), finish: FinishKindOK, streaming: okBool, final: okBool, status: "ok"})
	// Task auto-title inherits the caller's session on a non-empty worker lane;
	// it must not leak into chat rate either.
	insertTPSRow(t, d, tpsInsertRow{worker: "auto_title", session: session, model: "m", profile: profile, output: 40, latency: 100, finish: FinishKindOK, streaming: tpsBool(false), status: "ok"})
	// Another conversation's chat row must not leak in.
	insertTPSRow(t, d, tpsInsertRow{worker: "", session: otherSession, model: "m", profile: profile, output: 999, latency: 1000, ttft: tpsInt(100), finish: FinishKindOK, streaming: okBool, final: okBool, status: "ok"})

	got, err := d.ConversationRate(convID)
	if err != nil {
		t.Fatalf("ConversationRate: %v", err)
	}
	if got.Attempts != 2 || got.Samples != 1 || got.OutputTokens != 100 || got.DecodeMs != 200 {
		t.Fatalf("conversation rate=%+v, want attempts 2 samples 1 output 100 decode 200", got)
	}
	approxFloat(t, "conversation output_tps", got.OutputTPS, 500)
	approxFloat(t, "conversation p50", got.P50TPS, 500)
	approxFloat(t, "conversation p90", got.P90TPS, 500)
	// TTFT independent: only the qualified chat row has ttft; judge is excluded.
	if got.TTFTSamples != 1 {
		t.Fatalf("ttft_samples=%d, want 1", got.TTFTSamples)
	}
	approxFloat(t, "conversation ttft p50", got.TTFTP50Ms, 20)
	approxFloat(t, "conversation ttft p90", got.TTFTP90Ms, 20)
	approxFloat(t, "conversation ttft avg", got.TTFTAvgMs, 20)
	// E2E since = 1 (first row), all-time = 2 (first + old chat row); sums 100/220 and 150/370.
	if got.E2ESamples != 1 || got.E2EAllTimeSamples != 2 {
		t.Fatalf("e2e since/all=%d/%d, want 1/2", got.E2ESamples, got.E2EAllTimeSamples)
	}
	approxFloat(t, "conversation e2e", got.E2ETPS, 100000.0/220.0)
	approxFloat(t, "conversation e2e all-time", got.E2EAllTimeTPS, 150000.0/370.0)

	// No rows for this conversation → all-zero stats with nil pointers, no error.
	missing, err := d.ConversationRate(convID + 999999)
	if err != nil {
		t.Fatal(err)
	}
	if missing.Attempts != 0 || missing.Samples != 0 || missing.OutputTPS != nil || missing.P50TPS != nil || missing.TTFTP50Ms != nil || missing.TTFTAvgMs != nil || missing.E2ETPS != nil || missing.E2EAllTimeTPS != nil {
		t.Fatalf("missing conversation rate=%+v", missing)
	}
	if zero, err := d.ConversationRate(0); err != nil || zero.Attempts != 0 || zero.Samples != 0 || zero.OutputTPS != nil {
		t.Fatalf("zero conversation id rate=%+v err=%v", zero, err)
	}
}

func TestGlobalRatesFromDB(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := d.EnsureLLMUsageTable(); err != nil {
		t.Fatal(err)
	}
	profileA := "tps-global-a-" + uuid.NewString()
	profileB := "tps-global-b-" + uuid.NewString()
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM llm_usage WHERE profile_name = ANY($1)`, []string{profileA, profileB})
	})

	okBool := tpsBool(true)
	insertTPSRow(t, d, tpsInsertRow{profile: profileA, worker: "worker", session: "exp1-worker-i1", model: "m", output: 100, latency: 300, ttft: tpsInt(100), finish: FinishKindOK, streaming: okBool, final: okBool, status: "ok"})
	insertTPSRow(t, d, tpsInsertRow{profile: profileB, worker: "worker", session: "exp1-worker-i2", model: "m", output: 100, latency: 1100, ttft: tpsInt(100), finish: FinishKindOK, streaming: okBool, final: okBool, status: "ok"})

	global, byProfile, err := d.GlobalRates()
	if err != nil {
		t.Fatalf("GlobalRates: %v", err)
	}
	byName := map[string]RateStats{}
	names := make([]string, 0, len(byProfile))
	for _, p := range byProfile {
		byName[p.ProfileName] = p.Rate
		names = append(names, p.ProfileName)
	}
	if !sort.StringsAreSorted(names) {
		t.Fatalf("by_profile not sorted by profile_name: %v", names)
	}
	a, ok := byName[profileA]
	if !ok {
		t.Fatalf("profile %q missing from global by_profile", profileA)
	}
	if a.Attempts != 1 || a.Samples != 1 || a.OutputTokens != 100 || a.DecodeMs != 200 {
		t.Fatalf("profile A=%+v", a)
	}
	approxFloat(t, "profile A tps", a.OutputTPS, 500)
	b, ok := byName[profileB]
	if !ok {
		t.Fatalf("profile %q missing from global by_profile", profileB)
	}
	if b.Attempts != 1 || b.Samples != 1 || b.OutputTokens != 100 || b.DecodeMs != 1000 {
		t.Fatalf("profile B=%+v", b)
	}
	approxFloat(t, "profile B tps", b.OutputTPS, 100)

	// The shared test DB may contain other rows, so assert the global is at least
	// the union of our rows and that its headline TPS is the weighted ratio of
	// its own aggregates (pure exact checks live in TestAggregateProfileRates).
	if global.Attempts < 2 || global.Samples < 2 || global.OutputTokens < 200 || global.DecodeMs < 1200 {
		t.Fatalf("global=%+v, want at least our 2 rows", global)
	}
	if global.OutputTPS == nil || global.P50TPS == nil || global.P90TPS == nil || global.E2EAllTimeTPS == nil {
		t.Fatalf("global rates missing aggregates: %+v", global)
	}
	approxFloat(t, "global output_tps = own weighted ratio", global.OutputTPS, float64(global.OutputTokens)*1000/float64(global.DecodeMs))
	// Our 500 tps and 100 tps profiles must not be averaged into 300 for the
	// global value unless other rows coincidentally offset it; the weighted value
	// is always traceable to the global sums.
	if math.Abs(*global.OutputTPS-300) < 1e-9 && !(global.OutputTokens == 200 && global.DecodeMs == 1200 && global.Attempts == 2) {
		t.Fatalf("global TPS looks like a profile average: %+v", global)
	}
}
