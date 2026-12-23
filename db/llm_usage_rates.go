package db

import (
	"database/sql"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// RateStats is the single response shape for LLM output-speed (TPS) and
// first-output latency statistics, shared by every rates API. All new fields are
// snake_case; TPS/percentile pointers are nil (JSON null) whenever the scope has
// no eligible sample.
//
// One llm_usage row is one provider attempt. The main TPS definition ("A", DSH
// aligned) covers first non-empty output event → call finish (latency_ms), so:
//
//	decode_ms = latency_ms - ttft_ms
//	per-call TPS = output_tokens * 1000 / decode_ms
//	output_tps   = Σ output_tokens * 1000 / Σ decode_ms   (weighted, never a mean of TPS)
//
// Only successful streaming calls with a final non-zero usage, positive output
// and a positive decode window are qualified. See rateAccumulator.add for the
// exact single-source predicates; every API/group uses that same code.
type RateStats struct {
	Samples           int      `json:"samples"`
	Attempts          int      `json:"attempts"`
	OutputTokens      int      `json:"output_tokens"`
	DecodeMs          int      `json:"decode_ms"`
	OutputTPS         *float64 `json:"output_tps"`
	P50TPS            *float64 `json:"p50_tps"`
	P90TPS            *float64 `json:"p90_tps"`
	TTFTSamples       int      `json:"ttft_samples"`
	TTFTP50Ms         *float64 `json:"ttft_p50_ms"`
	TTFTP90Ms         *float64 `json:"ttft_p90_ms"`
	TTFTAvgMs         *float64 `json:"ttft_avg_ms"`
	E2ESamples        int      `json:"e2e_samples"`
	E2ETPS            *float64 `json:"e2e_tps"`
	E2EAllTimeSamples int      `json:"e2e_all_time_samples"`
	E2EAllTimeTPS     *float64 `json:"e2e_all_time_tps"`
}

// ProfileRateStats is one profile's bucket in GET /api/tokens/rates.
type ProfileRateStats struct {
	ProfileName string    `json:"profile_name"`
	Rate        RateStats `json:"rate"`
}

// TaskRateStats is the rates block of GET /api/exploration/tokens. Total is the
// aggregate over every in-scope task row; Sessions holds visible agent sessions
// keyed exactly like the existing tokenStats session keys; Aux is everything
// else (judge/compactor/btw/credential/legacy/unmapped rows). Total = sessions ∪
// aux aggregated together, so Attempts always equals the sum of the buckets.
type TaskRateStats struct {
	Total    RateStats            `json:"total"`
	Sessions map[string]RateStats `json:"sessions"`
	Aux      RateStats            `json:"aux"`
}

// rateRow is the minimal projection needed for qualification and grouping.
// Nullable measurement columns stay sql.Null* so SQL NULL and a measured zero
// remain distinguishable until the qualification predicate decides.
type rateRow struct {
	profileName  string
	worker       string
	sessionID    string
	model        string
	status       string
	outputTokens int
	latencyMs    sql.NullInt64
	ttftMs       sql.NullInt64
	finishKind   sql.NullString
	streaming    sql.NullBool
	usageFinal   sql.NullBool
}

// finishKindValue maps SQL NULL and the normalized empty string to "" ("not
// recorded", i.e. old rows / non-Recorder inserts).
func (r *rateRow) finishKindValue() string {
	if !r.finishKind.Valid {
		return ""
	}
	return r.finishKind.String
}

// rateRowSelect is the one column projection used for every rates scope. Model
// and profile are normalized in Go exactly like the existing token queries:
// NULL/empty model becomes "(unknown)" only when grouping by model; profile
// NULL becomes "". Worker/session NULL both read as "".
const rateRowSelect = `SELECT COALESCE(profile_name,''), COALESCE(worker,''), COALESCE(session_id,''),
       COALESCE(model,''), COALESCE(status,''), COALESCE(output_tokens,0),
       latency_ms, ttft_ms, finish_kind, streaming, usage_final
FROM llm_usage `

func (d *DB) queryRateRows(where string, args ...any) ([]rateRow, error) {
	rows, err := d.Query(rateRowSelect+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []rateRow{}
	for rows.Next() {
		var r rateRow
		if err := rows.Scan(&r.profileName, &r.worker, &r.sessionID, &r.model, &r.status,
			&r.outputTokens, &r.latencyMs, &r.ttftMs, &r.finishKind, &r.streaming, &r.usageFinal); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// rateAccumulator is the only place that implements TPS/TTFT/e2e qualification
// and aggregation. SQL only selects rows for a scope; grouping and math happen
// here so per-model, per-session, per-profile and global numbers cannot drift.
type rateAccumulator struct {
	attempts    int
	samples     int
	output      int64
	decodeMs    int64
	tpsValues   []float64
	ttftSamples int
	ttftValues  []float64
	ttftSumMs   int64

	e2eSamples int
	e2eOutput  int64
	e2eLatency int64

	e2eAllSamples int
	e2eAllOutput  int64
	e2eAllLatency int64
}

func (a *rateAccumulator) add(r *rateRow) {
	a.attempts++

	finishKind := r.finishKindValue()
	streaming := r.streaming.Valid && r.streaming.Bool
	output := r.outputTokens

	// TPS sample (the single qualification predicate for decode speed):
	//   streaming AND finish_kind='ok' AND usage_final AND output_tokens>0
	//   AND ttft_ms IS NOT NULL AND decode_ms>0
	// decode_ms = latency_ms - ttft_ms (first output → call finish; includes the
	// final usage/stream-tail wait, excludes prefilling and any retry before this
	// Recorder attempt). No N>=10 / decode>=200ms threshold (DSH aligned).
	if streaming && finishKind == FinishKindOK && r.usageFinal.Valid && r.usageFinal.Bool &&
		output > 0 && r.ttftMs.Valid && r.latencyMs.Valid {
		decode := r.latencyMs.Int64 - r.ttftMs.Int64
		if decode > 0 {
			a.samples++
			a.output += int64(output)
			a.decodeMs += decode
			a.tpsValues = append(a.tpsValues, float64(output)*1000/float64(decode))
		}
	}

	// TTFT is an independent sample set: successful streaming calls with a
	// measured first output, regardless of output volume or usage_final (short
	// outputs and attempts whose tail usage never arrived still measure TTFT).
	if streaming && finishKind == FinishKindOK && r.ttftMs.Valid {
		a.ttftSamples++
		a.ttftValues = append(a.ttftValues, float64(r.ttftMs.Int64))
		a.ttftSumMs += r.ttftMs.Int64
	}

	// End-to-end output rate reference (never mixed into TPS): successful calls
	// with positive output and a positive full latency. Old rows (finish_kind
	// NULL) can contribute to the all-time figure only; post-upgrade rows have a
	// non-NULL finish_kind and additionally must be 'ok' (consumer_stopped rows
	// can still carry status='ok' for backward compatibility).
	if r.status == "ok" && output > 0 && r.latencyMs.Valid && r.latencyMs.Int64 > 0 &&
		(finishKind == "" || finishKind == FinishKindOK) {
		a.e2eAllSamples++
		a.e2eAllOutput += int64(output)
		a.e2eAllLatency += r.latencyMs.Int64
		if finishKind != "" {
			a.e2eSamples++
			a.e2eOutput += int64(output)
			a.e2eLatency += r.latencyMs.Int64
		}
	}
}

func (a *rateAccumulator) finish() RateStats {
	s := RateStats{
		Attempts:          a.attempts,
		Samples:           a.samples,
		OutputTokens:      int(a.output),
		DecodeMs:          int(a.decodeMs),
		TTFTSamples:       a.ttftSamples,
		E2ESamples:        a.e2eSamples,
		E2EAllTimeSamples: a.e2eAllSamples,
	}
	if a.samples > 0 && a.decodeMs > 0 {
		s.OutputTPS = rateFloatPtr(float64(a.output) * 1000 / float64(a.decodeMs))
		sort.Float64s(a.tpsValues)
		s.P50TPS = rateFloatPtr(linearPercentile(a.tpsValues, 0.50))
		s.P90TPS = rateFloatPtr(linearPercentile(a.tpsValues, 0.90))
	}
	if a.ttftSamples > 0 {
		sort.Float64s(a.ttftValues)
		s.TTFTP50Ms = rateFloatPtr(linearPercentile(a.ttftValues, 0.50))
		s.TTFTP90Ms = rateFloatPtr(linearPercentile(a.ttftValues, 0.90))
		// Equal-weight mean over the same independent TTFT sample set (DSH's
		// TTFT average semantics). Kept alongside p50/p90 for compatibility.
		s.TTFTAvgMs = rateFloatPtr(float64(a.ttftSumMs) / float64(a.ttftSamples))
	}
	if a.e2eSamples > 0 && a.e2eLatency > 0 {
		s.E2ETPS = rateFloatPtr(float64(a.e2eOutput) * 1000 / float64(a.e2eLatency))
	}
	if a.e2eAllSamples > 0 && a.e2eAllLatency > 0 {
		s.E2EAllTimeTPS = rateFloatPtr(float64(a.e2eAllOutput) * 1000 / float64(a.e2eAllLatency))
	}
	return s
}

// linearPercentile returns the linearly interpolated percentile (same definition
// as PostgreSQL percentile_cont): rank = p*(n-1) over an ascending sorted slice.
func linearPercentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	if len(sorted) == 1 {
		return sorted[0]
	}
	pos := p * float64(len(sorted)-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	if lo < 0 {
		lo = 0
	}
	if hi >= len(sorted) {
		hi = len(sorted) - 1
	}
	if lo == hi || lo >= len(sorted) {
		return sorted[lo]
	}
	return sorted[lo] + (pos-float64(lo))*(sorted[hi]-sorted[lo])
}

func rateFloatPtr(v float64) *float64 { return &v }

func aggregateRates(rows []rateRow) RateStats {
	acc := &rateAccumulator{}
	for i := range rows {
		acc.add(&rows[i])
	}
	return acc.finish()
}

func aggregateTaskSessionRates(rows []rateRow, expID int64) TaskRateStats {
	total := &rateAccumulator{}
	aux := &rateAccumulator{}
	bySession := map[string]*rateAccumulator{}
	for i := range rows {
		r := &rows[i]
		total.add(r)
		key := taskSessionRateKey(r.worker, r.sessionID, expID)
		if key == "" {
			aux.add(r)
			continue
		}
		acc := bySession[key]
		if acc == nil {
			acc = &rateAccumulator{}
			bySession[key] = acc
		}
		acc.add(r)
	}
	out := TaskRateStats{
		Total:    total.finish(),
		Sessions: make(map[string]RateStats, len(bySession)),
		Aux:      aux.finish(),
	}
	for key, acc := range bySession {
		out.Sessions[key] = acc.finish()
	}
	return out
}

func aggregateModelRates(rows []rateRow) (RateStats, map[string]RateStats) {
	total := &rateAccumulator{}
	byModel := map[string]*rateAccumulator{}
	for i := range rows {
		r := &rows[i]
		total.add(r)
		key := r.model
		if key == "" {
			key = "(unknown)"
		}
		acc := byModel[key]
		if acc == nil {
			acc = &rateAccumulator{}
			byModel[key] = acc
		}
		acc.add(r)
	}
	out := make(map[string]RateStats, len(byModel))
	for key, acc := range byModel {
		out[key] = acc.finish()
	}
	return total.finish(), out
}

func aggregateProfileRates(rows []rateRow) (RateStats, []ProfileRateStats) {
	global := &rateAccumulator{}
	byProfile := map[string]*rateAccumulator{}
	for i := range rows {
		r := &rows[i]
		global.add(r)
		name := r.profileName
		acc := byProfile[name]
		if acc == nil {
			acc = &rateAccumulator{}
			byProfile[name] = acc
		}
		acc.add(r)
	}
	names := make([]string, 0, len(byProfile))
	for name := range byProfile {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]ProfileRateStats, 0, len(names))
	for _, name := range names {
		out = append(out, ProfileRateStats{ProfileName: name, Rate: byProfile[name].finish()})
	}
	return global.finish(), out
}

// parseRateID parses a decimal session suffix. allowZero distinguishes main
// segments (0 is valid) from worker-intent ids (must be positive). Only plain
// ASCII digits are accepted so malformed session shapes fall through to aux
// instead of being silently coerced.
func parseRateID(s string, allowZero bool) (int64, bool) {
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 || (!allowZero && n == 0) {
		return 0, false
	}
	return n, true
}

// taskSessionRateKey maps one llm_usage row to the existing Sessions-page
// session key, or "" for the aux bucket. Lane is checked before session shape:
//
//	worker=main   + exp<E>-main       → main:0
//	worker=main   + exp<E>-main-s<K>  → main:<K>   (K=0 folds into main:0)
//	worker=planner+ exp<E>-planner    → plan
//	worker=goals  + exp<E>-goals      → plan       (both share the plan bucket)
//	worker=worker + exp<E>-worker-i<M>→ intent:<M>
//	anything else (judge, compactor, btw, credential, empty, unknown,
//	other exploration's sessions, malformed ids) → "" (aux, never visible).
func taskSessionRateKey(worker, sessionID string, expID int64) string {
	if expID <= 0 {
		return ""
	}
	prefix := "exp" + strconv.FormatInt(expID, 10) + "-"
	if !strings.HasPrefix(sessionID, prefix) {
		return ""
	}
	rest := sessionID[len(prefix):]
	switch worker {
	case "main":
		if rest == "main" {
			return "main:0"
		}
		if strings.HasPrefix(rest, "main-s") {
			if seg, ok := parseRateID(rest[len("main-s"):], true); ok {
				if seg == 0 {
					return "main:0"
				}
				return "main:" + strconv.FormatInt(seg, 10)
			}
		}
	case "planner":
		if rest == "planner" {
			return "plan"
		}
	case "goals":
		if rest == "goals" {
			return "plan"
		}
	case "worker":
		if strings.HasPrefix(rest, "worker-i") {
			if id, ok := parseRateID(rest[len("worker-i"):], false); ok {
				return "intent:" + strconv.FormatInt(id, 10)
			}
		}
	}
	return ""
}

// GlobalRates aggregates the whole hot llm_usage ledger: one global rate plus a
// per-profile breakdown (NULL/empty profile grouped under ""). The global figure
// is computed directly from all rows (weighted Σoutput/Σdecode), not by averaging
// profile TPS. Archived ledgers are intentionally not merged.
func (d *DB) GlobalRates() (RateStats, []ProfileRateStats, error) {
	rows, err := d.queryRateRows("")
	if err != nil {
		return RateStats{}, nil, err
	}
	global, byProfile := aggregateProfileRates(rows)
	return global, byProfile, nil
}

// TaskSessionRates returns the rates block for GET /api/exploration/tokens.
// Scope matches archival (which deletes/reports rows by task_id OR exploration_id):
//
//	COALESCE(task_id,'') = taskID OR exploration_id = expID
//
// so fallback rows written with task_id = parsed exploration id (e.g. judge calls
// on tasks whose registry id differs from the exploration id) are still counted
// once. TaskModelRatesScoped and TokenByModelScoped use this same scope when the
// task's exploration id is known; only missing/unresolvable tasks fall back to
// the historical task_id-only filter.
func (d *DB) TaskSessionRates(taskID string, expID int64) (TaskRateStats, error) {
	rows, err := d.queryRateRows(`WHERE COALESCE(task_id,'') = $1 OR exploration_id = $2`, taskID, expID)
	if err != nil {
		return TaskRateStats{}, err
	}
	return aggregateTaskSessionRates(rows, expID), nil
}

// TaskModelRates is the fallback form of TaskModelRatesScoped(taskID, 0). It
// keeps the historical task_id-only filter and is retained for compatibility;
// the by-model API resolves the task's exploration id and calls the scoped form
// so token fields, per-model rates and total share the same task OR exploration
// scope as TaskSessionRates.
func (d *DB) TaskModelRates(taskID string) (RateStats, map[string]RateStats, error) {
	return d.TaskModelRatesScoped(taskID, 0)
}

// TaskModelRatesScoped aggregates one task's hot rows for the by-model
// response. With expID > 0 it uses the same task/exploration scope as
// TaskSessionRates and archival: COALESCE(task_id, empty-string) = taskID OR
// exploration_id = expID, so old token fields, per-model rates and total cover
// exactly the same rows as the Sessions rates total. With expID <= 0 it falls
// back to the historical task_id-only filter (missing/unresolvable task).
//
// It returns the task total across all rows plus per-model buckets keyed by the
// same normalized model name as TokenByModelScoped (empty/NULL model →
// "(unknown)"). Archived tasks have no hot rows and therefore return zero stats
// plus an empty map.
func (d *DB) TaskModelRatesScoped(taskID string, expID int64) (RateStats, map[string]RateStats, error) {
	where := `WHERE COALESCE(task_id,'') = $1`
	args := []any{taskID}
	if expID > 0 {
		where = `WHERE (COALESCE(task_id,'') = $1 OR exploration_id = $2)`
		args = append(args, expID)
	}
	rows, err := d.queryRateRows(where, args...)
	if err != nil {
		return RateStats{}, nil, err
	}
	total, byModel := aggregateModelRates(rows)
	return total, byModel, nil
}

// ConversationRate aggregates one chat conversation's own LLM calls: rows with
// session_id = 'conv-<id>' and an empty worker lane. The chat agent currently
// records worker=” (NULL/empty); judge/other task agents may inherit the same
// session but are tagged with a non-empty worker, so they are excluded here.
// task_id is intentionally not part of the predicate. Missing rows (or a
// nonexistent conversation id) yield the zero RateStats (samples=0, all null).
func (d *DB) ConversationRate(convID int64) (RateStats, error) {
	if convID <= 0 {
		return RateStats{}, nil
	}
	sessionID := fmt.Sprintf("conv-%d", convID)
	rows, err := d.queryRateRows(`WHERE session_id = $1 AND COALESCE(worker,'') = ''`, sessionID)
	if err != nil {
		return RateStats{}, err
	}
	return aggregateRates(rows), nil
}
