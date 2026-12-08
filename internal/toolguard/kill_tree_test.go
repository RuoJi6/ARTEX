package toolguard

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	actool "github.com/Autumn-27/norma/tool"
)

// A command that detaches a child with setsid puts it outside the tool's process
// group, so killing the group alone leaks it: the child keeps running after the
// tool call is cancelled, burning CPU and holding ports open. The runner must
// snap the process tree before it kills the group and reap what is left.
func TestBashKillReapsDetachedDescendants(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs /proc and setsid")
	}
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("setsid not available")
	}
	t.Setenv(EnvToolMemoryLimitMB, "0")
	t.Setenv(EnvToolPidsLimit, "0")
	mgr, err := actool.NewManager("artex-toolguard-detached-" + filepath.Base(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Cleanup)
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "detached.pid")
	tc := &actool.ToolContext{Tasks: mgr, WorkingDir: dir, Env: []string{"ARTEX_TEST_MARKER=detached"}}

	// The shell stays alive while the detached child sleeps, so the child keeps
	// the shell as its parent and a tree walk can still find it.
	cmd := `setsid sh -c 'echo $$ > detached.pid; exec sleep 60' & sleep 5`
	in, _ := json.Marshal(map[string]any{"command": cmd, "timeout_ms": 400})
	if res, err := NewBash().Call(context.Background(), in, tc); err == nil && !res.IsError {
		t.Fatalf("command should have timed out: %s", res.Flatten())
	}

	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("detached child never started: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 1 {
		t.Fatalf("bad pid %q: %v", raw, err)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })

	deadline := time.Now().Add(3 * time.Second)
	for {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return // reaped
		}
		if time.Now().After(deadline) {
			t.Fatalf("detached child %d survived the tool timeout", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
