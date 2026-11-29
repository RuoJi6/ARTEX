package server

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExecPythonFloorRegression(t *testing.T) {
	interp, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 unavailable")
	}
	cases := []struct {
		name, code string
		blocked    bool
	}{
		{"future", "\"\"\"module docstring\"\"\"\nfrom __future__ import annotations\ndef f(x: Missing): pass\nassert f.__annotations__['x'] == 'Missing'\nprint('OK')", false},
		{"argv", `import sys
sys.audit("subprocess.Popen", "rm", ["rm", "-rf", "/"], None, None)`, true},
		{"bytes argv", `import sys
sys.audit("subprocess.Popen", b"rm", [b"rm", b"-rf", b"/"], None, None)`, true},
		{"system", `import sys
sys.audit("os.system", b"rm -rf /")`, true},
		{"exec", `import sys
sys.audit("os.exec", "rm", ["rm", "-rf", "/"], {})`, true},
		{"spawn", `import sys
sys.audit("os.spawn", 0, "rm", ["rm", "-rf", "/"], {})`, true},
		{"posix spawn", `import sys
sys.audit("os.posix_spawn", "rm", ["rm", "-rf", "/"], {})`, true},
		{"dd", `import sys
sys.audit("subprocess.Popen", "dd", ["dd", "if=/dev/zero", "of=/dev/sda"], None, None)`, true},
		{"all shared rules", `import sys
commands = ["rm -rf /", "RM -rf /tmp/floor-fixture", "mkfs.ext4 /dev/sda",
            "dd if=/dev/zero of=/dev/sda", ":(){ :|:& };:", "shutdown -h now",
            "reboot", "kill -9 -1", "shred /dev/sda", "echo x >/dev/sda"]
for command in commands:
    try:
        sys.audit("os.system", command.encode())
    except RuntimeError as exc:
        assert "blocked by ARTEX command floor" in str(exc)
    else:
        raise AssertionError("floor missed: " + command)
print("OK")`, false},
		{"env and cwd", `import sys
sys.audit("subprocess.Popen", "echo", ["echo", "hello"], "/tmp/shutdown", {"x":"rm -rf /"})
print("OK")`, false},
		{"word boundary", `import sys
sys.audit("subprocess.Popen", "echo", ["echo", "shutdown_status"], None, None)
print("OK")`, false},
		{"unicode", "assert '\u4e2d\u6587 \U0001f600' == '\u4e2d\u6587 \U0001f600'\nprint('OK')", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			// These are synthetic audit events: no destructive process is ever launched.
			code := tc.code + "\nimport pathlib\npathlib.Path('reached').write_text('yes')\n"
			out, err := execPython(context.Background(), interp, "floor-test", code, nil, dir, nil, 10*time.Second)
			_, markerErr := os.Stat(filepath.Join(dir, "reached"))
			if tc.blocked {
				if err == nil || !strings.Contains(out, "blocked by ARTEX command floor") || !os.IsNotExist(markerErr) {
					t.Fatalf("expected floor before marker: out=%s err=%v marker=%v", out, err, markerErr)
				}
			} else if err != nil || markerErr != nil || !strings.Contains(out, "OK") {
				t.Fatalf("benign failed: out=%s err=%v marker=%v", out, err, markerErr)
			}
		})
	}
}
