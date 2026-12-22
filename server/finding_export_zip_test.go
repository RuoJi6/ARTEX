package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
)

// One finding ID can appear twice in an export (a consolidated case composite
// reuses the ID of its first member, and include_originals appends that member
// again). Screenshot and manifest paths are keyed by that ID, so the second
// write used to silently replace the first on extraction.
func TestWriteFindingsEvidenceZipKeepsEveryEntryDistinct(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, content string) {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("sessions/1/findings/screenshots/step-1.png", "png-one")
	write("sessions/1/findings/screenshots/step-2.png", "png-two")
	composite := &db.DBFinding{ID: 5, Name: "case", Report: "![a](findings/screenshots/step-1.png)"}
	original := &db.DBFinding{ID: 5, Name: "case", Report: "![a](findings/screenshots/step-1.png)\n![b](findings/screenshots/step-2.png)"}

	var buf bytes.Buffer
	if err := writeFindingsEvidenceZip(&buf, []*db.DBFinding{composite, original}, "test", time.Now(), dir); err != nil {
		t.Fatal(err)
	}
	archive, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}

	entries := map[string][]byte{}
	for _, entry := range archive.File {
		if _, dup := entries[entry.Name]; dup {
			t.Fatalf("duplicate archive path %q", entry.Name)
		}
		r, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		entries[entry.Name] = raw
	}

	if got := entries["screenshots/5/step-1.png"]; string(got) != "png-one" {
		t.Fatalf("step-1.png content = %q", got)
	}
	if got := entries["screenshots/5/step-2.png"]; string(got) != "png-two" {
		t.Fatalf("step-2.png content = %q", got)
	}

	manifests := 0
	for name, raw := range entries {
		if !strings.HasPrefix(name, "screenshots/5/manifest") {
			continue
		}
		manifests++
		var manifest struct {
			Screenshots []exportedScreenshot `json:"screenshots"`
		}
		if err := json.Unmarshal(raw, &manifest); err != nil {
			t.Fatal(err)
		}
		for _, shot := range manifest.Screenshots {
			if _, ok := entries[shot.ArchivePath]; !ok {
				t.Fatalf("%s references missing archive path %q", name, shot.ArchivePath)
			}
		}
	}
	if manifests != 2 {
		t.Fatalf("expected both manifests kept, got %d", manifests)
	}

	reports := 0
	for name, raw := range entries {
		if !strings.HasSuffix(name, ".md") {
			continue
		}
		reports++
		for _, match := range screenshotMarkdownLink.FindAllStringSubmatch(string(raw), -1) {
			if _, ok := entries[match[2]]; !ok {
				t.Fatalf("%s references missing archive path %q", name, match[2])
			}
		}
	}
	if reports != 2 {
		t.Fatalf("expected both reports kept, got %d", reports)
	}
}

// The same screenshot repeated across findings is written once, not once per
// occurrence.
func TestWriteFindingsEvidenceZipWritesIdenticalEntryOnce(t *testing.T) {
	dir := t.TempDir()
	shot := filepath.Join(dir, "sessions", "1", "findings", "screenshots", "step-1.png")
	if err := os.MkdirAll(filepath.Dir(shot), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shot, []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	md := "![a](findings/screenshots/step-1.png)"
	fs := []*db.DBFinding{{ID: 5, Name: "case", Report: md}, {ID: 5, Name: "case", Report: md}}

	var buf bytes.Buffer
	if err := writeFindingsEvidenceZip(&buf, fs, "test", time.Now(), dir); err != nil {
		t.Fatal(err)
	}
	archive, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, entry := range archive.File {
		if entry.Name == "screenshots/5/step-1.png" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("screenshot written %d times, want 1", count)
	}
}
