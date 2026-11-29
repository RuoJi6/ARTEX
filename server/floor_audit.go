package server

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/internal/toolguard"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

type floorAuditStore interface {
	RecordGateAuditContext(context.Context, int64, string, string, string, map[string]any, string, string) (int64, error)
}

// floorAuditedTool captures attribution at assembly time, as tool execution
// contexts are not required to retain agent.RunInfo. It decorates both the
// permission decision and the call, leaving the underlying decision unchanged.
type floorAuditedTool struct {
	actool.CoreTool
	store floorAuditStore
	actor string
	run   agent.RunInfo
}

func floorAuditTools(store floorAuditStore, actor string, run agent.RunInfo, tools []actool.CoreTool) []actool.CoreTool {
	if store == nil {
		return tools
	}
	out := make([]actool.CoreTool, 0, len(tools))
	for _, tool := range tools {
		out = append(out, &floorAuditedTool{CoreTool: tool, store: store, actor: actor, run: run})
	}
	return out
}

func (t *floorAuditedTool) auditContext(ctx context.Context) context.Context {
	return toolguard.WithFloorObserver(ctx, func(ctx context.Context, event toolguard.FloorEvent) {
		// A cancellation can be the result of the tool block itself. Preserve
		// context values but give the audit a short independent persistence budget.
		auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_, err := t.store.RecordGateAuditContext(auditCtx, t.run.TaskID, t.actor,
			"floor_block", t.Name(), map[string]any{
				"source": event.Source, "pattern": event.Pattern,
				"command_digest": event.CommandDigest,
				"exploration_id": t.run.ExplorationID, "intent_id": t.run.IntentID,
				"session_id": t.run.SessionID,
			}, "block", "command floor")
		if err != nil {
			// Never log the rejected command or raw DB error: either can contain secrets.
			log.Printf("[floor] audit persistence failed task=%d tool=%s; command remains blocked", t.run.TaskID, t.Name())
		}
	})
}

func (t *floorAuditedTool) CheckPermissions(ctx context.Context, in json.RawMessage, pc permission.Context) permission.Decision {
	return t.CoreTool.CheckPermissions(t.auditContext(ctx), in, pc)
}

func (t *floorAuditedTool) Call(ctx context.Context, in json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
	return t.CoreTool.Call(t.auditContext(ctx), in, tc)
}
