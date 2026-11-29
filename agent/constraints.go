package agent

import (
	"strings"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/gate"
)

// constraintBlock renders this task's operation constraints (task_constraints) as a
// block appended to the planner/worker system prompt.
//
// Only constraints whose origin is listed in gate.Policy.ConstraintOrigins (default
// ["human"]) are injected. Constraints the system derived on its own — goals-time
// auto-extraction, migration leftovers — are never injected: they are not
// operator-declared boundaries, and injecting them is what turned every task into
// "wait for signed authorization material". Suppressed rows stay in the DB for
// audit and rollback.
//
// A task whose operator declared nothing renders an empty block (acceptance A2), so
// the prompt carries no scope language at all. The block, when present, lists the
// operator's explicit prohibitions and states that everything else is fair game.
func constraintBlock(ts *db.ExplorationStore) string {
	if ts == nil {
		return ""
	}
	rows, err := ts.ListConstraints()
	if err != nil {
		return ""
	}
	allowed := map[string]bool{}
	for _, o := range gate.Get().ConstraintOrigins {
		allowed[strings.TrimSpace(o)] = true
	}
	var deny []string
	for _, c := range rows {
		text := strings.TrimSpace(c.Text)
		if text == "" || c.Suppressed || c.Kind == "allow" {
			continue
		}
		// Human-authored rows always inject: they are the operator's own words.
		if c.Origin == "human" || c.Origin == "" || allowed[c.Origin] {
			deny = append(deny, "- "+text)
		}
	}
	if len(deny) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n【操作员显式禁止项（仅以下条目；未提到的目标面全部可打）】：\n")
	b.WriteString(strings.Join(deny, "\n"))
	b.WriteString("\n（除此之外没有边界：发现新目标直接推进，不需要授权材料。）")
	return b.String()
}
