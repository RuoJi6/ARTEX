package toolguard

import (
	"context"
	"os/exec"
	"strings"
	"testing"
)

func TestCheckCommandFloor(t *testing.T) {
	for _, cmd := range []string{"rm -rf /", "mkfs.ext4 /dev/sda", "dd if=/dev/zero of=/dev/sda", ":(){ :|:& };:", "shutdown -h now", "echo x >/dev/sda"} {
		if hit := CheckCommandFloor(cmd); hit == nil {
			t.Errorf("CheckCommandFloor(%q) did not block", cmd)
		}
	}
	if hit := CheckCommandFloor("printf '%s' hello"); hit != nil {
		t.Fatalf("benign command blocked: %+v", hit)
	}
}

func TestRunCheckedBlocksBeforeStart(t *testing.T) {
	cmd := exec.Command("sh", "-c", "rm -rf /")
	res := RunChecked(context.Background(), Config{}, cmd)
	if res.Err == nil || !strings.Contains(res.Err.Error(), "command floor") {
		t.Fatalf("expected floor error, got %#v", res.Err)
	}
	if cmd.Process != nil {
		t.Fatal("blocked command was started")
	}
}
