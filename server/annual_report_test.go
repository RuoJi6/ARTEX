package server

import (
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
)

func TestParseAnnualReportYear(t *testing.T) {
	cases := []struct {
		raw    string
		want   int
		wantOK bool
	}{
		{"", 2026, true},
		{"2026", 2026, true},
		{"2025", 2025, true},
		{"1999", 0, false},
		{"2200", 0, false},
		{"abc", 0, false},
	}
	for _, tc := range cases {
		got, ok := parseAnnualReportYear(tc.raw)
		if got != tc.want || ok != tc.wantOK {
			t.Errorf("parseAnnualReportYear(%q) = (%d, %v), want (%d, %v)", tc.raw, got, ok, tc.want, tc.wantOK)
		}
	}
}

func TestAnnualReportCacheLifecycle(t *testing.T) {
	s := &Server{}
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

	if _, hit := s.loadAnnualReportCache(2026, now); hit {
		t.Fatal("expected cache miss before store")
	}

	s.storeAnnualReportCache(2026, db.AnnualReport{Year: 2026, HasData: true, Seen: false}, now.Add(5*time.Minute))

	got, hit := s.loadAnnualReportCache(2026, now.Add(time.Minute))
	if !hit || got.Year != 2026 || got.Seen {
		t.Fatalf("unexpected cache hit result: hit=%v rep=%+v", hit, got)
	}

	s.markAnnualReportCacheSeen(2026)
	got, hit = s.loadAnnualReportCache(2026, now.Add(2*time.Minute))
	if !hit || !got.Seen {
		t.Fatalf("expected cache entry to reflect Seen=true, got hit=%v seen=%v", hit, got.Seen)
	}

	if _, hit := s.loadAnnualReportCache(2026, now.Add(6*time.Minute)); hit {
		t.Fatal("expected cache miss after TTL expiration")
	}
}
