package jev

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Autumn-27/artex/intercept"
)

// #294: a script captured from the sandbox /workspace mapping is complete
// evidence; a script outside the mapping still marks evidence truncated.
func TestSandboxWorkspaceScriptEvidenceIsNotTruncated(t *testing.T) {
	hostRoot := filepath.Join(t.TempDir(), "tasks", "127")
	runDir := filepath.Join(hostRoot, "i42")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "verify_sum2.py"), []byte("print(1+1)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := intercept.WithReviewContext(context.Background(), runDir, intercept.ReviewBackground{})
	ctx = intercept.WithReviewWorkspaceRoot(ctx, "/workspace", hostRoot)
	build := func(command string) (Request, intercept.ReviewInput) {
		t.Helper()
		args, _ := json.Marshal(map[string]string{"command": command})
		in, err := intercept.BuildReviewInput(ctx, "Bash", args)
		if err != nil {
			t.Fatal(err)
		}
		req, err := BuildRequest(in, "", "")
		if err != nil {
			t.Fatal(err)
		}
		return req, in
	}
	good, goodIn := build("cd /workspace/i42 && timeout 45 python3 verify_sum2.py 2>&1 | tail -20")
	if good.EvidenceTruncated || goodIn.ScriptCaptureStatus != "complete" || len(goodIn.Scripts) != 1 || !goodIn.Scripts[0].Complete {
		t.Fatalf("captured /workspace script treated as incomplete: %#v", good)
	}
	bad, badIn := build("cd /workspace/.. && sh evil.sh")
	if !bad.EvidenceTruncated || badIn.ScriptCaptureStatus != "incomplete" {
		t.Fatalf("escaped script not treated as incomplete: %#v", bad)
	}
}
