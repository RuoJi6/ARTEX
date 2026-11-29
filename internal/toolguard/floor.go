package toolguard

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
)

// FloorHit describes a command rejected before it can be started.
type FloorHit struct {
	Command string
	Pattern string
	Message string
}

var commandFloorPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\brm\s+(?:-[^\s]*\s+)*-rf\s+/`),
	regexp.MustCompile(`(?i)\bmkfs(?:\.[\w]+)?\b`),
	regexp.MustCompile(`(?i)\bdd\s+[^\n]*\bof=/dev/`),
	regexp.MustCompile(`(?i)(?:^|[;&|])\s*:\s*\(\s*\)\s*\{`),
	regexp.MustCompile(`(?i)\b(?:shutdown|reboot)\b`),
	regexp.MustCompile(`(?i)\bkill\s+-9\s+-1\b`),
	regexp.MustCompile(`(?i)\bshred\b[^\n]*\s/dev/`),
	regexp.MustCompile(`(?i)>\s*/dev/sd[a-z]`),
}

// CommandFloorPattern returns the shared Go/Python-compatible expression used
// by the Python process audit hook. Keep rules in commandFloorPatterns only.
func CommandFloorPattern() string {
	patterns := make([]string, 0, len(commandFloorPatterns))
	for _, pattern := range commandFloorPatterns {
		patterns = append(patterns, strings.TrimPrefix(pattern.String(), "(?i)"))
	}
	return "(?i)(?:" + strings.Join(patterns, "|") + ")"
}

// CheckCommandFloor is the single catastrophic-command decision point.
// A non-nil result means the command must not be executed.
func CheckCommandFloor(cmd string) *FloorHit {
	for _, pattern := range commandFloorPatterns {
		if pattern.MatchString(cmd) {
			return &FloorHit{Command: cmd, Pattern: pattern.String(), Message: "command blocked by ARTEX command floor"}
		}
	}
	return nil
}

// CheckJSONCommandFloor checks decoded argument values, not JSON syntax or keys.
// String arrays are also checked as argv so tokenized commands retain the floor.
func CheckJSONCommandFloor(raw json.RawMessage) (*FloorHit, error) {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	return checkArgumentFloor(value), nil
}

func checkArgumentFloor(value any) *FloorHit {
	switch value := value.(type) {
	case string:
		return CheckCommandFloor(value)
	case []any:
		var argv []string
		for _, item := range value {
			if hit := checkArgumentFloor(item); hit != nil {
				return hit
			}
			if arg, ok := item.(string); ok {
				argv = append(argv, arg)
			}
		}
		return CheckCommandFloor(strings.Join(argv, " "))
	case map[string]any:
		for _, item := range value {
			if hit := checkArgumentFloor(item); hit != nil {
				return hit
			}
		}
	}
	return nil
}

// RunChecked executes cmd only after applying CheckCommandFloor.
func RunChecked(ctx context.Context, cfg Config, cmd *exec.Cmd) RunResult {
	if cmd == nil {
		return RunResult{ExitCode: -1, Err: fmt.Errorf("nil command")}
	}
	args := []string{cmd.Path}
	if len(cmd.Args) > 1 {
		args = append(args, cmd.Args[1:]...)
	}
	if hit := CheckCommandFloor(strings.Join(args, " ")); hit != nil {
		RecordFloorBlock(ctx, "process.spawn", hit)
		return RunResult{ExitCode: -1, Err: fmt.Errorf("%s", hit.Message)}
	}
	return Run(ctx, cfg, cmd)
}
