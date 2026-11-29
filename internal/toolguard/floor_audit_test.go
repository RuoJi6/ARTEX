package toolguard

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os/exec"
	"sync"
	"testing"

	"github.com/Autumn-27/norma/permission"
)

func TestFloorAuditContextIsolation(t *testing.T) {
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			command := fmt.Sprintf("rm -rf /test-%d TOKEN=secret", i)
			var events []FloorEvent
			ctx := WithFloorObserver(context.Background(), func(_ context.Context, event FloorEvent) {
				events = append(events, event)
			})
			RecordFloorBlock(ctx, "fixture", CheckCommandFloor(command))
			if len(events) != 1 || events[0].Source != "fixture" || events[0].CommandDigest != fmt.Sprintf("%x", sha256.Sum256([]byte(command))) {
				t.Errorf("unexpected attribution for fixture %d: %+v", i, events)
			}
		}(i)
	}
	wg.Wait()
}

func TestFloorAuditPanicPreservesBlock(t *testing.T) {
	ctx := WithFloorObserver(context.Background(), func(context.Context, FloorEvent) { panic("private detail") })
	cmd := exec.Command("rm", "-rf", "/")
	res := RunChecked(ctx, Config{}, cmd)
	if res.Err == nil || cmd.Process != nil {
		t.Fatalf("observer panic changed floor decision: %+v", res)
	}
	RecordFloorBlock(context.Background(), "no observer", CheckCommandFloor("rm -rf /"))
	RecordFloorBlock(ctx, "no hit", nil)
}

func TestFloorAuditBashPermissionAndExecution(t *testing.T) {
	for _, mode := range []string{"permission", "foreground", "background"} {
		t.Run(mode, func(t *testing.T) {
			var events []FloorEvent
			ctx := WithFloorObserver(context.Background(), func(_ context.Context, event FloorEvent) { events = append(events, event) })
			in, _ := json.Marshal(map[string]any{"command": "kill -9 -1", "run_in_background": mode == "background"})
			tool := NewBash()
			if mode == "permission" {
				if got := tool.CheckPermissions(ctx, in, permission.Context{}); got.Behavior != permission.Deny {
					t.Fatalf("permission allowed dangerous command: %+v", got)
				}
			} else if got, err := tool.Call(ctx, in, nil); err != nil || !got.IsError {
				t.Fatalf("call allowed dangerous command: %+v %v", got, err)
			}
			if len(events) != 1 || events[0].CommandDigest == "" || events[0].Pattern == "" {
				t.Fatalf("expected exactly one audit event: %+v", events)
			}
		})
	}
}
