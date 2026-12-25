package server

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A .js asset is compressed on request and the result is reused from cache.
func TestStaticCompressionGzipsTextAssets(t *testing.T) {
	var nextCalls int
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCalls++
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = io.WriteString(w, strings.Repeat("console.log('artex');\n", 200))
	})
	h := staticCompression(next)

	req := httptest.NewRequest(http.MethodGet, "/_next/static/chunks/app.js", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", got)
	}
	if got := rec.Header().Get("Vary"); !strings.Contains(got, "Accept-Encoding") {
		t.Fatalf("Vary = %q, want Accept-Encoding", got)
	}
	zr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Repeat("console.log('artex');\n", 200); string(plain) != want {
		t.Fatalf("decompressed body mismatch: %d bytes", len(plain))
	}

	// Second request reuses the cached payload instead of recompressing.
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/_next/static/chunks/app.js", nil)
	req2.Header.Set("Accept-Encoding", "gzip")
	h.ServeHTTP(rec2, req2)
	if !bytes.Equal(rec.Body.Bytes(), rec2.Body.Bytes()) {
		t.Fatal("cached response differs from the first one")
	}
}

// Already compressed formats, SSE and HEAD/Range requests pass through untouched.
func TestStaticCompressionSkips(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("png"))
	})
	h := staticCompression(next)
	for _, tc := range []struct {
		name   string
		method string
		path   string
		header http.Header
	}{
		{name: "png", method: http.MethodGet, path: "/_next/static/logo.png", header: http.Header{"Accept-Encoding": {"gzip"}}},
		{name: "sse", method: http.MethodGet, path: "/api/logs/stream", header: http.Header{"Accept-Encoding": {"gzip"}, "Content-Type": {"text/event-stream"}}},
		{name: "head", method: http.MethodHead, path: "/_next/static/chunks/app.js", header: http.Header{"Accept-Encoding": {"gzip"}}},
		{name: "range", method: http.MethodGet, path: "/_next/static/chunks/app.js", header: http.Header{"Accept-Encoding": {"gzip"}, "Range": {"bytes=0-10"}}},
		{name: "no accept-encoding", method: http.MethodGet, path: "/_next/static/chunks/app.js", header: http.Header{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			req.Header = tc.header.Clone()
			if tc.name == "sse" {
				req.Header.Set("Accept", "text/event-stream")
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if got := rec.Header().Get("Content-Encoding"); got != "" {
				t.Fatalf("Content-Encoding = %q, want none", got)
			}
		})
	}
}

// Content-hashed static assets get a long-lived cache header; HTML stays
// revalidatable.
func TestStaticCacheHeaders(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html></html>"))
	})
	h := staticCacheHeaders(next)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/_next/static/chunks/app.js", nil))
	if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, "immutable") {
		t.Fatalf("static Cache-Control = %q, want immutable", got)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/dashboard/", nil))
	if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, "no-cache") {
		t.Fatalf("html Cache-Control = %q, want no-cache", got)
	}
}
