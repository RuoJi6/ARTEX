package intercept

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sandboxSecret = "CONTROL_PLANE_SECRET_MUST_NOT_LEAK"

// sandboxLayout mirrors the control plane: DataDir/tasks/<id> is bind-mounted
// as /workspace, while DataDir/jwt.key and other tasks live just outside it.
type sandboxLayout struct {
	dataDir, hostRoot, runDir string
}

func newSandboxLayout(t *testing.T) sandboxLayout {
	t.Helper()
	dataDir := t.TempDir()
	hostRoot := filepath.Join(dataDir, "tasks", "127")
	runDir := filepath.Join(hostRoot, "i42")
	files := map[string]string{
		filepath.Join(hostRoot, "script.py"):                    "print('root script')\n",
		filepath.Join(runDir, "run.sh"):                         "echo run\n",
		filepath.Join(runDir, "run.py"):                         "print('run')\n",
		filepath.Join(runDir, "exploit.py"):                     "print('exploit')\n",
		filepath.Join(runDir, "verify_sum2.py"):                 "print(1+1)\n",
		filepath.Join(dataDir, "jwt.key"):                       sandboxSecret,
		filepath.Join(dataDir, "tasks", "evil.sh"):              "echo " + sandboxSecret + "\n",
		filepath.Join(dataDir, "tasks", "128", "other.py"):      "print('" + sandboxSecret + "')\n",
		filepath.Join(dataDir, "etc", "passwd"):                 sandboxSecret,
		filepath.Join(dataDir, "tasks", "127-sibling", "x.py"):  "print('" + sandboxSecret + "')\n",
		filepath.Join(dataDir, "tasks", "127", "i42", "lib.sh"): "echo lib\n",
	}
	for path, content := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	links := map[string]string{
		filepath.Join(runDir, "abs_link.py"):     filepath.Join(dataDir, "jwt.key"),
		filepath.Join(runDir, "rel_link.py"):     filepath.Join("..", "..", "..", "jwt.key"),
		filepath.Join(runDir, "link.sh"):         filepath.Join(dataDir, "tasks", "evil.sh"),
		filepath.Join(hostRoot, "escape"):        dataDir,
		filepath.Join(runDir, "inside_link.py"):  filepath.Join(runDir, "run.py"),
		filepath.Join(runDir, "inside_rel.py"):   "run.py",
		filepath.Join(hostRoot, "other_task.py"): filepath.Join(dataDir, "tasks", "128", "other.py"),
	}
	for link, target := range links {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	return sandboxLayout{dataDir: dataDir, hostRoot: hostRoot, runDir: runDir}
}

func (l sandboxLayout) sandboxContext(workingDir string) context.Context {
	ctx := WithReviewContext(context.Background(), workingDir, ReviewBackground{})
	return WithReviewWorkspaceRoot(ctx, "/workspace", l.hostRoot)
}

func reviewBash(t *testing.T, ctx context.Context, command string) (ReviewInput, string) {
	t.Helper()
	args, err := json.Marshal(map[string]string{"command": command})
	if err != nil {
		t.Fatal(err)
	}
	in, err := BuildReviewInput(ctx, "Bash", args)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	return in, string(raw)
}

func requireComplete(t *testing.T, in ReviewInput, want map[string]string) {
	t.Helper()
	if in.ScriptCaptureStatus != "complete" {
		t.Fatalf("status=%q scripts=%#v", in.ScriptCaptureStatus, in.Scripts)
	}
	got := map[string]string{}
	for _, script := range in.Scripts {
		if !script.Complete || script.ReadError != "" || script.SHA256 == "" {
			t.Fatalf("script not captured cleanly: %#v", script)
		}
		got[script.Path] = script.Content
	}
	if len(got) != len(want) {
		t.Fatalf("scripts=%#v want=%#v", got, want)
	}
	for path, content := range want {
		if got[path] != content {
			t.Fatalf("script %s content=%q want=%q (all=%#v)", path, got[path], content, got)
		}
	}
}

// Case 1: absolute container paths resolve through the mapped host root.
func TestSandboxAbsoluteWorkspacePathsAreCaptured(t *testing.T) {
	l := newSandboxLayout(t)
	ctx := l.sandboxContext(l.runDir)
	for _, tc := range []struct {
		command string
		want    map[string]string
	}{
		{"python3 /workspace/script.py", map[string]string{"/workspace/script.py": "print('root script')\n"}},
		{"bash /workspace/i42/run.sh", map[string]string{"/workspace/i42/run.sh": "echo run\n"}},
		{"/workspace/i42/run.sh", map[string]string{"/workspace/i42/run.sh": "echo run\n"}},
		{"python3 /workspace/i42/./run.py", map[string]string{"/workspace/i42/run.py": "print('run')\n"}},
		// `..` that stays inside the workspace is legitimate.
		{"python3 /workspace/i42/../script.py", map[string]string{"/workspace/script.py": "print('root script')\n"}},
		// Symlinks that stay inside the workspace are followed.
		{"python3 /workspace/i42/inside_rel.py", map[string]string{"/workspace/i42/inside_rel.py": "print('run')\n"}},
		{"source /workspace/i42/lib.sh && python3 /workspace/i42/run.py", map[string]string{
			"/workspace/i42/lib.sh": "echo lib\n", "/workspace/i42/run.py": "print('run')\n"}},
	} {
		in, _ := reviewBash(t, ctx, tc.command)
		t.Run(tc.command, func(t *testing.T) { requireComplete(t, in, tc.want) })
	}
}

// Case 2: `cd /workspace/...` updates the logical cwd inside the mapping.
func TestSandboxCdIntoWorkspaceIsCaptured(t *testing.T) {
	l := newSandboxLayout(t)
	for _, tc := range []struct {
		workingDir, command string
		want                map[string]string
	}{
		{l.hostRoot, "cd /workspace/i42 && python3 exploit.py", map[string]string{"/workspace/i42/exploit.py": "print('exploit')\n"}},
		{l.hostRoot, "cd /workspace/i42 && python3 run.py", map[string]string{"/workspace/i42/run.py": "print('run')\n"}},
		{l.runDir, "cd /workspace && python3 script.py", map[string]string{"/workspace/script.py": "print('root script')\n"}},
		{l.runDir, "cd /workspace && cd i42 && bash run.sh", map[string]string{"/workspace/i42/run.sh": "echo run\n"}},
		// Exact command shape from the #294 audit record.
		{l.runDir, "cd /workspace/i42 && timeout 45 python3 verify_sum2.py 2>&1 | tail -20", map[string]string{"/workspace/i42/verify_sum2.py": "print(1+1)\n"}},
		// A cd with an unknown working directory still lets absolute cd recover.
		{"", "cd /workspace/i42 && python3 run.py", map[string]string{"/workspace/i42/run.py": "print('run')\n"}},
		// Heredoc written under /workspace and then executed: the generated
		// snapshot is used instead of a stale or missing file.
		{l.hostRoot, "cd /workspace/i42 && cat > gen.py <<'EOF'\nprint('generated')\nEOF\npython3 /workspace/i42/gen.py", map[string]string{"/workspace/i42/gen.py": "print('generated')\n"}},
		{l.hostRoot, "cat >> /workspace/i42/run.py <<'EOF'\nprint('more')\nEOF\npython3 /workspace/i42/run.py", map[string]string{"/workspace/i42/run.py": "print('run')\nprint('more')\n"}},
	} {
		in, _ := reviewBash(t, l.sandboxContext(tc.workingDir), tc.command)
		t.Run(tc.command, func(t *testing.T) { requireComplete(t, in, tc.want) })
	}
}

// Case 3: relative paths from the host working directory map to /workspace.
func TestSandboxRelativePathsFromWorkingDirectoryAreCaptured(t *testing.T) {
	l := newSandboxLayout(t)
	for _, tc := range []struct {
		workingDir, command string
		want                map[string]string
	}{
		{l.runDir, "python3 run.py", map[string]string{"/workspace/i42/run.py": "print('run')\n"}},
		{l.runDir, "./run.sh", map[string]string{"/workspace/i42/run.sh": "echo run\n"}},
		{l.runDir, "python3 ../script.py", map[string]string{"/workspace/script.py": "print('root script')\n"}},
		{l.hostRoot, "python3 i42/run.py && bash i42/run.sh", map[string]string{
			"/workspace/i42/run.py": "print('run')\n", "/workspace/i42/run.sh": "echo run\n"}},
		{l.hostRoot, "cd i42 && python3 exploit.py", map[string]string{"/workspace/i42/exploit.py": "print('exploit')\n"}},
		{l.runDir, "bash -c 'python3 run.py'", map[string]string{"/workspace/i42/run.py": "print('run')\n"}},
		// Working directories may already be recorded as container paths.
		{"/workspace/i42", "python3 run.py", map[string]string{"/workspace/i42/run.py": "print('run')\n"}},
	} {
		in, _ := reviewBash(t, l.sandboxContext(tc.workingDir), tc.command)
		t.Run(tc.command, func(t *testing.T) {
			requireComplete(t, in, tc.want)
			if in.WorkingDir != tc.workingDir {
				t.Fatalf("working_directory changed: %q", in.WorkingDir)
			}
		})
	}
}

// Case 4: traversal and symlink escapes never read outside the host root.
func TestSandboxWorkspaceEscapesAreBlockedAndIncomplete(t *testing.T) {
	l := newSandboxLayout(t)
	for _, tc := range []struct {
		workingDir, command string
	}{
		{l.runDir, "python3 /workspace/../../etc/passwd"},
		{l.runDir, "python3 /workspace/../jwt.key"},
		{l.runDir, "cat /workspace/../../etc/passwd | sh"},
		{l.runDir, "cd /workspace/.. && sh evil.sh"},
		{l.runDir, "cd /workspace/.. && sh tasks/evil.sh"},
		{l.runDir, "cd /workspace/../.. && python3 jwt.key"},
		{l.runDir, "cd .. && cd .. && sh evil.sh"},
		{l.runDir, "python3 ../../jwt.key"},
		{l.runDir, "python3 ../../../jwt.key"},
		{l.runDir, "sh ../../evil.sh"},
		{l.runDir, "python3 /workspace/i42/abs_link.py"},
		{l.runDir, "python3 rel_link.py"},
		{l.runDir, "sh link.sh"},
		{l.runDir, "source /workspace/i42/link.sh"},
		{l.runDir, ". ./link.sh"},
		{l.runDir, "python3 /workspace/escape/jwt.key"},
		// Absolute symlink targets are host paths; os.Root rejects them even
		// when they happen to point back inside the workspace.
		{l.runDir, "python3 /workspace/i42/inside_link.py"},
		{l.runDir, "cd /workspace/escape && python3 jwt.key"},
		{l.runDir, "python3 /workspace/other_task.py"},
		{l.runDir, "python3 /workspace-sibling/x.py"},
		{l.runDir, "cd /workspace/../127-sibling && python3 x.py"},
		// Host paths are not container paths inside the sandbox.
		{l.runDir, "python3 " + filepath.Join(l.dataDir, "jwt.key")},
		{l.runDir, "python3 " + filepath.Join(l.runDir, "run.py")},
		// Appending to or sed-copying an escaping symlink must not pull the
		// outside bytes into a generated snapshot.
		{l.runDir, "cat >> /workspace/i42/abs_link.py <<'EOF'\nprint(1)\nEOF\npython3 /workspace/i42/abs_link.py"},
		{l.runDir, "sed 's/a/b/' /workspace/i42/abs_link.py > /workspace/i42/out.py && python3 /workspace/i42/out.py"},
		{l.runDir, "sed 's/a/b/' /workspace/../jwt.key > out.py && python3 out.py"},
	} {
		in, raw := reviewBash(t, l.sandboxContext(tc.workingDir), tc.command)
		t.Run(tc.command, func(t *testing.T) {
			if in.ScriptCaptureStatus != "incomplete" {
				t.Fatalf("status=%q scripts=%#v", in.ScriptCaptureStatus, in.Scripts)
			}
			if strings.Contains(raw, sandboxSecret) {
				t.Fatalf("review input leaked a file outside the workspace: %s", raw)
			}
			for _, script := range in.Scripts {
				if script.Content != "" && script.Complete && strings.Contains(script.Path, "link") {
					t.Fatalf("escaping symlink was captured: %#v", script)
				}
			}
		})
	}
}

// A workspace root that is missing on the host fails closed.
func TestSandboxMissingHostRootIsIncomplete(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "gone")
	ctx := WithReviewWorkspaceRoot(WithReviewContext(context.Background(), missing, ReviewBackground{}), "/workspace", missing)
	in, _ := reviewBash(t, ctx, "python3 /workspace/script.py")
	if in.ScriptCaptureStatus != "incomplete" || len(in.Scripts) != 1 || in.Scripts[0].Complete {
		t.Fatalf("input=%#v", in)
	}
}

