package server

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPrepareFindingExportReportResolvesTaskScreenshots(t *testing.T) {
	dir := t.TempDir()
	shot := filepath.Join(dir, "tasks", "1", "findings", "screenshots", "finding-20-step-2.png")
	if err := os.MkdirAll(filepath.Dir(shot), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shot, []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	md := "![step](findings/screenshots/finding-20-step-2.png)"
	out, shots, err := prepareFindingExportReport(md, 20, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(shots) != 1 || shots[0].SourcePath != shot {
		t.Fatalf("expected task screenshot to be exported, got %#v (report %q)", shots, out)
	}
}
