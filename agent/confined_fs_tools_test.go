package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	actool "github.com/Autumn-27/norma/tool"
)

// Regression for the task #13 follow-up review: a sandbox can plant symlinks in
// its workspace; the control-plane file tools must never follow them out.
func TestConfinedFileToolsRefuseSymlinkEscape(t *testing.T) {
	outside := t.TempDir()
	secret := filepath.Join(outside, "jwt.key")
	if err := os.WriteFile(secret, []byte("TOPSECRET-KEY\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	mustSymlink := func(target, name string) {
		t.Helper()
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	mustSymlink(secret, "k")       // file symlink out
	mustSymlink(outside, "outdir") // directory symlink out
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "notes.txt"), []byte("hello needle\nbye\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustSymlink("sub/notes.txt", "inner") // symlink that stays inside: allowed

	tools := map[string]actool.CoreTool{}
	for _, tl := range wrapSandboxFileTools(actool.DefaultTools(), root, "") {
		tools[tl.Name()] = tl
	}
	call := func(name, in string) string {
		t.Helper()
		res, err := tools[name].Call(context.Background(), json.RawMessage(in), &actool.ToolContext{WorkingDir: root})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		b, _ := json.Marshal(res)
		return string(b)
	}

	leaks := []struct{ name, in string }{
		{"Grep", `{"pattern":"TOPSECRET","path":"/workspace","output_mode":"content"}`},
		{"Grep", `{"pattern":"TOPSECRET","path":"/workspace/k","output_mode":"content"}`},
		{"Read", `{"file_path":"/workspace/k"}`},
		{"Read", `{"file_path":"/workspace/outdir/jwt.key"}`},
		{"Edit", `{"file_path":"/workspace/k","old_string":"TOPSECRET","new_string":"X"}`},
		{"LS", `{"path":"/workspace/outdir"}`},
		{"Glob", `{"pattern":"**/*.key","path":"/workspace"}`},
	}
	for _, l := range leaks {
		out := call(l.name, l.in)
		listing := l.name == "LS" || l.name == "Glob"
		if strings.Contains(out, "TOPSECRET") || (listing && strings.Contains(out, "jwt.key")) {
			t.Errorf("%s %s leaked outside file: %s", l.name, l.in, out)
		}
	}
	if got, _ := os.ReadFile(secret); string(got) != "TOPSECRET-KEY\n" {
		t.Fatalf("outside file modified: %q", got)
	}
	_ = call("Write", `{"file_path":"/workspace/outdir/planted","content":"x"}`)
	if _, err := os.Stat(filepath.Join(outside, "planted")); err == nil {
		t.Fatal("Write followed a directory symlink out of the workspace")
	}

	// Normal behaviour still works and paths are rewritten to /workspace.
	if out := call("Grep", `{"pattern":"needle","path":"/workspace","output_mode":"content"}`); !strings.Contains(out, "needle") {
		t.Errorf("Grep lost legitimate match: %s", out)
	}
	if out := call("Read", `{"file_path":"/workspace/inner"}`); !strings.Contains(out, "hello needle") {
		t.Errorf("Read of in-workspace symlink failed: %s", out)
	}
	if out := call("Write", `{"file_path":"/workspace/new/dir/a.txt","content":"abc"}`); !strings.Contains(out, "Created /workspace/new/dir/a.txt") {
		t.Errorf("Write: %s", out)
	}
	if out := call("Edit", `{"file_path":"/workspace/new/dir/a.txt","old_string":"abc","new_string":"xyz"}`); !strings.Contains(out, "Edited") {
		t.Errorf("Edit: %s", out)
	}
	if out := call("Glob", `{"pattern":"**/*.txt"}`); !strings.Contains(out, "/workspace/new/dir/a.txt") {
		t.Errorf("Glob: %s", out)
	}
	if out := call("LS", `{"path":"/workspace/sub"}`); !strings.Contains(out, "notes.txt") {
		t.Errorf("LS: %s", out)
	}
}
