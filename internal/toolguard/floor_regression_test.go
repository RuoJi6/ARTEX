package toolguard

import (
	"context"
	"os/exec"
	"regexp"
	"testing"
)

func TestCheckCommandFloorJSONArguments(t *testing.T) {
	cases := []struct {
		name, raw        string
		blocked, invalid bool
	}{
		{"escaped whitespace", `{"command":"rm\u0020-rf\u0020/"}`, true, false},
		{"escaped slash", `{"command":"rm -rf \/"}`, true, false},
		{"argv", `{"arguments":["rm","-rf","/"]}`, true, false},
		{"nested", `{"a":[{"command":"mkfs.ext4 /dev/sda"}]}`, true, false},
		{"keys are data", `{"shutdown":"status","reboot":false}`, false, false},
		{"benign", `{"command":"printf hello","args":["hello","world"]}`, false, false},
		{"invalid", `{"command":`, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hit, err := CheckJSONCommandFloor([]byte(tc.raw))
			if (err != nil) != tc.invalid || (hit != nil) != tc.blocked {
				t.Fatalf("hit=%v err=%v", hit, err)
			}
		})
	}
}

func TestCommandFloorPatternParity(t *testing.T) {
	shared := regexp.MustCompile(CommandFloorPattern())
	commands := []string{
		"rm -rf /", "RM -rf /tmp/floor-fixture", "mkfs.ext4 /dev/sda",
		"dd if=/dev/zero of=/dev/sda", ":(){ :|:& };:", "shutdown -h now",
		"reboot", "kill -9 -1", "shred /dev/sda", "echo x >/dev/sda",
		"printf hello", "echo shutdown_status", "echo unchanged", "",
	}
	for _, command := range commands {
		t.Run(command, func(t *testing.T) {
			if got, want := shared.MatchString(command), CheckCommandFloor(command) != nil; got != want {
				t.Fatalf("shared pattern match=%v, Go floor match=%v", got, want)
			}
		})
	}
}

func TestRunCheckedEmptyArgs(t *testing.T) {
	cmd := &exec.Cmd{Path: "mkfs.ext4"}
	result := RunChecked(context.Background(), Config{}, cmd)
	if result.Err == nil || cmd.Process != nil {
		t.Fatalf("expected block before start: %+v", result)
	}
}
