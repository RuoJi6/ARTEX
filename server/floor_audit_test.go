package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/toolguard"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

type floorAuditFixture struct {
	taskID                         int64
	actor, kind, subject, decision string
	detail                         map[string]any
	calls                          int
	err                            error
}

func (s *floorAuditFixture) RecordGateAuditContext(ctx context.Context, taskID int64, actor, kind, subject string, detail map[string]any, decision, reason string) (int64, error) {
	s.calls++
	s.taskID, s.actor, s.kind, s.subject, s.detail, s.decision = taskID, actor, kind, subject, detail, decision
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	return 1, s.err
}

func TestFloorAuditToolAttributionAndFailure(t *testing.T) {
	for _, permissionPhase := range []bool{true, false} {
		for _, failStore := range []bool{true, false} {
			store := &floorAuditFixture{}
			if failStore {
				store.err = errors.New("database offline TOKEN=secret")
			}
			wrapped := floorAuditTools(store, "worker", agent.RunInfo{TaskID: 42, ExplorationID: 60, IntentID: 80}, []actool.CoreTool{toolguard.NewBash()})[0]
			input := json.RawMessage(`{"command":"rm -rf / TOKEN=secret"}`)
			ctx, cancel := context.WithCancel(context.Background())
			cancel() // The block and its audit must survive tool cancellation.
			if permissionPhase {
				if result := wrapped.CheckPermissions(ctx, input, permission.Context{}); result.Behavior != permission.Deny {
					t.Fatalf("unexpected permission: %+v", result)
				}
			} else if result, err := wrapped.Call(ctx, input, nil); err != nil || !result.IsError {
				t.Fatalf("unexpected call: %+v %v", result, err)
			}
			if store.calls != 1 || store.taskID != 42 || store.actor != "worker" || store.kind != "floor_block" || store.subject != "Bash" || store.decision != "block" || store.detail["intent_id"] != int64(80) {
				t.Fatalf("wrong attribution: %+v", store)
			}
			raw, _ := json.Marshal(store.detail)
			if strings.Contains(string(raw), "TOKEN") || strings.Contains(string(raw), "secret") || store.detail["command_digest"] == "" {
				t.Fatalf("raw command leaked to audit: %s", raw)
			}
		}
	}
}

func TestFloorAuditPythonCaughtException(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 unavailable")
	}
	code := `import sys
try:
    sys.audit("subprocess.Popen", "rm", ["rm", "-rf", "/"], None, None)
except RuntimeError:
    pass
print("continued")
`
	var events []toolguard.FloorEvent
	ctx := toolguard.WithFloorObserver(context.Background(), func(_ context.Context, event toolguard.FloorEvent) { events = append(events, event) })
	dir := t.TempDir()
	out, err := execPython(ctx, python, "audit", code, nil, dir, nil, 10*time.Second)
	if err != nil || !strings.Contains(out, "continued") || len(events) != 1 || events[0].Source != "python.audit" {
		t.Fatalf("caught block audit lost: output=%s err=%v events=%+v", out, err, events)
	}
	files, err := os.ReadDir(filepath.Join(dir, ".tools"))
	if err != nil || len(files) != 0 {
		t.Fatalf("temporary audit files retained: %v %v", files, err)
	}
}

func TestFloorAuditDatabaseRoundTrip(t *testing.T) {
	dsn := os.Getenv("ARTEX_FLOOR_AUDIT_TEST_DSN")
	if dsn == "" {
		t.Skip("dedicated ARTEX_FLOOR_AUDIT_TEST_DSN not set")
	}
	pg, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	task, err := pg.CreateTask("floor audit fixture", "verify blocked execution audit", nil, 0, 300)
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Exec(`DELETE FROM explorations WHERE id=$1`, task.ExplorationID)
	defer pg.Exec(`DELETE FROM tasks WHERE id=$1`, task.ID)
	defer pg.Exec(`DELETE FROM gate_audit WHERE task_id=$1`, task.ID)
	oldResolve := agent.ToolResolve
	oldTrafficBinding := agent.FindingTrafficBindingEnabled
	oldIntelligenceEnabled := agent.IntelligenceEnabled
	oldIntelligenceRecord := agent.IntelligenceRecord
	defer func() {
		agent.ToolResolve = oldResolve
		agent.FindingTrafficBindingEnabled = oldTrafficBinding
		agent.IntelligenceEnabled = oldIntelligenceEnabled
		agent.IntelligenceRecord = oldIntelligenceRecord
	}()
	wireTools(pg, nil)
	assemblyCtx := agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: task.ID, ExplorationID: task.ExplorationID})
	resolved := agent.ToolResolve(assemblyCtx, "worker", []actool.CoreTool{toolguard.NewBash()})
	var tool actool.CoreTool
	for _, candidate := range resolved {
		if candidate.Name() == "Bash" {
			tool = candidate
			break
		}
	}
	if tool == nil {
		t.Fatal("Bash missing from resolved tools")
	}
	result, err := tool.Call(context.Background(), json.RawMessage(`{"command":"rm -rf /"}`), nil)
	if err != nil || !result.IsError {
		t.Fatalf("floor did not block: %+v %v", result, err)
	}
	rows, err := pg.ListGateAudits(task.ID, 10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("audit count=%d err=%v", len(rows), err)
	}
	if rows[0].TaskID == nil || *rows[0].TaskID != task.ID || rows[0].Kind != "floor_block" || rows[0].Decision != "block" || rows[0].Detail["command_digest"] == "" {
		t.Fatalf("invalid persisted audit: %+v", rows[0])
	}
}

func TestFloorAuditPythonStatic(t *testing.T) {
	store := &floorAuditFixture{}
	core := actool.Build(actool.Spec{Name: "script-fixture", Run: func(ctx context.Context, in json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
		return (&Server{}).runScriptTool(ctx, "test", json.RawMessage(`{"code":"import os; os.system('rm -rf /')"}`), nil, nil)
	}})
	tool := floorAuditTools(store, "worker", agent.RunInfo{TaskID: 7}, []actool.CoreTool{core})[0]
	result, err := tool.Call(context.Background(), json.RawMessage(`{}`), nil)
	if err != nil || !result.IsError || store.calls != 1 || store.detail["source"] != "python.static" {
		t.Fatalf("static block not audited: %+v %v %+v", result, err, store)
	}
}
