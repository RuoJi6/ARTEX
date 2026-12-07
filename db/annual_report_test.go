package db

import (
	"testing"
	"time"
)

func TestAnnualReportWindow(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)

	// Mid-year: end clamps to now + 1s
	now := time.Date(2026, 12, 7, 15, 30, 0, 0, loc)
	start, end := AnnualReportWindow(2026, now, loc)
	wantStart := time.Date(2026, 1, 1, 0, 0, 0, 0, loc)
	wantEnd := now.Add(time.Second)
	if !start.Equal(wantStart) || !end.Equal(wantEnd) {
		t.Fatalf("mid-year window = [%v, %v), want [%v, %v)", start, end, wantStart, wantEnd)
	}

	// Past year: full calendar year
	pastNow := time.Date(2027, 2, 1, 10, 0, 0, 0, loc)
	start, end = AnnualReportWindow(2026, pastNow, loc)
	wantNext := time.Date(2027, 1, 1, 0, 0, 0, 0, loc)
	if !start.Equal(wantStart) || !end.Equal(wantNext) {
		t.Fatalf("past-year window = [%v, %v), want [%v, %v)", start, end, wantStart, wantNext)
	}
}

func TestApplyDailyRhythmMetrics(t *testing.T) {
	daily := []AnnualDailyStat{
		{Date: "2026-10-08", Count: 5}, // Thu
		{Date: "2026-10-01", Count: 2}, // Thu
		{Date: "2026-10-02", Count: 3}, // Fri
		{Date: "2026-10-03", Count: 1}, // Sat
		{Date: "2026-10-04", Count: 4}, // Sun
		{Date: "2026-10-09", Count: 2}, // Fri
	}
	out := &AnnualRhythmStats{BestWeekday: -1, PeakHour: -1}
	ApplyDailyRhythmMetrics(daily, out)

	if out.ActiveDays != 6 {
		t.Fatalf("ActiveDays = %d, want 6", out.ActiveDays)
	}
	if out.FirstActivityDate != "2026-10-01" {
		t.Fatalf("FirstActivityDate = %q, want 2026-10-01", out.FirstActivityDate)
	}
	if out.LongestStreak != 4 || out.StreakStart != "2026-10-01" || out.StreakEnd != "2026-10-04" {
		t.Fatalf("LongestStreak = %d (%s..%s), want 4 (2026-10-01..2026-10-04)", out.LongestStreak, out.StreakStart, out.StreakEnd)
	}
	// Thu = 2 + 5 = 7, Fri = 3 + 2 = 5, Sun = 4, Sat = 1
	if out.BestWeekday != int(time.Thursday) || out.BestWeekdayCount != 7 {
		t.Fatalf("BestWeekday = %d (%d), want Thu(4) (7)", out.BestWeekday, out.BestWeekdayCount)
	}
}

func TestComputeAnnualPersonaAndRank(t *testing.T) {
	cases := []struct {
		name        string
		rep         *AnnualReport
		wantPersona string
		wantRank    string
	}{
		{
			name:        "empty rookie",
			rep:         &AnnualReport{Rhythm: AnnualRhythmStats{PeakHour: -1}},
			wantPersona: "steady_operator",
			wantRank:    "rookie",
		},
		{
			name: "critical slayer god mode",
			rep: &AnnualReport{
				Findings: AnnualFindingsStats{Total: 120, Critical: 12, High: 30},
				Tasks:    AnnualTasksStats{Total: 200, ActiveRunSeconds: 500 * 3600},
				Rhythm:   AnnualRhythmStats{ActiveDays: 220, PeakHour: 23},
			},
			wantPersona: "critical_slayer",
			wantRank:    "god_mode",
		},
		{
			name: "night hunter ninja",
			rep: &AnnualReport{
				Findings: AnnualFindingsStats{Total: 25, Critical: 1, High: 2},
				Tasks:    AnnualTasksStats{Total: 40},
				Rhythm:   AnnualRhythmStats{ActiveDays: 60, PeakHour: 23, LongestStreak: 6},
			},
			wantPersona: "night_hunter",
			wantRank:    "ninja",
		},
		{
			name: "iron streak specialist",
			rep: &AnnualReport{
				Findings: AnnualFindingsStats{Total: 5},
				Tasks:    AnnualTasksStats{Total: 10},
				Rhythm:   AnnualRhythmStats{ActiveDays: 30, PeakHour: 14, LongestStreak: 16},
			},
			wantPersona: "iron_streak",
			wantRank:    "specialist",
		},
	}
	for _, tc := range cases {
		p, r := ComputeAnnualPersonaAndRank(tc.rep)
		if p != tc.wantPersona || r != tc.wantRank {
			t.Errorf("%s: got (%q, %q), want (%q, %q)", tc.name, p, r, tc.wantPersona, tc.wantRank)
		}
	}
}
