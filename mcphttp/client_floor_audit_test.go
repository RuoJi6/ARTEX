package mcphttp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/internal/toolguard"
)

type floorAuditTransport struct{ requests int }

func (transport *floorAuditTransport) RoundTrip(*http.Request) (*http.Response, error) {
	transport.requests++
	return nil, fmt.Errorf("unexpected MCP request")
}

func TestFloorAuditHTTPPreflight(t *testing.T) {
	for _, input := range []string{
		`{"command":"rm\u0020-rf\u0020\/"}`,
		`{"argv":["rm","-rf","/"]}`,
		`{"nested":{"command":"mkfs.ext4 /dev/sda"}}`,
	} {
		for _, entrypoint := range []string{"tool", "call"} {
			t.Run(entrypoint+"/"+input, func(t *testing.T) {
				transport := &floorAuditTransport{}
				client := &Client{server: "floor-test", url: "http://mcp.invalid", http: &http.Client{Transport: transport}}
				var events []toolguard.FloorEvent
				ctx := toolguard.WithFloorObserver(context.Background(), func(_ context.Context, event toolguard.FloorEvent) {
					events = append(events, event)
				})
				raw := json.RawMessage(input)
				hit, err := toolguard.CheckJSONCommandFloor(raw)
				if err != nil || hit == nil {
					t.Fatalf("invalid floor fixture: hit=%+v err=%v", hit, err)
				}
				if entrypoint == "tool" {
					result, err := client.wrap(remoteTool{Name: "fixture"}).Call(ctx, raw, nil)
					if err != nil || !result.IsError || !strings.Contains(result.Flatten(), "command floor") {
						t.Fatalf("wrapper not blocked: result=%+v err=%v", result, err)
					}
				} else if _, err := client.Call(ctx, "fixture", raw); err == nil || !strings.Contains(err.Error(), "command floor") {
					t.Fatalf("programmatic call not blocked: %v", err)
				}
				if transport.requests != 0 || client.nextID != 0 {
					t.Fatalf("blocked call reached RPC: requests=%d id=%d", transport.requests, client.nextID)
				}
				want := toolguard.FloorEvent{Source: "mcp.http." + entrypoint, Pattern: hit.Pattern, CommandDigest: fmt.Sprintf("%x", sha256.Sum256([]byte(hit.Command)))}
				if len(events) != 1 || events[0] != want {
					t.Fatalf("audit events=%+v, want exactly one %+v", events, want)
				}
			})
		}
	}
}

func TestFloorAuditHTTPInvalidArguments(t *testing.T) {
	for _, input := range []string{`{"command":`, `{"command":"rm -rf /"} trailing`} {
		for _, entrypoint := range []string{"tool", "call"} {
			t.Run(entrypoint+"/"+input, func(t *testing.T) {
				transport := &floorAuditTransport{}
				client := &Client{server: "floor-test", url: "http://mcp.invalid", http: &http.Client{Transport: transport}}
				events := 0
				ctx := toolguard.WithFloorObserver(context.Background(), func(context.Context, toolguard.FloorEvent) { events++ })
				if entrypoint == "tool" {
					result, err := client.wrap(remoteTool{Name: "fixture"}).Call(ctx, json.RawMessage(input), nil)
					if err != nil || !result.IsError || !strings.Contains(result.Flatten(), "invalid MCP arguments:") {
						t.Fatalf("invalid arguments not reported: result=%+v err=%v", result, err)
					}
				} else if _, err := client.Call(ctx, "fixture", json.RawMessage(input)); err == nil || !strings.Contains(err.Error(), "invalid MCP arguments:") {
					t.Fatalf("invalid arguments not reported: %v", err)
				}
				if transport.requests != 0 || client.nextID != 0 || events != 0 {
					t.Fatalf("invalid JSON caused side effects: requests=%d id=%d events=%d", transport.requests, client.nextID, events)
				}
			})
		}
	}
}
