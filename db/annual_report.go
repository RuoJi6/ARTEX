package db

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// AnnualNamedCount is a generic non-identifying category/count pair
// (e.g. vulnerability class, asset type, tool key, skill name, agent key).
type AnnualNamedCount struct {
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

// AnnualModelUsage summarizes yearly LLM calls and token counts per model.
type AnnualModelUsage struct {
	Model        string `json:"model"`
	Calls        int64  `json:"calls"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	CacheRead    int64  `json:"cache_read"`
	CacheWrite   int64  `json:"cache_write"`
	TotalTokens  int64  `json:"total_tokens"`
}

// AnnualMonthStat holds pure aggregate counts for one calendar month (1..12).
type AnnualMonthStat struct {
	Month         int   `json:"month"`
	Findings      int64 `json:"findings"`
	Tasks         int64 `json:"tasks"`
	Conversations int64 `json:"conversations"`
	Total         int64 `json:"total"`
}

// AnnualHourStat holds pure aggregate counts for one hour of day (0..23).
type AnnualHourStat struct {
	Hour  int   `json:"hour"`
	Count int64 `json:"count"`
}

// AnnualDailyStat holds pure daily activity count for the yearly heatmap.
type AnnualDailyStat struct {
	Date  string `json:"date"` // YYYY-MM-DD
	Count int64  `json:"count"`
}

// AnnualFindingsStats contains count-only vulnerability and retest metrics.
// Deliberately omits titles, targets, evidence, and URLs for privacy.
type AnnualFindingsStats struct {
	Total          int64              `json:"total"`
	Critical       int64              `json:"critical"`
	High           int64              `json:"high"`
	Medium         int64              `json:"medium"`
	Low            int64              `json:"low"`
	Info           int64              `json:"info"`
	Confirmed      int64              `json:"confirmed"`
	Fixed          int64              `json:"fixed"`
	RetestsTotal   int64              `json:"retests_total"`
	RetestsFixed   int64              `json:"retests_fixed"`
	RetestsRepro   int64              `json:"retests_reproduced"`
	TopVulnClasses []AnnualNamedCount `json:"top_vuln_classes"`
	FirstFindingAt string             `json:"first_finding_at,omitempty"`
	PeakDay        string             `json:"peak_day,omitempty"`
	PeakDayCount   int64              `json:"peak_day_count"`
	PeakMonth      int                `json:"peak_month"`
	PeakMonthCount int64              `json:"peak_month_count"`
}

// AnnualTasksStats contains count-only task, exploration, and schedule metrics.
type AnnualTasksStats struct {
	Total            int64 `json:"total"`
	Completed        int64 `json:"completed"`
	ActiveRunSeconds int64 `json:"active_run_seconds"`
	ExplorationNodes int64 `json:"exploration_nodes"`
	SchedulesTotal   int64 `json:"schedules_total"`
	ScheduledTasks   int64 `json:"scheduled_tasks"`
	CompaniesTotal   int64 `json:"companies_total"`
}

// AnnualAssetsStats contains count-only asset coverage metrics by asset type.
type AnnualAssetsStats struct {
	Total  int64              `json:"total"`
	ByType []AnnualNamedCount `json:"by_type"`
}

// AnnualConversationsStats contains count-only conversation and follow-up metrics.
type AnnualConversationsStats struct {
	Total         int64              `json:"total"`
	Turns         int64              `json:"turns"`
	MainSessions  int64              `json:"main_sessions"`
	SideQuestions int64              `json:"side_questions"`
	TopAgents     []AnnualNamedCount `json:"top_agents"`
}

// AnnualArsenalStats contains count-only tool, skill, and LLM usage metrics.
type AnnualArsenalStats struct {
	ToolCallsTotal  int64              `json:"tool_calls_total"`
	TopTools        []AnnualNamedCount `json:"top_tools"`
	SkillCallsTotal int64              `json:"skill_calls_total"`
	TopSkills       []AnnualNamedCount `json:"top_skills"`
	LLMCalls        int64              `json:"llm_calls"`
	InputTokens     int64              `json:"input_tokens"`
	OutputTokens    int64              `json:"output_tokens"`
	CacheRead       int64              `json:"cache_read"`
	CacheWrite      int64              `json:"cache_write"`
	TotalTokens     int64              `json:"total_tokens"`
	CacheHitRate    float64            `json:"cache_hit_rate"`
	TopModels       []AnnualModelUsage `json:"top_models"`
}

// AnnualTrafficStats contains optional count-only captured traffic totals.
type AnnualTrafficStats struct {
	Available     bool  `json:"available"`
	HTTPExchanges int64 `json:"http_exchanges"`
	NetFlows      int64 `json:"net_flows"`
	DNSQueries    int64 `json:"dns_queries"`
	TotalRecords  int64 `json:"total_records"`
}

// AnnualRhythmStats contains yearly cadence, streak, monthly, hourly, and heatmap data.
type AnnualRhythmStats struct {
	ActiveDays        int               `json:"active_days"`
	LongestStreak     int               `json:"longest_streak"`
	StreakStart       string            `json:"streak_start,omitempty"`
	StreakEnd         string            `json:"streak_end,omitempty"`
	BestMonth         int               `json:"best_month"`
	BestMonthActivity int64             `json:"best_month_activity"`
	BestWeekday       int               `json:"best_weekday"` // 0=Sun..6=Sat, -1=none
	BestWeekdayCount  int64             `json:"best_weekday_count"`
	PeakHour          int               `json:"peak_hour"` // 0..23, -1=none
	FirstActivityDate string            `json:"first_activity_date,omitempty"`
	Monthly           []AnnualMonthStat `json:"monthly"`
	Hourly            []AnnualHourStat  `json:"hourly"`
	DailyHeatmap      []AnnualDailyStat `json:"daily_heatmap"`
}

// AnnualReport is the complete privacy-safe, count-only yearly summary.
type AnnualReport struct {
	Year          int                      `json:"year"`
	GeneratedAt   string                   `json:"generated_at"`
	WindowStart   string                   `json:"window_start"`
	WindowEnd     string                   `json:"window_end"`
	Timezone      string                   `json:"timezone"`
	HasData       bool                     `json:"has_data"`
	Seen          bool                     `json:"seen"`
	PersonaCode   string                   `json:"persona_code"`
	RankTier      string                   `json:"rank_tier"`
	Findings      AnnualFindingsStats      `json:"findings"`
	Tasks         AnnualTasksStats         `json:"tasks"`
	Assets        AnnualAssetsStats        `json:"assets"`
	Conversations AnnualConversationsStats `json:"conversations"`
	Arsenal       AnnualArsenalStats       `json:"arsenal"`
	Traffic       AnnualTrafficStats       `json:"traffic"`
	Rhythm        AnnualRhythmStats        `json:"rhythm"`
}

// AnnualReportSeenSettingKey returns the settings table key for a report year.
func AnnualReportSeenSettingKey(year int) string {
	return fmt.Sprintf("annual_report_%d_seen", year)
}

// AnnualReportWindow computes [start, end) for the requested year in loc.
// If now is within the target year, end is clamped to now so future dates are excluded.
func AnnualReportWindow(year int, now time.Time, loc *time.Location) (start, end time.Time) {
	if loc == nil {
		loc = time.Local
	}
	nowLocal := now.In(loc)
	start = time.Date(year, time.January, 1, 0, 0, 0, 0, loc)
	nextYear := time.Date(year+1, time.January, 1, 0, 0, 0, 0, loc)
	if nowLocal.Before(nextYear) && nowLocal.After(start) {
		end = nowLocal.Add(time.Second)
		if end.After(nextYear) {
			end = nextYear
		}
	} else {
		end = nextYear
	}
	return start, end
}

// BuildAnnualReport runs server-side PostgreSQL aggregate queries for a calendar year.
// It strictly returns aggregate counts and non-identifying category breakdowns.
func (d *DB) BuildAnnualReport(ctx context.Context, year int, now time.Time, loc *time.Location) (*AnnualReport, error) {
	if loc == nil {
		loc = time.Local
	}
	start, end := AnnualReportWindow(year, now, loc)
	_, offsetSec := now.In(loc).Zone()
	tzInterval := fmt.Sprintf("%d seconds", offsetSec)

	rep := &AnnualReport{
		Year:        year,
		GeneratedAt: now.In(loc).Format(time.RFC3339),
		WindowStart: start.Format(time.RFC3339),
		WindowEnd:   end.Format(time.RFC3339),
		Timezone:    formatUTCOffset(offsetSec),
		Findings: AnnualFindingsStats{
			TopVulnClasses: []AnnualNamedCount{},
		},
		Assets: AnnualAssetsStats{
			ByType: []AnnualNamedCount{},
		},
		Conversations: AnnualConversationsStats{
			TopAgents: []AnnualNamedCount{},
		},
		Arsenal: AnnualArsenalStats{
			TopTools:  []AnnualNamedCount{},
			TopSkills: []AnnualNamedCount{},
			TopModels: []AnnualModelUsage{},
		},
		Rhythm: AnnualRhythmStats{
			BestWeekday:  -1,
			PeakHour:     -1,
			Monthly:      makeEmptyMonthly(),
			Hourly:       makeEmptyHourly(),
			DailyHeatmap: []AnnualDailyStat{},
		},
	}

	if err := d.queryAnnualFindings(ctx, start, end, tzInterval, &rep.Findings); err != nil {
		return nil, fmt.Errorf("annual findings: %w", err)
	}
	if err := d.queryAnnualTasks(ctx, start, end, &rep.Tasks); err != nil {
		return nil, fmt.Errorf("annual tasks: %w", err)
	}
	if err := d.queryAnnualAssets(ctx, start, end, &rep.Assets); err != nil {
		return nil, fmt.Errorf("annual assets: %w", err)
	}
	if err := d.queryAnnualConversations(ctx, start, end, &rep.Conversations); err != nil {
		return nil, fmt.Errorf("annual conversations: %w", err)
	}
	if err := d.queryAnnualArsenal(ctx, start, end, &rep.Arsenal); err != nil {
		return nil, fmt.Errorf("annual arsenal: %w", err)
	}
	if err := d.queryAnnualRhythm(ctx, start, end, tzInterval, &rep.Rhythm); err != nil {
		return nil, fmt.Errorf("annual rhythm: %w", err)
	}

	if val, ok, err := d.GetSetting(AnnualReportSeenSettingKey(year)); err == nil && ok {
		v := strings.TrimSpace(strings.ToLower(val))
		rep.Seen = v == "1" || v == "true" || v == "yes"
	}

	rep.HasData = rep.Findings.Total > 0 || rep.Tasks.Total > 0 || rep.Conversations.Total > 0
	rep.PersonaCode, rep.RankTier = ComputeAnnualPersonaAndRank(rep)
	return rep, nil
}

func (d *DB) queryAnnualFindings(ctx context.Context, start, end time.Time, tzInterval string, out *AnnualFindingsStats) error {
	var firstAt sql.NullString
	err := d.QueryRowContext(ctx, `
SELECT
	COUNT(*),
	COUNT(*) FILTER (WHERE LOWER(severity) = 'critical'),
	COUNT(*) FILTER (WHERE LOWER(severity) = 'high'),
	COUNT(*) FILTER (WHERE LOWER(severity) = 'medium'),
	COUNT(*) FILTER (WHERE LOWER(severity) = 'low'),
	COUNT(*) FILTER (WHERE LOWER(severity) NOT IN ('critical','high','medium','low')),
	COUNT(*) FILTER (WHERE LOWER(status) = 'confirmed'),
	COUNT(*) FILTER (WHERE LOWER(status) IN ('fixed','resolved')),
	TO_CHAR(MIN(created_at AT TIME ZONE 'UTC' + $3::interval), 'YYYY-MM-DD')
FROM findings
WHERE created_at >= $1 AND created_at < $2
`, start, end, tzInterval).Scan(
		&out.Total,
		&out.Critical,
		&out.High,
		&out.Medium,
		&out.Low,
		&out.Info,
		&out.Confirmed,
		&out.Fixed,
		&firstAt,
	)
	if err != nil {
		return err
	}
	if firstAt.Valid {
		out.FirstFindingAt = firstAt.String
	}

	if err := d.QueryRowContext(ctx, `
SELECT
	COUNT(*),
	COUNT(*) FILTER (WHERE verdict = 'fixed'),
	COUNT(*) FILTER (WHERE verdict = 'reproduced')
FROM finding_retests
WHERE created_at >= $1 AND created_at < $2
`, start, end).Scan(&out.RetestsTotal, &out.RetestsFixed, &out.RetestsRepro); err != nil {
		return err
	}

	rows, err := d.QueryContext(ctx, `
SELECT COALESCE(NULLIF(BTRIM(vulnclass), ''), 'Other') AS cls, COUNT(*) AS cnt
FROM findings
WHERE created_at >= $1 AND created_at < $2
GROUP BY cls
ORDER BY cnt DESC, cls ASC
LIMIT 6
`, start, end)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var item AnnualNamedCount
		if err := rows.Scan(&item.Name, &item.Count); err != nil {
			return err
		}
		out.TopVulnClasses = append(out.TopVulnClasses, item)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	var peakDay sql.NullString
	var peakDayCnt int64
	err = d.QueryRowContext(ctx, `
SELECT TO_CHAR(created_at AT TIME ZONE 'UTC' + $3::interval, 'YYYY-MM-DD') AS day, COUNT(*) AS cnt
FROM findings
WHERE created_at >= $1 AND created_at < $2
GROUP BY day
ORDER BY cnt DESC, day ASC
LIMIT 1
`, start, end, tzInterval).Scan(&peakDay, &peakDayCnt)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if peakDay.Valid {
		out.PeakDay = peakDay.String
		out.PeakDayCount = peakDayCnt
	}

	var peakMonth int
	var peakMonthCnt int64
	err = d.QueryRowContext(ctx, `
SELECT EXTRACT(MONTH FROM (created_at AT TIME ZONE 'UTC' + $3::interval))::int AS m, COUNT(*) AS cnt
FROM findings
WHERE created_at >= $1 AND created_at < $2
GROUP BY m
ORDER BY cnt DESC, m ASC
LIMIT 1
`, start, end, tzInterval).Scan(&peakMonth, &peakMonthCnt)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if peakMonth >= 1 && peakMonth <= 12 {
		out.PeakMonth = peakMonth
		out.PeakMonthCount = peakMonthCnt
	}
	return nil
}

func (d *DB) queryAnnualTasks(ctx context.Context, start, end time.Time, out *AnnualTasksStats) error {
	if err := d.QueryRowContext(ctx, `
SELECT
	COUNT(*),
	COUNT(*) FILTER (WHERE status = 'done'),
	COALESCE(SUM(GREATEST(active_run_seconds, 0)), 0)
FROM tasks
WHERE deleted_at IS NULL AND created_at >= $1 AND created_at < $2
`, start, end).Scan(&out.Total, &out.Completed, &out.ActiveRunSeconds); err != nil {
		return err
	}

	if err := d.QueryRowContext(ctx, `
SELECT COUNT(*)
FROM exploration_nodes
WHERE created_at >= $1 AND created_at < $2
`, start, end).Scan(&out.ExplorationNodes); err != nil {
		return err
	}

	return d.QueryRowContext(ctx, `
SELECT
	(SELECT COUNT(*) FROM task_schedules WHERE created_at >= $1 AND created_at < $2),
	(SELECT COUNT(*) FROM task_schedule_tasks WHERE created_at >= $1 AND created_at < $2),
	(SELECT COUNT(*) FROM companies WHERE created_at >= $1 AND created_at < $2)
`, start, end).Scan(&out.SchedulesTotal, &out.ScheduledTasks, &out.CompaniesTotal)
}

func (d *DB) queryAnnualAssets(ctx context.Context, start, end time.Time, out *AnnualAssetsStats) error {
	rows, err := d.QueryContext(ctx, `
SELECT type, COUNT(*) AS cnt
FROM assets
WHERE created_at >= $1 AND created_at < $2
GROUP BY type
ORDER BY cnt DESC, type ASC
`, start, end)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var item AnnualNamedCount
		if err := rows.Scan(&item.Name, &item.Count); err != nil {
			return err
		}
		out.Total += item.Count
		out.ByType = append(out.ByType, item)
	}
	return rows.Err()
}

func (d *DB) queryAnnualConversations(ctx context.Context, start, end time.Time, out *AnnualConversationsStats) error {
	if err := d.QueryRowContext(ctx, `
SELECT
	(SELECT COUNT(*) FROM conversations WHERE created_at >= $1 AND created_at < $2),
	(SELECT COUNT(*) FROM conversation_activities WHERE created_at >= $1 AND created_at < $2 AND kind IN ('user','assistant','text')),
	(SELECT COUNT(*) FROM main_sessions WHERE created_at >= $1 AND created_at < $2),
	(SELECT COUNT(*) FROM side_question_requests WHERE created_at >= $1 AND created_at < $2)
`, start, end).Scan(&out.Total, &out.Turns, &out.MainSessions, &out.SideQuestions); err != nil {
		return err
	}

	rows, err := d.QueryContext(ctx, `
SELECT COALESCE(NULLIF(BTRIM(agent_key), ''), 'default') AS ak, COUNT(*) AS cnt
FROM conversations
WHERE created_at >= $1 AND created_at < $2
GROUP BY ak
ORDER BY cnt DESC, ak ASC
LIMIT 5
`, start, end)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var item AnnualNamedCount
		if err := rows.Scan(&item.Name, &item.Count); err != nil {
			return err
		}
		out.TopAgents = append(out.TopAgents, item)
	}
	return rows.Err()
}

func (d *DB) queryAnnualArsenal(ctx context.Context, start, end time.Time, out *AnnualArsenalStats) error {
	if err := d.QueryRowContext(ctx, `
SELECT COUNT(*) FROM tool_usage WHERE ts >= $1 AND ts < $2
`, start, end).Scan(&out.ToolCallsTotal); err != nil {
		return err
	}

	toolRows, err := d.QueryContext(ctx, `
SELECT tool_key, COUNT(*) AS cnt
FROM tool_usage
WHERE ts >= $1 AND ts < $2
GROUP BY tool_key
ORDER BY cnt DESC, tool_key ASC
LIMIT 5
`, start, end)
	if err != nil {
		return err
	}
	defer toolRows.Close()
	for toolRows.Next() {
		var item AnnualNamedCount
		if err := toolRows.Scan(&item.Name, &item.Count); err != nil {
			return err
		}
		out.TopTools = append(out.TopTools, item)
	}
	if err := toolRows.Err(); err != nil {
		return err
	}

	if err := d.QueryRowContext(ctx, `
SELECT COUNT(*) FROM skill_usage WHERE found = true AND ts >= $1 AND ts < $2
`, start, end).Scan(&out.SkillCallsTotal); err != nil {
		return err
	}

	skillRows, err := d.QueryContext(ctx, `
SELECT skill, COUNT(*) AS cnt
FROM skill_usage
WHERE found = true AND ts >= $1 AND ts < $2
GROUP BY skill
ORDER BY cnt DESC, skill ASC
LIMIT 5
`, start, end)
	if err != nil {
		return err
	}
	defer skillRows.Close()
	for skillRows.Next() {
		var item AnnualNamedCount
		if err := skillRows.Scan(&item.Name, &item.Count); err != nil {
			return err
		}
		out.TopSkills = append(out.TopSkills, item)
	}
	if err := skillRows.Err(); err != nil {
		return err
	}

	var llmTable sql.NullString
	if err := d.QueryRowContext(ctx, `SELECT to_regclass('llm_usage')::text`).Scan(&llmTable); err != nil {
		return err
	}
	if !llmTable.Valid || llmTable.String == "" {
		return nil
	}

	if err := d.QueryRowContext(ctx, `
SELECT
	COUNT(*),
	COALESCE(SUM(GREATEST(input_tokens, 0)), 0),
	COALESCE(SUM(GREATEST(output_tokens, 0)), 0),
	COALESCE(SUM(GREATEST(cache_read, 0)), 0),
	COALESCE(SUM(GREATEST(cache_write, 0)), 0)
FROM llm_usage
WHERE ts >= $1 AND ts < $2
`, start, end).Scan(&out.LLMCalls, &out.InputTokens, &out.OutputTokens, &out.CacheRead, &out.CacheWrite); err != nil {
		return err
	}
	out.TotalTokens = out.InputTokens + out.OutputTokens + out.CacheRead + out.CacheWrite
	if denom := out.InputTokens + out.CacheRead; denom > 0 {
		out.CacheHitRate = math.Round((float64(out.CacheRead)/float64(denom))*1000) / 10
	}

	modelRows, err := d.QueryContext(ctx, `
SELECT
	COALESCE(NULLIF(BTRIM(model), ''), 'unknown') AS m,
	COUNT(*) AS calls,
	COALESCE(SUM(GREATEST(input_tokens, 0)), 0) AS inp,
	COALESCE(SUM(GREATEST(output_tokens, 0)), 0) AS outp,
	COALESCE(SUM(GREATEST(cache_read, 0)), 0) AS cr,
	COALESCE(SUM(GREATEST(cache_write, 0)), 0) AS cw
FROM llm_usage
WHERE ts >= $1 AND ts < $2
GROUP BY m
ORDER BY (COALESCE(SUM(GREATEST(input_tokens, 0)), 0) + COALESCE(SUM(GREATEST(output_tokens, 0)), 0) + COALESCE(SUM(GREATEST(cache_read, 0)), 0) + COALESCE(SUM(GREATEST(cache_write, 0)), 0)) DESC, calls DESC, m ASC
LIMIT 5
`, start, end)
	if err != nil {
		return err
	}
	defer modelRows.Close()
	for modelRows.Next() {
		var mu AnnualModelUsage
		if err := modelRows.Scan(&mu.Model, &mu.Calls, &mu.InputTokens, &mu.OutputTokens, &mu.CacheRead, &mu.CacheWrite); err != nil {
			return err
		}
		mu.TotalTokens = mu.InputTokens + mu.OutputTokens + mu.CacheRead + mu.CacheWrite
		out.TopModels = append(out.TopModels, mu)
	}
	return modelRows.Err()
}

func (d *DB) queryAnnualRhythm(ctx context.Context, start, end time.Time, tzInterval string, out *AnnualRhythmStats) error {
	mRows, err := d.QueryContext(ctx, `
WITH events AS (
	SELECT EXTRACT(MONTH FROM (created_at AT TIME ZONE 'UTC' + $3::interval))::int AS m, 'finding' AS kind
	FROM findings WHERE created_at >= $1 AND created_at < $2
	UNION ALL
	SELECT EXTRACT(MONTH FROM (created_at AT TIME ZONE 'UTC' + $3::interval))::int AS m, 'task' AS kind
	FROM tasks WHERE deleted_at IS NULL AND created_at >= $1 AND created_at < $2
	UNION ALL
	SELECT EXTRACT(MONTH FROM (created_at AT TIME ZONE 'UTC' + $3::interval))::int AS m, 'conv' AS kind
	FROM conversations WHERE created_at >= $1 AND created_at < $2
)
SELECT
	m,
	COUNT(*) FILTER (WHERE kind = 'finding'),
	COUNT(*) FILTER (WHERE kind = 'task'),
	COUNT(*) FILTER (WHERE kind = 'conv')
FROM events
GROUP BY m
ORDER BY m ASC
`, start, end, tzInterval)
	if err != nil {
		return err
	}
	defer mRows.Close()
	for mRows.Next() {
		var m int
		var fCnt, tCnt, cCnt int64
		if err := mRows.Scan(&m, &fCnt, &tCnt, &cCnt); err != nil {
			return err
		}
		if m >= 1 && m <= 12 {
			total := fCnt + tCnt + cCnt
			out.Monthly[m-1] = AnnualMonthStat{
				Month:         m,
				Findings:      fCnt,
				Tasks:         tCnt,
				Conversations: cCnt,
				Total:         total,
			}
			if total > out.BestMonthActivity {
				out.BestMonthActivity = total
				out.BestMonth = m
			}
		}
	}
	if err := mRows.Err(); err != nil {
		return err
	}

	hRows, err := d.QueryContext(ctx, `
WITH events AS (
	SELECT EXTRACT(HOUR FROM (created_at AT TIME ZONE 'UTC' + $3::interval))::int AS h
	FROM findings WHERE created_at >= $1 AND created_at < $2
	UNION ALL
	SELECT EXTRACT(HOUR FROM (created_at AT TIME ZONE 'UTC' + $3::interval))::int AS h
	FROM tasks WHERE deleted_at IS NULL AND created_at >= $1 AND created_at < $2
	UNION ALL
	SELECT EXTRACT(HOUR FROM (created_at AT TIME ZONE 'UTC' + $3::interval))::int AS h
	FROM conversations WHERE created_at >= $1 AND created_at < $2
)
SELECT h, COUNT(*)
FROM events
GROUP BY h
ORDER BY h ASC
`, start, end, tzInterval)
	if err != nil {
		return err
	}
	defer hRows.Close()
	var peakHourCount int64
	for hRows.Next() {
		var h int
		var cnt int64
		if err := hRows.Scan(&h, &cnt); err != nil {
			return err
		}
		if h >= 0 && h <= 23 {
			out.Hourly[h].Count = cnt
			if cnt > peakHourCount {
				peakHourCount = cnt
				out.PeakHour = h
			}
		}
	}
	if err := hRows.Err(); err != nil {
		return err
	}

	dRows, err := d.QueryContext(ctx, `
WITH events AS (
	SELECT (created_at AT TIME ZONE 'UTC' + $3::interval)::date AS d
	FROM findings WHERE created_at >= $1 AND created_at < $2
	UNION ALL
	SELECT (created_at AT TIME ZONE 'UTC' + $3::interval)::date AS d
	FROM tasks WHERE deleted_at IS NULL AND created_at >= $1 AND created_at < $2
	UNION ALL
	SELECT (created_at AT TIME ZONE 'UTC' + $3::interval)::date AS d
	FROM conversations WHERE created_at >= $1 AND created_at < $2
)
SELECT TO_CHAR(d, 'YYYY-MM-DD') AS day, COUNT(*) AS cnt
FROM events
GROUP BY d
ORDER BY d ASC
`, start, end, tzInterval)
	if err != nil {
		return err
	}
	defer dRows.Close()
	var daily []AnnualDailyStat
	for dRows.Next() {
		var item AnnualDailyStat
		if err := dRows.Scan(&item.Date, &item.Count); err != nil {
			return err
		}
		daily = append(daily, item)
	}
	if err := dRows.Err(); err != nil {
		return err
	}

	ApplyDailyRhythmMetrics(daily, out)
	return nil
}

// ApplyDailyRhythmMetrics computes active days, longest consecutive streak,
// best weekday, and first activity date from daily count rows.
func ApplyDailyRhythmMetrics(daily []AnnualDailyStat, out *AnnualRhythmStats) {
	if out == nil {
		return
	}
	if len(daily) == 0 {
		out.DailyHeatmap = []AnnualDailyStat{}
		return
	}
	sorted := make([]AnnualDailyStat, len(daily))
	copy(sorted, daily)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Date < sorted[j].Date })

	out.DailyHeatmap = sorted
	out.ActiveDays = len(sorted)
	out.FirstActivityDate = sorted[0].Date

	var weekdayCounts [7]int64
	var bestStreak, curStreak int
	var bestStart, bestEnd, curStart string
	var prevDate time.Time
	hasPrev := false

	for _, item := range sorted {
		if item.Count <= 0 {
			continue
		}
		dt, err := time.Parse("2006-01-02", item.Date)
		if err != nil {
			continue
		}
		wd := int(dt.Weekday()) // 0=Sunday..6=Saturday
		weekdayCounts[wd] += item.Count

		if hasPrev && int(dt.Sub(prevDate).Hours()/24+0.5) == 1 {
			curStreak++
		} else {
			curStreak = 1
			curStart = item.Date
		}
		prevDate = dt
		hasPrev = true

		if curStreak > bestStreak {
			bestStreak = curStreak
			bestStart = curStart
			bestEnd = item.Date
		}
	}

	out.LongestStreak = bestStreak
	out.StreakStart = bestStart
	out.StreakEnd = bestEnd

	var bestWDCount int64
	bestWD := -1
	for wd := range 7 {
		if weekdayCounts[wd] > bestWDCount {
			bestWDCount = weekdayCounts[wd]
			bestWD = wd
		}
	}
	out.BestWeekday = bestWD
	out.BestWeekdayCount = bestWDCount
}

// ComputeAnnualPersonaAndRank derives deterministic, data-backed persona and rank
// codes for the wrapped story without inventing ungrounded metrics.
func ComputeAnnualPersonaAndRank(rep *AnnualReport) (personaCode string, rankTier string) {
	if rep == nil {
		return "steady_operator", "rookie"
	}

	hours := rep.Tasks.ActiveRunSeconds / 3600
	score := rep.Findings.Total*10 +
		(rep.Findings.Critical+rep.Findings.High)*15 +
		rep.Tasks.Total*4 +
		rep.Conversations.Total*2 +
		int64(rep.Rhythm.ActiveDays)*3 +
		hours

	switch {
	case score >= 2500:
		rankTier = "god_mode"
	case score >= 1000:
		rankTier = "elite_class"
	case score >= 350:
		rankTier = "ninja"
	case score >= 80:
		rankTier = "specialist"
	default:
		rankTier = "rookie"
	}

	switch {
	case rep.Findings.Critical+rep.Findings.High >= 10 &&
		rep.Findings.Total > 0 &&
		float64(rep.Findings.Critical+rep.Findings.High)/float64(rep.Findings.Total) >= 0.25:
		personaCode = "critical_slayer"
	case rep.Rhythm.PeakHour >= 22 || (rep.Rhythm.PeakHour >= 0 && rep.Rhythm.PeakHour <= 4):
		personaCode = "night_hunter"
	case rep.Rhythm.LongestStreak >= 14:
		personaCode = "iron_streak"
	case rep.Arsenal.CacheHitRate >= 50 && rep.Arsenal.TotalTokens >= 1_000_000:
		personaCode = "cache_master"
	case hours >= 100 || rep.Tasks.ExplorationNodes >= 5000:
		personaCode = "deep_explorer"
	case rep.Arsenal.ToolCallsTotal >= 1000:
		personaCode = "arsenal_ace"
	default:
		personaCode = "steady_operator"
	}
	return personaCode, rankTier
}

func makeEmptyMonthly() []AnnualMonthStat {
	out := make([]AnnualMonthStat, 12)
	for i := range 12 {
		out[i] = AnnualMonthStat{Month: i + 1}
	}
	return out
}

func makeEmptyHourly() []AnnualHourStat {
	out := make([]AnnualHourStat, 24)
	for i := range 24 {
		out[i] = AnnualHourStat{Hour: i}
	}
	return out
}

func formatUTCOffset(offsetSec int) string {
	sign := "+"
	if offsetSec < 0 {
		sign = "-"
		offsetSec = -offsetSec
	}
	h := offsetSec / 3600
	m := (offsetSec % 3600) / 60
	return fmt.Sprintf("UTC%s%02d:%02d", sign, h, m)
}
