package toolguard

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	actool "github.com/Autumn-27/norma/tool"
)

func TestMergeEnvReplacesDuplicateKeys(t *testing.T) {
	base := []string{"PATH=/usr/bin", "TMPDIR=/tmp/shared", "FOO=old"}
	overrides := []string{"TMPDIR=/data/tasks/1/.tmp", "BAR=new", "FOO=updated"}
	got := MergeEnv(base, overrides)
	counts := map[string]int{}
	vals := map[string]string{}
	for _, kv := range got {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			t.Fatalf("malformed env entry: %q", kv)
		}
		counts[k]++
		vals[k] = v
	}
	if counts["TMPDIR"] != 1 || vals["TMPDIR"] != "/data/tasks/1/.tmp" {
		t.Fatalf("expected single overridden TMPDIR, got count=%d val=%q", counts["TMPDIR"], vals["TMPDIR"])
	}
	if counts["FOO"] != 1 || vals["FOO"] != "updated" {
		t.Fatalf("expected single overridden FOO, got count=%d val=%q", counts["FOO"], vals["FOO"])
	}
	if vals["BAR"] != "new" || vals["PATH"] != "/usr/bin" {
		t.Fatalf("unexpected merged env: %v", vals)
	}
}

func TestBashIsolatesPerTaskTempDirFromHostAndSiblingTasks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell syntax")
	}
	sharedHostTmp := t.TempDir()
	t.Setenv("TMPDIR", sharedHostTmp)
	if err := os.WriteFile(filepath.Join(sharedHostTmp, "host-leak.txt"), []byte("shared"), 0o600); err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	taskADir := filepath.Join(root, "tasks", "101", "i1")
	taskBDir := filepath.Join(root, "tasks", "102", "i2")
	taskATmp := filepath.Join(root, "tasks", "101", ".tmp")
	taskBTmp := filepath.Join(root, "tasks", "102", ".tmp")
	for _, d := range []string{taskADir, taskBDir, taskATmp, taskBTmp} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	bash := NewBash()
	tcB := &actool.ToolContext{WorkingDir: taskBDir, Env: TempEnvForDir(taskBTmp)}
	resB, err := bash.Call(context.Background(), []byte(`{"command":"printf 'secret-B' > \"$TMPDIR/task_b_artifact.txt\""}`), tcB)
	if err != nil || resB.IsError {
		t.Fatalf("task B bash failed: %s %v", resB.Flatten(), err)
	}

	tcA := &actool.ToolContext{WorkingDir: taskADir, Env: TempEnvForDir(taskATmp)}
	resA, err := bash.Call(context.Background(), []byte(`{"command":"printf '%s|' \"$TMPDIR\"; ls -A \"$TMPDIR\""}`), tcA)
	if err != nil || resA.IsError {
		t.Fatalf("task A bash failed: %s %v", resA.Flatten(), err)
	}
	outA := resA.Flatten()
	if !strings.HasPrefix(outA, taskATmp+"|") {
		t.Fatalf("task A did not receive its own TMPDIR: got %q want prefix %q", outA, taskATmp+"|")
	}
	if strings.Contains(outA, "task_b_artifact.txt") || strings.Contains(outA, "host-leak.txt") {
		t.Fatalf("task A saw leaked temp files: %q", outA)
	}
}