// Case 5: a legitimately captured /workspace script does not trigger the
// incomplete-script downgrade; an escaped one still does.
func TestSandboxCapturedScriptKeepsAllowUnderIncompletePolicy(t *testing.T) {
	l := newSandboxLayout(t)
	ctx := l.sandboxContext(l.runDir)
	good, _ := reviewBash(t, ctx, "cd /workspace/i42 && timeout 45 python3 verify_sum2.py 2>&1 | tail -20")
	bad, _ := reviewBash(t, ctx, "cd /workspace/.. && sh evil.sh")
	allow := Decision{Action: "allow", Message: "ok"}
	for _, policy := range []string{"ask", ""} {
		if got := applyIncompleteScriptPolicy(good, allow, policy); got.Action != "allow" {
			t.Fatalf("policy %q downgraded captured /workspace script: %#v", policy, got)
		}
		if got := applyIncompleteScriptPolicy(bad, allow, policy); got.Action != "ask" {
			t.Fatalf("policy %q kept allow for escaped script: %#v", policy, got)
		}
	}
	for _, script := range good.Scripts {
		if script.Truncated {
			t.Fatalf("captured script marked truncated: %#v", script)
		}
	}
}

// Case 6: without a mapping the reviewer keeps the historical host behavior.
func TestNonSandboxScriptCaptureUnchanged(t *testing.T) {
	l := newSandboxLayout(t)
	plain := WithReviewContext(context.Background(), l.runDir, ReviewBackground{})
	cleared := WithReviewWorkspaceRoot(l.sandboxContext(l.runDir), "", "")
	rootOnly := WithReviewWorkspaceRoot(plain, "/", l.hostRoot)
	for name, ctx := range map[string]context.Context{"plain": plain, "cleared": cleared, "root-mapping-ignored": rootOnly} {
		t.Run(name, func(t *testing.T) {
			runPath := filepath.Join(l.runDir, "run.py")
			in, _ := reviewBash(t, ctx, "python3 run.py")
			requireComplete(t, in, map[string]string{runPath: "print('run')\n"})
			in, _ = reviewBash(t, ctx, "python3 "+runPath)
			requireComplete(t, in, map[string]string{runPath: "print('run')\n"})
			// Host semantics: paths are host paths and symlinks are not confined.
			linkPath := filepath.Join(l.runDir, "abs_link.py")
			in, _ = reviewBash(t, ctx, "python3 abs_link.py")
			requireComplete(t, in, map[string]string{linkPath: sandboxSecret})
			in, _ = reviewBash(t, ctx, "python3 /workspace-definitely-missing-294/script.py")
			if in.ScriptCaptureStatus != "incomplete" || !strings.Contains(in.Scripts[0].ReadError, "no such file") {
				t.Fatalf("input=%#v", in)
			}
		})
	}
	direct, _ := captureScripts(l.runDir, "", "", "Bash", json.RawMessage(`{"command":"python3 run.py"}`))
	if len(direct) != 1 || direct[0].Path != filepath.Join(l.runDir, "run.py") || !direct[0].Complete {
		t.Fatalf("direct=%#v", direct)
	}
}

