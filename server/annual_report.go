package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/artex/db"
)

const (
	defaultAnnualReportYear = 2026
	annualReportCacheTTL    = 5 * time.Minute
	annualTrafficTimeout    = 800 * time.Millisecond
)

type annualReportCacheEntry struct {
	report    db.AnnualReport
	expiresAt time.Time
}

func parseAnnualReportYear(raw string) (int, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return defaultAnnualReportYear, true
	}
	y, err := strconv.Atoi(s)
	if err != nil || y < 2020 || y > 2100 {
		return 0, false
	}
	return y, true
}

func (s *Server) getAnnualReport(w http.ResponseWriter, r *http.Request) {
	if s.m == nil || s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	year, ok := parseAnnualReportYear(r.URL.Query().Get("year"))
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid year")
		return
	}
	refresh := r.URL.Query().Get("refresh") == "1" || strings.EqualFold(r.URL.Query().Get("refresh"), "true")

	now := time.Now()
	if !refresh {
		if cached, hit := s.loadAnnualReportCache(year, now); hit {
			// Always read the authoritative seen flag so multi-tab / post-seen reads stay fresh.
			if val, exists, err := s.m.pg.GetSetting(db.AnnualReportSeenSettingKey(year)); err == nil && exists {
				v := strings.TrimSpace(strings.ToLower(val))
				cached.Seen = v == "1" || v == "true" || v == "yes"
			}
			writeJSON(w, http.StatusOK, cached)
			return
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	rep, err := s.m.pg.BuildAnnualReport(ctx, year, now, time.Local)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	// Best-effort SQLite traffic count with a tight timeout so huge traffic DBs never stall the report.
	if tr := s.m.Traffic(); tr != nil {
		start, end := db.AnnualReportWindow(year, now, time.Local)
		tCtx, tCancel := context.WithTimeout(ctx, annualTrafficTimeout)
		httpCnt, nfCnt, dnsCnt, ok := tr.CountAnnualStats(tCtx, start.Unix(), end.Unix())
		tCancel()
		if ok {
			rep.Traffic = db.AnnualTrafficStats{
				Available:     true,
				HTTPExchanges: httpCnt,
				NetFlows:      nfCnt,
				DNSQueries:    dnsCnt,
				TotalRecords:  httpCnt + nfCnt + dnsCnt,
			}
		}
	}

	s.storeAnnualReportCache(year, *rep, now.Add(annualReportCacheTTL))
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) markAnnualReportSeen(w http.ResponseWriter, r *http.Request) {
	if s.m == nil || s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	var body struct {
		Year int `json:"year"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body)
	}
	year := body.Year
	if year == 0 {
		year = defaultAnnualReportYear
	}
	if year < 2020 || year > 2100 {
		writeErr(w, http.StatusBadRequest, "invalid year")
		return
	}

	if err := s.m.pg.SetSetting(db.AnnualReportSeenSettingKey(year), "1"); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.markAnnualReportCacheSeen(year)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"year": year,
		"seen": true,
	})
}

func (s *Server) loadAnnualReportCache(year int, now time.Time) (db.AnnualReport, bool) {
	s.annualMu.Lock()
	defer s.annualMu.Unlock()
	if s.annualCache == nil {
		return db.AnnualReport{}, false
	}
	entry, ok := s.annualCache[year]
	if !ok || now.After(entry.expiresAt) {
		return db.AnnualReport{}, false
	}
	return entry.report, true
}

func (s *Server) storeAnnualReportCache(year int, rep db.AnnualReport, expiresAt time.Time) {
	s.annualMu.Lock()
	defer s.annualMu.Unlock()
	if s.annualCache == nil {
		s.annualCache = make(map[int]annualReportCacheEntry)
	}
	s.annualCache[year] = annualReportCacheEntry{
		report:    rep,
		expiresAt: expiresAt,
	}
}

func (s *Server) markAnnualReportCacheSeen(year int) {
	s.annualMu.Lock()
	defer s.annualMu.Unlock()
	if s.annualCache == nil {
		return
	}
	if entry, ok := s.annualCache[year]; ok {
		entry.report.Seen = true
		s.annualCache[year] = entry
	}
}
