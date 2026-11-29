package mcphttp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestCheckCommandFloorMCPEntrypoints(t *testing.T) {
	// No transport is configured: a missing preflight block must fail the test
	// before any real HTTP request can be made.
	client := &Client{server: "floor-test"}
	for _, raw := range []json.RawMessage{
		json.RawMessage(`{"command":"rm\u0020-rf\u0020\/"}`),
		json.RawMessage(`{"argv":["rm","-rf","/"]}`),
		json.RawMessage(`{"nested":{"command":"mkfs.ext4 /dev/sda"}}`),
	} {
		t.Run(string(raw), func(t *testing.T) {
			wrapped := client.wrap(remoteTool{Name: "fixture"})
			result, err := wrapped.Call(context.Background(), raw, nil)
			if err != nil || !result.IsError || !strings.Contains(result.Flatten(), "command floor") {
				t.Fatalf("wrapper not blocked: result=%+v err=%v", result, err)
			}
			_, err = client.Call(context.Background(), "fixture", raw)
			if err == nil || !strings.Contains(err.Error(), "command floor") {
				t.Fatalf("programmatic call not blocked: %v", err)
			}
		})
	}
}