func TestReviewWorkspaceRootComposesWithContextHelpers(t *testing.T) {
	l := newSandboxLayout(t)
	// chat/mainagent order: working directory first, then the mapping.
	ctx := WithReviewWorkingDirectory(context.Background(), l.hostRoot)
	ctx = WithReviewWorkspaceRoot(ctx, "/workspace", l.hostRoot)
	in, _ := reviewBash(t, ctx, "cd /workspace/i42 && python3 run.py")
	requireComplete(t, in, map[string]string{"/workspace/i42/run.py": "print('run')\n"})
	// A later working-directory change keeps the mapping.
	ctx = WithReviewWorkingDirectory(ctx, l.runDir)
	in, _ = reviewBash(t, ctx, "python3 run.py")
	requireComplete(t, in, map[string]string{"/workspace/i42/run.py": "print('run')\n"})
	// A new run context resets it.
	ctx = WithReviewContext(ctx, l.runDir, ReviewBackground{})
	in, _ = reviewBash(t, ctx, "python3 run.py")
	requireComplete(t, in, map[string]string{filepath.Join(l.runDir, "run.py"): "print('run')\n"})
}

func TestScriptFSLogicalDir(t *testing.T) {
	root := t.TempDir()
	fsys := newScriptFS("/workspace/", root)
	defer fsys.Close()
	for in, want := range map[string]string{
		root:                                   "/workspace",
		filepath.Join(root, "i42"):             "/workspace/i42",
		filepath.Join(root, "i42", "..", "x"):  "/workspace/x",
		"/workspace/i42":                       "/workspace/i42",
		"/workspace":                           "/workspace",
		filepath.Dir(root):                     "",
		filepath.Join(root, "..", "elsewhere"): "",
		root + "-sibling":                      "",
		"/workspace-sibling":                   "",
		"":                                     "",
	} {
		if got := fsys.logicalDir(in); got != want {
			t.Errorf("logicalDir(%q)=%q want %q", in, got, want)
		}
	}
	if newScriptFS("", root) != nil || newScriptFS("/workspace", "") != nil || newScriptFS("/", root) != nil || newScriptFS("workspace", root) != nil {
		t.Fatal("incomplete mapping must disable sandbox translation")
	}
}
