package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 「恢复默认 / 保存提示词」前的自动快照：文件名要能一眼看出时间、agent 与版本，
// 内容必须逐字节等于写入前的正文（否则"快照"没有回滚价值）。
func TestWritePromptSnapshot(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 30, 3, 15, 0, 0, time.UTC)
	body := "worker 正文：目标是唯一边界。\n第二行\n"

	path, err := writePromptSnapshot(filepath.Join(dir, "snapshots"), "worker", 6, body, now)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(filepath.Base(path), "worker") || !strings.Contains(filepath.Base(path), "v6") {
		t.Fatalf("文件名应包含 agent 与版本号: %s", path)
	}
	if !strings.HasPrefix(filepath.Base(path), "20261130-031500") {
		t.Fatalf("文件名应以时间戳开头: %s", path)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != body {
		t.Fatalf("快照内容与正文不一致:\n%q\n%q", got, body)
	}
}

// 空正文（agent 尚未有提示词）不产生快照文件。
func TestWritePromptSnapshotSkipsEmptyBody(t *testing.T) {
	dir := t.TempDir()
	path, err := writePromptSnapshot(dir, "goals", 0, "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if path != "" {
		t.Fatalf("空正文不应写快照，得到 %s", path)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatalf("目录应保持为空，实际 %d 项", len(entries))
	}
}
