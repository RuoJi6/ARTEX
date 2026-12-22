package server

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/db"
)

// pgListCommands returns tool executions (any tool) from the activity table.
func (s *Server) pgListCommands(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page := atoiDefault(q.Get("page"), 0)
	size := atoiDefault(q.Get("size"), 50)
	keyword := q.Get("q")

	records, total, err := s.m.PG().ListCommands(commandTaskFilter(q.Get("task")), keyword, page, size)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"commands": records, "total": total})
}

// pgToolStats returns per-tool call counts for the tool-execution history, under
// the same task/keyword filters the list takes — the summary describes the whole
// filtered set, not the page on screen.
func (s *Server) pgToolStats(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	pg := s.m.PG()
	if pg == nil {
		writeJSON(w, 200, map[string]any{"stats": []db.ToolStat{}})
		return
	}
	stats, err := pg.ToolStats(commandTaskFilter(q.Get("task")), q.Get("q"))
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"stats": stats})
}

// commandTaskFilter parses the ?task= exploration id. Absent or unparsable → nil
// (no filter), matching the list endpoint's long-standing lenient behaviour.
func commandTaskFilter(v string) *int64 {
	if v == "" {
		return nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return nil
	}
	return &n
}

// pgListLLMRecords returns paginated LLM call records.
func (s *Server) pgListLLMRecords(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page := atoiDefault(q.Get("page"), 0)
	size := atoiDefault(q.Get("size"), 50)
	model := q.Get("model")
	session := q.Get("session")
	task := q.Get("task")

	records, total, err := s.m.PG().ListLLMRecords(model, session, task, page, size)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"records": records, "total": total})
}

// modelTokenRateDTO is the existing per-model token aggregate plus the new
// TPS/TTFT stats for that model. Both use the same task/exploration scope as
// /api/exploration/tokens rates.
type modelTokenRateDTO struct {
	db.ModelTokenStat
	Rate db.RateStats `json:"rate"`
}

// pgTokenByModel returns a task's LLM token usage grouped by model, from the
// always-on llm_usage metering ledger. Accurate even with per-agent model bindings,
// pool rotation/failover, and interrupted runs (every call is metered on success or
// error). No recording toggle required.
//
// Scope is unified with /api/exploration/tokens and archival: the handler
// resolves the task's exploration id and both the legacy token fields and the
// rate stats cover COALESCE(task_id,'') = taskID OR exploration_id = expID.
// This includes fallback rows whose task_id is the parsed exploration id when
// tasks.id != exploration_id, so by-model total.attempts/samples/tokens equal
// the Sessions rates.total for the same task. A missing/unresolvable task has
// no exploration id and falls back to task_id-only (preserving the old
// behavior for deleted/unknown task ids). Archived tasks have no hot rows, so
// both are empty/zero.
func (s *Server) pgTokenByModel(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("task"))
	if id == "" {
		writeErr(w, 400, "missing task")
		return
	}
	pg := s.m.PG()
	if pg == nil {
		writeJSON(w, 200, map[string]any{"models": []db.ModelTokenStat{}, "total": db.RateStats{}})
		return
	}
	// Resolve the task so the scope covers both its registry id and its
	// exploration id (same predicate as TaskSessionRates). Unknown ids keep the
	// historical task_id-only fallback.
	rateTaskID := id
	var expID int64
	if t := s.m.ResolveTask(id); t != nil {
		rateTaskID = t.ID
		expID = t.ExpID
	}
	models, err := pg.TokenByModelScoped(rateTaskID, expID)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	total, modelRates, err := pg.TaskModelRatesScoped(rateTaskID, expID)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	out := make([]modelTokenRateDTO, 0, len(models))
	for _, m := range models {
		out = append(out, modelTokenRateDTO{ModelTokenStat: m, Rate: modelRates[m.Model]})
	}
	writeJSON(w, 200, map[string]any{"models": out, "total": total})
}

// pgTokenRates returns global TPS/TTFT stats over the whole hot llm_usage ledger
// plus a per-profile breakdown. The global rate is aggregated from all rows
// directly (Σoutput/Σdecode), not averaged from the per-profile rates. Archived
// tasks are intentionally not merged (speed is hot-data only).
func (s *Server) pgTokenRates(w http.ResponseWriter, r *http.Request) {
	pg := s.m.PG()
	if pg == nil {
		writeJSON(w, 200, map[string]any{"rate": db.RateStats{}, "by_profile": []db.ProfileRateStats{}})
		return
	}
	rate, byProfile, err := pg.GlobalRates()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if byProfile == nil {
		byProfile = []db.ProfileRateStats{}
	}
	writeJSON(w, 200, map[string]any{"rate": rate, "by_profile": byProfile})
}

// pgUsageStats returns global llm_usage aggregates for the dashboard's "new" token
// view: per-profile totals (all-time) + per-(profile, day) buckets for the daily
// chart. Sourced from the always-on metering ledger, so it is accurate across
// per-agent bindings, pool rotation, and interrupted runs.
func (s *Server) pgUsageStats(w http.ResponseWriter, r *http.Request) {
	pg := s.m.PG()
	if pg == nil {
		writeJSON(w, 200, map[string]any{"by_profile": []db.ProfileUsage{}, "daily": []db.ProfileDayUsage{}})
		return
	}
	days := atoiDefault(r.URL.Query().Get("days"), 365)
	byProfile, err := pg.UsageByProfile()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	daily, err := pg.UsageDaily(days)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"by_profile": byProfile, "daily": daily})
}

// pgLLMTasks returns distinct recorded tasks with counts, for the page's task
// picker (pick a task → filter the list, then delete its conversations).
func (s *Server) pgLLMTasks(w http.ResponseWriter, r *http.Request) {
	tasks, err := s.m.PG().LLMTasks()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"tasks": tasks})
}

// pgDeleteLLMRecords removes all LLM records for one exact task_id (the same
// match the task picker uses). Empty task → 400. Returns rows deleted.
func (s *Server) pgDeleteLLMRecords(w http.ResponseWriter, r *http.Request) {
	task := strings.TrimSpace(r.URL.Query().Get("task"))
	if task == "" {
		writeErr(w, 400, "missing task")
		return
	}
	n, err := s.m.PG().DeleteLLMRecords(task)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"deleted": n})
}

// pgGetLLMRecord returns a single LLM record with full request/response bodies.
func (s *Server) pgGetLLMRecord(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "invalid id")
		return
	}
	rec, err := s.m.PG().GetLLMRecord(id)
	if err != nil {
		writeErr(w, 404, "not found")
		return
	}
	writeJSON(w, 200, rec)
}
