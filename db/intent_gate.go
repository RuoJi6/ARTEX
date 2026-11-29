package db

import (
	"errors"
	"regexp"
	"strings"

	"github.com/Autumn-27/artex/internal/gate"
)

// ErrMaterialIntentDropped is returned by AddIntent when the platform policy
// discards a "waiting for authorization material" style intent. Callers treat it as
// "this direction is exhausted", never as a retryable error.
var ErrMaterialIntentDropped = errors.New("intent dropped (material gate)")

// materialIntentPattern detects intents whose whole purpose is to wait for
// authorization paperwork, an offline verification directory, or a scope
// confirmation. Those intents produce zero information and are the engine of the
// idle loop observed in task 2 / task 4.
var materialIntentPattern = regexp.MustCompile(`(?i)(授权材料|签署|owner\s*授权|范围确认|材料门|离线核验|只读核验|核验目录|empty\s*dir)`)

// ShouldFilterIntent reports whether an intent created by this origin is subject to
// the material-intent filter. Operator and seed intents are never dropped — the
// operator asked for them explicitly — but they are still audited.
func ShouldFilterIntent(origin string) bool {
	switch origin {
	case "human", "seed":
		return false
	default: // planner / derived / any other automation
		return true
	}
}

// intentSummaryText flattens the descriptive fields of an intent payload so the
// material pattern is matched against text, never against ids or keys.
func intentSummaryText(payload map[string]any) string {
	var b strings.Builder
	for _, key := range []string{"summary", "text", "detail", "description", "reason"} {
		if v, ok := payload[key]; ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				b.WriteString(s)
				b.WriteString("\n")
			}
		}
	}
	return b.String()
}

// admitIntent applies the material-intent policy at the single write point every
// intent funnels through (AddNode with kind=intent). It returns
// ErrMaterialIntentDropped when the intent must not be created.
func (s *ExplorationStore) admitIntent(origin string, payload map[string]any) error {
	if !gate.Get().MaterialFilter {
		return nil
	}
	text := intentSummaryText(payload)
	if text == "" {
		return nil
	}
	hit := materialIntentPattern.FindString(text)
	if hit == "" {
		return nil
	}
	if ShouldFilterIntent(origin) {
		s.auditGate("system", "material_intent_dropped", "", map[string]any{
			"origin":  origin,
			"pattern": hit,
			"summary": firstLine(text),
		}, "drop", "material intent filter")
		return ErrMaterialIntentDropped
	}
	// Operator/seed intent: created, but recorded so the decision chain is visible.
	s.auditGate(origin, "material_intent_dropped", "", map[string]any{
		"origin":  origin,
		"pattern": hit,
		"summary": firstLine(text),
	}, "allow", "origin is operator-controlled")
	return nil
}

// RecordGateDecision lets the tool layer append the same audit trail as the db
// layer (asset releases, constraint suppression, ...). Failures are ignored: audit
// metadata never changes an execution decision.
func (s *ExplorationStore) RecordGateDecision(actor, kind, subject string, detail map[string]any, decision, reason string) {
	s.auditGate(actor, kind, subject, detail, decision, reason)
}

// auditGate writes a gate_audit row for this exploration. Failures are ignored: an
// audit write must never change the decision or fail the caller.
func (s *ExplorationStore) auditGate(actor, kind, subject string, detail map[string]any, decision, reason string) {
	taskID, _ := s.TaskID()
	_, _ = s.db.RecordGateAudit(taskID, actor, kind, subject, detail, decision, reason)
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}
