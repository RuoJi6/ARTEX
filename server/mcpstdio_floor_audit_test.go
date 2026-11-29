package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/internal/toolguard"
)

type floorAuditStdioWriter struct{ requests int }

func (writer *floorAuditStdioWriter) Write([]byte) (int, error) {
	writer.requests++
	return 0, fmt.Errorf("unexpected MCP request")
}

func TestFloorAuditStdioPreflight(t *testing.T) {
	for _, input := range []string{
		`{"command":"rm\u0020-rf\u0020\/"}`,
		`{"argv":["rm","-rf","/"]}`,
		`{"nested":{"command":"mkfs.ext4 /dev/sda"}}`,
	} {
		t.Run(input, func(t *testing.T) {
			writer := &floorAuditStdioWriter{}
			client := &stdioMCPClient{server: "floor-test", w: writer, pending: map[int]chan stdioRPCResponse{}}
			var events []toolguard.FloorEvent
			ctx := toolguard.WithFloorObserver(context.Background(), func(_ context.Context, event toolguard.FloorEvent) {
				events = append(events, event)
			})
			raw := json.RawMessage(input)
			hit, err := toolguard.CheckJSONCommandFloor(raw)
			if err != nil || hit == nil {
				t.Fatalf("invalid floor fixture: hit=%+v err=%v", hit, err)
			}
			result, err := client.wrap(stdioRemoteTool{Name: "fixture"}).Call(ctx, raw, nil)
			if err != nil || !result.IsError || !strings.Contains(result.Flatten(), "command floor") {
				t.Fatalf("wrapper not blocked: result=%+v err=%v", result, err)
			}
			if writer.requests != 0 || client.nextID != 0 || len(client.pending) != 0 {
				t.Fatalf("blocked call reached RPC: writes=%d id=%d pending=%d", writer.requests, client.nextID, len(client.pending))
			}
			want := toolguard.FloorEvent{Source: "mcp.stdio.tool", Pattern: hit.Pattern, CommandDigest: fmt.Sprintf("%x", sha256.Sum256([]byte(hit.Command)))}
			if len(events) != 1 || events[0] != want {
				t.Fatalf("audit events=%+v, want exactly one %+v", events, want)
			}
		})
	}
}

func TestFloorAuditStdioInvalidArguments(t *testing.T) {
	for _, input := range []string{`{"command":`, `{"command":"rm -rf /"} trailing`} {
		t.Run(input, func(t *testing.T) {
			writer := &floorAuditStdioWriter{}
			client := &stdioMCPClient{server: "floor-test", w: writer, pending: map[int]chan stdioRPCResponse{}}
			events := 0
			ctx := toolguard.WithFloorObserver(context.Background(), func(context.Context, toolguard.FloorEvent) { events++ })
			result, err := client.wrap(stdioRemoteTool{Name: "fixture"}).Call(ctx, json.RawMessage(input), nil)
			if err != nil || !result.IsError || !strings.Contains(result.Flatten(), "invalid MCP arguments:") {
				t.Fatalf("invalid arguments not reported: result=%+v err=%v", result, err)
			}
			if writer.requests != 0 || client.nextID != 0 || len(client.pending) != 0 || events != 0 {
				t.Fatalf("invalid JSON caused side effects: writes=%d id=%d pending=%d events=%d", writer.requests, client.nextID, len(client.pending), events)
			}
		})
	}
}
