package server

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
)

// compressibleExt lists the static text extensions worth compressing. Fonts,
// images and video are already compressed and gain nothing.
var compressibleExt = map[string]bool{
	".js": true, ".mjs": true, ".css": true, ".html": true, ".json": true,
	".txt": true, ".svg": true, ".map": true, ".md": true, ".xml": true, ".wasm": false,
}

// immutablePrefix is the Next.js build output. Its file names carry a content
// hash, so a cached copy can never go stale.
const immutablePrefix = "/_next/static/"

// gzipCache keeps compressed static assets in memory. The embedded frontend is
// a fixed set of files, so the cache is bounded by the frontend size and never
// grows with traffic.
type gzipCache struct {
	mu      sync.Mutex
	entries map[string][]byte
}

var staticGzipCache = &gzipCache{entries: map[string][]byte{}}

func (c *gzipCache) get(key string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.entries[key]
	return v, ok
}

func (c *gzipCache) set(key string, value []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[key] = value
}

// compressible reports whether a request can be compressed: a plain GET for a
// text asset, no Range (a partial body cannot be gzip-encoded as one stream)
// and not an SSE stream.
func compressible(r *http.Request) bool {
	if r.Method != http.MethodGet || r.Header.Get("Range") != "" {
		return false
	}
	if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		return false
	}
	if strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
		return false
	}
	return compressibleExt[strings.ToLower(path.Ext(r.URL.Path))]
}

// bufferWriter captures a handler's response so it can be compressed, or
// replayed unchanged when it turns out not to be worth compressing.
type bufferWriter struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (b *bufferWriter) Header() http.Header { return b.header }

func (b *bufferWriter) WriteHeader(code int) {
	if b.status == 0 {
		b.status = code
	}
}

func (b *bufferWriter) Write(p []byte) (int, error) {
	if b.status == 0 {
		b.status = http.StatusOK
	}
	return b.body.Write(p)
}

// staticCompression gzips embedded frontend assets. The handler runs into a
// buffer first: small bodies and non-text responses are replayed as-is, the
// rest is compressed once and cached by path.
func staticCompression(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !compressible(r) {
			next.ServeHTTP(w, r)
			return
		}
		buf := &bufferWriter{header: http.Header{}}
		next.ServeHTTP(buf, r)
		status := buf.status
		if status == 0 {
			status = http.StatusOK
		}
		body := buf.body.Bytes()
		contentType := buf.header.Get("Content-Type")
		if status != http.StatusOK || len(body) < 1024 || strings.HasPrefix(contentType, "text/event-stream") {
			copyHeader(w.Header(), buf.header)
			w.WriteHeader(status)
			_, _ = w.Write(body)
			return
		}
		key := r.URL.Path
		payload, ok := staticGzipCache.get(key)
		if !ok {
			var out bytes.Buffer
			zw := gzip.NewWriter(&out)
			if _, err := zw.Write(body); err != nil {
				next.ServeHTTP(w, r)
				return
			}
			if err := zw.Close(); err != nil {
				next.ServeHTTP(w, r)
				return
			}
			payload = out.Bytes()
			staticGzipCache.set(key, payload)
		}
		copyHeader(w.Header(), buf.header)
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Add("Vary", "Accept-Encoding")
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		w.WriteHeader(status)
		_, _ = w.Write(payload)
	})
}

// staticCacheHeaders separates immutable build output from HTML that must
// revalidate, so a browser only re-downloads index.html.
func staticCacheHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, immutablePrefix) {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		next.ServeHTTP(w, r)
	})
}

func copyHeader(dst, src http.Header) {
	for key, values := range src {
		for _, value := range values {
			dst.Add(key, value)
		}
	}
}
