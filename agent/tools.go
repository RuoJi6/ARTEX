package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/db"
	acperm "github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

// compactIntents distills intents to {id, summary, state, asset_ids, parents,
// yields} so the planner sees both the direction and its LINEAGE â parents (the
// upstream nodes it derived from: facts/intents/findings) and yields (the facts/
// findings it produced) â without pulling full payloads. parentsOf/yieldsOf are
// built from the exploration edges in graph_overview.
func compactIntents(ns []*db.Node, parentsOf, yieldsOf map[int64][]int64) []map[string]any {
	out := make([]map[string]any, 0, len(ns))
	for _, n := range ns {
		var p map[string]any
		_ = json.Unmarshal(n.Payload, &p)
		m := map[string]any{"id": n.ID, "summary": p["summary"], "state": n.State}
		if n.Inherited {
			m["source_task_id"] = n.SourceTaskID
			m["inherited"] = true
		}
		// asset_ids is the structured "which assets this direction covers" signal for
		// dedup; fall back to legacy payload keys (target_ids plural, then target_id
		// single) so intents stored before the rename still surface their anchors.
		if tg, ok := p["asset_ids"]; ok && tg != nil {
			m["asset_ids"] = tg
		} else if tg, ok := p["target_ids"]; ok && tg != nil {
			m["asset_ids"] = tg
		} else if tg, ok := p["target_id"]; ok && tg != nil && tg != "" {
			m["asset_ids"] = []any{tg}
		}
		if ps := parentsOf[n.ID]; len(ps) > 0 {
			m["parents"] = ps // ä¸æ¸¸ï¼æ¬æå¾æ´¾çèªåªäºèç¹ï¼å¤ä¸ªäºå®å¯å±åäº§çä¸ä¸ªæå¾ï¼
		}
		if ys := yieldsOf[n.ID]; len(ys) > 0 {
			m["yields"] = ys // ä¸æ¸¸ï¼æ¬æå¾äº§çäºåªäºäºå®/åç°
		}
		out = append(out, m)
	}
	return out
}

// ToolSet exposes the PG-backed dual graph (asset + exploration) to an LLM agent.
// One ToolSet is created per planner/worker run; per-run signals live here.
type ToolSet struct {
	findingRecorder FindingRecorder
	as              *db.AssetStore   // asset store (optional; nil = asset tools not available)
	cs              *db.CompanyStore // company store (optional)
	ts              *db.ExplorationStore
	worker          string
	taskID          int64 // PG tasks.id; 0 when unknown (tests / orchestrator cross-task reads)
	// coverageDisabled mirrors tasks.coverage_enabled=false. Stored inverted so the
	// zero value (all existing ToolSet constructions) means ENABLED â matching the
	// DB default (true). When true: graphOverviewData drops the coverage block, the
	// auto-scope hook (insertAssets) is skipped, and add_task_scope/list_untested_assets
	// are filtered out of the agent's tool list. The scope field stays regardless.
	coverageDisabled bool
	// ownerNode is the exploration node that writes attach to: assets this run
	// touches get anchored to it as lineage/provenance (NOT visibility â the asset
	// graph is global and shared). Worker = its claimed intent; planner = begin root.
	ownerNode int64
	GoalMet   bool
	Reason    string
	writes    WriteCounts
	// killWork, if set, terminates a running work by intent id (engine callback,
	// wired by the planner). nil = the kill_work tool reports unavailable.
	killWork func(intentID int64) error
	// steerWork, if set, queues a mid-run course-correction for the work running an
	// intent id (engine callback, wired by the planner): the worker injects it before
	// its next tool call and re-plans, without being killed. nil = tool unavailable.
	steerWork func(intentID int64, msg string) error
	// enrich, if set, receives async auto-completion triggers (DNS resolve for a
	// domain, HTTP probe for a site). nil = no engine enrichment.
	enrich EnrichTrigger
	// notify, if set, wakes the task's planner after a graph change that should be
	// re-planned promptly (currently: a new hint). nil = no wake (the hint is still
	// stored and read on the next round triggered by other events). debounced.
	notify func()
	// notifyFinding, if set, wakes the task's planner when this run reports a finding,
	// carrying (intentID, summary) so the round can spell out which intent found what.
	// Wired for workers; nil elsewhere â falls back to notify (bare wake).
	notifyFinding func(intentID int64, summary string)
	// resumeTask, if set, revives the task after a graph change that should make a
	// stopped task run again (currently: set_goals adds a goal). It flips a terminal/
	// paused task back to running and (re)starts the engine loops â a plain notify()
	// can't, because the planner's terminal gate swallows wakes. Wired ONLY for the
	// main agent (human steering); nil for the goals decomposer and workers.
	resumeTask func()
	// notifyGoal, if set, wakes the planner AND records ONE "äººæ°å¢äº N ä¸ªç®æ ï¼â¦" trigger
	// for a whole set_goals call (batch-aware â one call, one trigger, not one per goal)
	// so the next round spells out the added goals (instead of the planner having to
	// spot new open goals in the overview). Wired ONLY for the main agent; nil for the
	// goals decomposer (round-0 has no running planner to inform) and workers â those
	// fall back to the bare notify.
	notifyGoal func(texts []string)
	// notifyHint, if set, wakes the planner AND records ONE "äººæ°å¢äº N æ¡æç¥æç¤ºï¼â¦"
	// trigger for a whole add_hint call (batch-aware â one call, one trigger) so the next
	// round is told the round was fired by a new hint and spells the hint out, instead of
	// the planner having to spot it folded into the graph overview. Wired for the main
	// agent + cross-task orchestration; nil elsewhere â falls back to the bare notify.
	notifyHint func(texts []string)
}

// SetNotifyGoal wires the goal-add trigger callback (see ToolSet.notifyGoal). Set only
// by the main-agent chat, so runtime-added goals are announced to the planner by name.
func (t *ToolSet) SetNotifyGoal(fn func([]string)) { t.notifyGoal = fn }

// SetNotifyHint wires the hint-add trigger callback (see ToolSet.notifyHint). Set by
// the main-agent chat and cross-task orchestration, so a runtime-added hint fires a
// planner round announced by name instead of a bare wake.
func (t *ToolSet) SetNotifyHint(fn func([]string)) { t.notifyHint = fn }

// SetResumeTask wires the task-revive callback (see ToolSet.resumeTask). Set only by
// the main-agent chat, so runtime-added goals can pull a finished task back to running.
func (t *ToolSet) SetResumeTask(fn func()) { t.resumeTask = fn }

// SetNotify wires the planner-wake callback (see ToolSet.notify). Set by callers
// that hold the task handle (main-agent chat, cross-task orchestration).
func (t *ToolSet) SetNotify(fn func()) { t.notify = fn }

// SetNotifyFinding wires the finding-wake callback (see ToolSet.notifyFinding).
func (t *ToolSet) SetNotifyFinding(fn func(int64, string)) { t.notifyFinding = fn }

// EnrichTrigger is the enrichment engine seen from the tool layer (see package
// enrich). Kept as an interface here to avoid coupling agent â enrich.
type EnrichTrigger interface {
	ResolveDomain(id int64, host string)
	ProbeSite(id int64, url string)
}

// WriteCounts breaks down what a worker persisted this run, by node kind, so the
// engine can log an accurate "wrote back" summary instead of lumping assets and
// findings under "facts" (record_fact â Facts, insert_assets â Assets,
// report_finding â Findings; each element of a batch counts once).
type WriteCounts struct {
	Intelligence int
	Facts        int
	Assets       int
	Findings     int
}

// Total is every node persisted this run, regardless of kind â the
// "explored but persisted nothing" signal (Total == 0).
func (w WriteCounts) Total() int { return w.Facts + w.Assets + w.Findings + w.Intelligence }

// String renders the per-kind breakdown for logs, e.g. "äºå®1 èµäº§25 æ¼æ´0".
func (w WriteCounts) String() string {
	summary := fmt.Sprintf("äºå®%d èµäº§%d æ¼æ´%d", w.Facts, w.Assets, w.Findings)
	if w.Intelligence > 0 {
		summary += fmt.Sprintf(" ææ¥%d", w.Intelligence)
	}
	return summary
}

// Writes reports what this run wrote back, split by node kind (so the engine can
// tell "explored but persisted nothing" apart from a completed intent, and log an
// honest breakdown instead of calling assets/findings "facts").
func (t *ToolSet) Writes() WriteCounts { return t.writes }

func NewToolSet(ts *db.ExplorationStore, worker string) *ToolSet {
	return &ToolSet{ts: ts, worker: worker}
}

// SetTaskID sets the PG task id on this ToolSet so that report_finding can
// dual-write to the standalone findings table (which survives task deletion).
func (t *ToolSet) SetTaskID(id int64) { t.taskID = id }

// SetCoverageEnabled records whether this task has the asset-coverage feature on
// (default enabled). Passing false makes graphOverviewData omit the coverage block
// and DropCoverageTools filter the two coverage-only tools out of the agent's tool
// list. It does NOT stop scope accumulation: insertAssets' auto-scope hook runs
// either way, because task_scope is the task's range boundary (the filter basis for
// asset queries), not merely a coverage denominator.
func (t *ToolSet) SetCoverageEnabled(enabled bool) { t.coverageDisabled = !enabled }

// CoverageDisabled reports whether the coverage feature is off for this task.
func (t *ToolSet) CoverageDisabled() bool { return t.coverageDisabled }

// coverageOnlyTools are the LLM tools that only make sense when asset coverage is
// on. When the feature is off they are filtered out of the agent's tool list so
// they neither pollute the prompt nor let the model build a disabled denominator.
// add_task_scope is deliberately NOT here: task_scope is the task's range boundary
// (the filter basis for asset queries), not merely a coverage denominator, so the
// agents that ownèå´å®ä¹ keep it either way â in lockstep with insertAssets'
// auto-scope hook, which also runs regardless of the switch.
var coverageOnlyTools = map[string]bool{"list_untested_assets": true}

// DropCoverageTools returns tools with the coverage-only ones removed when this
// task has the feature disabled; otherwise it returns tools unchanged.
func (t *ToolSet) DropCoverageTools(tools []actool.CoreTool) []actool.CoreTool {
	if !t.coverageDisabled {
		return tools
	}
	out := tools[:0:0]
	for _, tool := range tools {
		if coverageOnlyTools[tool.Name()] {
			continue
		}
		out = append(out, tool)
	}
	return out
}

// Cross-task reuse: exported accessors returning the per-task tool logic bound to
// THIS ToolSet's store. Host-side orchestration tools build a ToolSet for an
// arbitrary task, then Call these â so cross-task reads/hint reuse the exact
// same logic as the in-task tools. (readTool ignores ToolContext, so Call(â¦,nil)
// is safe; add_hint is a writeTool but also doesn't deref the context here.)
func (t *ToolSet) GraphOverviewTool() actool.CoreTool      { return t.graphOverview() }
func (t *ToolSet) ListFindingsTool() actool.CoreTool       { return t.listFindings() }
func (t *ToolSet) GetWorkerTraceTool() actool.CoreTool     { return t.getWorkerTrace() }
func (t *ToolSet) ListWorkerTracesTool() actool.CoreTool   { return t.listWorkerTraces() }
func (t *ToolSet) SearchWorkerTracesTool() actool.CoreTool { return t.searchAllWorkerTraces() }
func (t *ToolSet) NodeDetailTool() actool.CoreTool         { return t.nodeDetail() }
func (t *ToolSet) AddHintTool() actool.CoreTool            { return t.addHint() }
func (t *ToolSet) AddIntentTool() actool.CoreTool          { return t.addIntent() }
func (t *ToolSet) SetGoalsTool() actool.CoreTool           { return t.setGoals() }

// SetEnrich wires the async enrichment engine (DNS/HTTP auto-completion).
func (t *ToolSet) SetEnrich(e EnrichTrigger) { t.enrich = e }

// SetOwnerNode sets the exploration node that writes anchor to (worker: its
// intent node; planner/main: the begin root). Anchors preserve explicit asset
// references and make them available in this task context.
func (t *ToolSet) SetOwnerNode(id int64) { t.ownerNode = id }

// anchorOwner records a lineage edge from this run's owner node to an asset
// (no-op if unset). These explicit references also contribute to task visibility.
func (t *ToolSet) anchorOwner(assetID int64) {
	if t.ts != nil && t.ownerNode > 0 && assetID > 0 {
		_ = t.ts.Anchor(t.ownerNode, assetID)
	}
}

// pid parses an id that may arrive as a JSON number or string ("" / 0 â 0).
func pid(raw json.RawMessage) int64 {
	if len(raw) == 0 {
		return 0
	}
	var n int64
	if json.Unmarshal(raw, &n) == nil {
		return n
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		v, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		return v
	}
	return 0
}

// pidList parses a list of ids (number|string), dropping zeros/invalids.
func pidList(raw []json.RawMessage) []int64 {
	var out []int64
	for _, r := range raw {
		if v := pid(r); v > 0 {
			out = append(out, v)
		}
	}
	return out
}

func obj(props map[string]any, required ...string) map[string]any {
	m := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		m["required"] = required
	}
	return m
}
func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func intp(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}
func idp(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}

func readTool(name, desc string, schema map[string]any, run func(context.Context, json.RawMessage) (actool.Result, error)) actool.CoreTool {
	return actool.Build(actool.Spec{
		Name: name, Description: desc, Schema: schema,
		ReadOnly:    func(json.RawMessage) bool { return true },
		Concurrent:  func(json.RawMessage) bool { return true },
		Permissions: func(context.Context, json.RawMessage, acperm.Context) acperm.Decision { return acperm.Allowed() },
		Run: func(ctx context.Context, in json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			return run(ctx, in)
		},
	})
}

func writeTool(name, desc string, schema map[string]any, run func(context.Context, json.RawMessage) (actool.Result, error)) actool.CoreTool {
	return actool.Build(actool.Spec{
		Name: name, Description: desc, Schema: schema,
		Permissions: func(context.Context, json.RawMessage, acperm.Context) acperm.Decision { return acperm.Allowed() },
		Run: func(ctx context.Context, in json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			return run(ctx, in)
		},
	})
}

// readExpTool / writeExpTool build a domain tool whose handler dereferences the
// task-bound ExplorationStore. Two ToolSets carry a nil store: the catalog's
// seed-only shell (never called) and the server-level one behind buildDomainReg,
// which the tools table can bind to ANY agent â including ones that never run
// inside a task (auto/pentest/reporter/èªå®ä¹ agent/æè·¯æé®). Refusing there
// keeps a mis-bound tool a bad tool call; without the guard it was a nil deref,
// and tool handlers run on the harness's own goroutine, so the panic is out of
// reach of every recover() in the server and kills the whole process.
func (t *ToolSet) readExpTool(name, desc string, schema map[string]any, run func(context.Context, json.RawMessage) (actool.Result, error)) actool.CoreTool {
	return readTool(name, desc, schema, t.needExploration(name, run))
}

func (t *ToolSet) writeExpTool(name, desc string, schema map[string]any, run func(context.Context, json.RawMessage) (actool.Result, error)) actool.CoreTool {
	return writeTool(name, desc, schema, t.needExploration(name, run))
}

// needExploration wraps a handler so it only runs with an exploration store.
// Tools that degrade more usefully than "unavailable" (report_finding points at
// add_task_hint, set_goals/set_constraints at the task itself) keep their own
// bespoke guard instead.
func (t *ToolSet) needExploration(name string, run func(context.Context, json.RawMessage) (actool.Result, error)) func(context.Context, json.RawMessage) (actool.Result, error) {
	return func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
		if t.ts == nil {
			return actool.Errorf(name + " éè¦ä»»å¡ä¸ä¸æï¼æ¢ç´¢å¾ï¼ï¼å½å agent ä¸å¨æä¸ªä»»å¡åè¿è¡ï¼åä¸å°ä»»å¡çæ¢ç´¢å¾ï¼è¯¥å·¥å·ä¸å¯ç¨ãè¯·å¨ä»»å¡åä½¿ç¨å®ï¼ææ¹ç¨å¸¦ task_id çè·¨ä»»å¡è¯»åå·¥å·ï¼get_task_node_detail / list_task_findings / get_task_graph ç­ï¼ã"), nil
		}
		return run(ctx, in)
	}
}

func jsonResult(v any) (actool.Result, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return actool.Errorf(err.Error()), nil
	}
	return actool.Text(string(b)), nil
}

// --- read tools (planner + worker) ---

func (t *ToolSet) graphOverview() actool.CoreTool {
	return t.readExpTool("graph_overview",
		"(æ¢ç´¢é¾è·¯å¾)æ¢ç´¢æå¿è¸é¦æè¦ï¼èµäº§è®¡æ°ãæ æ¥å£çç«ç¹ãfrontierãåç°ãhints(äººç±»/ä¸» agent çæç¥æç¤ºï¼çææå¾æ¶é¡»çº³å¥)ãè§åæ¶åè°å®ã",
		obj(map[string]any{}),
		func(context.Context, json.RawMessage) (actool.Result, error) {
			return jsonResult(t.graphOverviewData())
		})
}

// graphOverviewData computes the distilled situational snapshot shared by the
// graph_overview tool and the planner's wake-up prompt (which pre-injects it so
// the model needn't spend a turn calling the tool â every plan round starts with
// an empty context and always needs this first).
func (t *ToolSet) graphOverviewData() map[string]any {
	out := map[string]any{}
	// goals summary folded in so the planner needn't call list_goals each round.
	goals, _ := t.ts.ListByKind(db.KindGoal, 100)
	gsum := make([]map[string]any, 0, len(goals))
	for _, g := range goals {
		var p map[string]any
		_ = json.Unmarshal(g.Payload, &p)
		gsum = append(gsum, map[string]any{"id": g.ID, "state": g.State, "text": p["text"]})
	}
	out["goals"] = gsum
	// hints: äººç±»/ä¸» agent éè¿ add_hint æä¸å¾çæç¥æç¤ºï¼folded in so the
	// planner reads them every round when generating intents (å¦ååªåä¸è¯»).
	hints, _ := t.ts.ListByKind(db.KindHint, 50)
	hsum := make([]map[string]any, 0, len(hints))
	for _, h := range hints {
		var p map[string]any
		_ = json.Unmarshal(h.Payload, &p)
		hint := map[string]any{"id": h.ID, "state": h.State, "text": p["text"]}
		if findingTrafficBindingEnabled() && p["traffic_refs"] != nil {
			hint["traffic_refs"] = p["traffic_refs"]
		}
		hsum = append(hsum, hint)
	}
	out["hints"] = hsum
	// lineage from the exploration edges: an intent's parents (what it
	// derived_from â possibly several facts combined) and its yields (the
	// facts/findings it produced). factFrom maps a fact â the intent that
	// produced it. This is the relationship layer the flat lists lacked.
	edges, _ := t.ts.Edges(5000)
	parentsOf := map[int64][]int64{}
	yieldsOf := map[int64][]int64{}
	factFrom := map[int64]int64{}
	for _, e := range edges {
		switch e.Rel {
		case db.RelDerivedFrom, db.RelSpawns: // upstream: derived_from (fact/finding/intentâintent) or spawns (origin factâgoal, legacy beginâintent)
			parentsOf[e.To] = append(parentsOf[e.To], e.From)
		case db.RelYields: // intent --yields--> fact/finding
			yieldsOf[e.From] = append(yieldsOf[e.From], e.To)
			factFrom[e.To] = e.From
		}
	}
	// cold-digest Â§6: members folded into an active digest are shown via cold_digests
	// (below), not the flat recent_* lists. `covered` maps member id â its digest id.
	// Â§6 render-time revival check: a covered member that has become hot again (a new
	// intent derived from it) must reappear this round â so `hidden` folds a member out
	// only when it is covered AND still cold.
	covered, _ := t.ts.CoveredMembers()
	// Render-time hot set (ancestor of a live intent / fact under a live intent).
	// Â§6 revival check: a covered member that revived (now hot) must NOT stay folded
	// â hidden() only folds a member out when it is covered AND still cold. Computed
	// every round (cheap for real graph sizes); nil map degrades safely.
	var hotAtRender map[int64]bool
	if cg, _, err := loadColdGraph(t.ts); err == nil {
		hotAtRender = cg.hotSet()
	}
	hidden := func(id int64) bool { _, c := covered[id]; return c && !hotAtRender[id] }
	const openIntentsCap = 30
	fr, _ := t.ts.Frontier(openIntentsCap) // priority DESC, id ASC ââ ä¼åçº§æé«çå N æ¡ï¼çå®æ»æ°è§ frontier_open
	out["open_intents"] = compactIntents(fr, parentsOf, yieldsOf)
	all, _ := t.ts.ListByKind(db.KindIntent, 300)
	var running, recentDone []*db.Node
	for _, n := range all {
		switch n.State {
		case "running":
			running = append(running, n)
		case "done", "blocked", "exhausted":
			if hidden(n.ID) {
				continue // in a cold_digest and still cold â shown via cold_digests (Â§6.2)
			}
			recentDone = append(recentDone, n) // ææ°å¨åï¼all æ id éåºï¼ï¼æå çå·²åé¤ï¼è¾åºæ¶æªææ° N
		}
	}
	out["running_intents"] = compactIntents(running, parentsOf, yieldsOf)
	// done_intents_totalï¼å·²ç»ææå¾ï¼done/blocked/exhaustedï¼æ»æ°ï¼ä¸ recent_done_intents
	// å¹³è¡å½åââåèåªæ¯å®çææ°çªå£æªæ­è§å¾ãä¸¤é®å¹¶æå³èªæè¿°ï¼"çå°çæ¯ N/æ»æ°"ï¼
	// è®© planner å»éæ¶å«æ"æ²¡æ¾ç¤º"å½æ"æ²¡æ´¾è¿"ï¼æ éå¨æç¤ºè¯éå¦è¡è§£éã
	if dt, err := t.ts.CountFinishedIntents(); err == nil {
		out["done_intents_total"] = dt
	}
	// frontier_openï¼å¼æ¾æå¾çå®æ»æ°ï¼open_intents åªæ¯å¶ä¸­ä¼åçº§æé«çå N æ¡æªæ­è§å¾ï¼ã
	if fo, err := t.ts.CountOpenIntents(); err == nil {
		out["frontier_open"] = fo
	} else {
		out["frontier_open"] = len(fr)
	}
	// findings (confirmed vulns) and facts (worker exploration results) are
	// now distinct node kinds. recent_facts surfaces fact summaries (esp.
	// negative results) so the planner sees them in one call; full content
	// via node_detail(id).
	vulnNodes, _ := t.ts.ListByKind(db.KindFinding, 1000)
	factNodes, _ := t.ts.ListByKind(db.KindFact, 1000) // newest first
	out["findings_total"] = len(vulnNodes)             // ç¡®è®¤æ¼æ´æ»æ°ï¼ç®æ å¤å®çå®ï¼ï¼æç»è§ finding_listï¼ææ°ä¸çªï¼
	out["facts"] = len(factNodes)                      // æ¢ç´¢äºå®/ç»è®ºæ°ï¼å«å¦å®ç»è®ºï¼
	// findings æ¯ä»»å¡éæé«ä»·å¼çäº§ç© â æ¦è§å¸¦ææ°ä¸çªï¼â¤10 æ¡ï¼vulnNodes å·²æ id éåºå³ææ°å¨åï¼ï¼
	// è®© planner æ¯è½®å¤ç®æ æ¶ä¸ç¼çå°æè¿ç¡®è®¤çæ¼æ´ï¼å¨é/æ´æ©çç¨ list_findings åã
	// æ¯æ¡åªç {id, summary, from_intent?}ï¼from_intent æ¯äº§çæ¬æ¼æ´çæå¾ã
	// evidence/assets/vulnclass/severity/state ç­ä»å¯ç¨ list_findings / node_detail(id) åã
	const findingListCap = 10
	findingList := make([]map[string]any, 0, findingListCap)
	for _, n := range vulnNodes {
		if len(findingList) >= findingListCap {
			break
		}
		var fp map[string]any
		_ = json.Unmarshal(n.Payload, &fp)
		m := map[string]any{"id": n.ID, "summary": fp["summary"]}
		if from := factFrom[n.ID]; from > 0 {
			m["from_intent"] = from // æ¬æ¼æ´ç±åªä¸ªæå¾äº§ç
		}
		findingList = append(findingList, m)
	}
	out["finding_list"] = findingList
	// recent_factsï¼éæå äºå®éææ°çä¸çªï¼â¤Nï¼factNodes æ id éåºå³ææ°å¨åï¼ãå·²æè¿
	// digest ä¸ä»å·çï¼hiddenï¼èµ° cold_digestsï¼ä¸å¨æ­¤éå¤ãæ¯æ¡ {id, summary, from_intent?,
	// confidence?}ï¼evidence ç­è¯¦æç¨ node_detail(id)ãæ´æ©çç¨ list_facts ç¿»ã
	const recentFactsCap = 20
	recentFacts := make([]map[string]any, 0, recentFactsCap)
	for _, n := range factNodes {
		if len(recentFacts) >= recentFactsCap {
			break
		}
		if hidden(n.ID) {
			continue // å·²æè¿ digest ä¸ä»å· ââ è§ cold_digests
		}
		m := compactNode(n)
		if from := factFrom[n.ID]; from > 0 {
			m["from_intent"] = from // æ¬äºå®ç±åªä¸ªæå¾äº§ç
		}
		// confidence å¸¦è¿æ¦è§ï¼è®©è§åèä¸ç¼çåºåªæ¡ç»è®ºåªæ¯ inferredï¼å°¤å¶å¦å®ç»è®º
		// å«å½éæ¡ï¼ï¼evidence è¾é¿ï¼çç» node_detail(id)ã
		var fp map[string]any
		if json.Unmarshal(n.Payload, &fp) == nil {
			if c, ok := fp["confidence"].(string); ok && c != "" {
				m["confidence"] = c
			}
		}
		recentFacts = append(recentFacts, m)
	}
	out["recent_facts"] = recentFacts
	// recent_done_intentsï¼éæå çå·²ç»ææå¾éææ°çä¸çªï¼â¤Nï¼recentDone å·²æ id éåºï¼ã
	// æ´æ©çç done_intents_total è®¡æ° + node_detail(id)ã
	const recentDoneCap = 12
	if len(recentDone) > recentDoneCap {
		recentDone = recentDone[:recentDoneCap]
	}
	out["recent_done_intents"] = compactIntents(recentDone, parentsOf, yieldsOf)
	// cold-digest Â§6.1: æå å·åºç digest bodyï¼æææ°æåæ¶é´éåºåå Nï¼è¢«æªçæ´æ§ digest
	// åªç»è£¸ idï¼ä»å¯ expand_digest å±å¼ï¼ï¼é¿åå·åºå¯ä¸åºå£è¢«æ éæé¿ã
	const coldDigestsCap = 15
	if cds, more := coldDigestsRecent(t.ts, coldDigestsCap); len(cds) > 0 {
		out["cold_digests"] = cds // [{id, body, member_count}] ââ ç´æ¥è¯» body (Â§6.1)
		if len(more) > 0 {
			out["cold_digests_more"] = more // è¢«æªæ­çæ´æ§ digest ç idï¼ç¨ expand_digest(id) å±å¼
		}
	}
	// the original task (root) so the planner always has it, not just the
	// decomposed goals.
	if description, goal, err := t.ts.Root(); err == nil {
		out["task"] = map[string]any{"description": description, "goal": goal}
	}
	// Direct source tasks are a live, read-only blackboard view. Keep their
	// summaries in a separate field so their intents never enter this task's
	// frontier or get mistaken for locally claimable work.
	out["related_tasks"] = t.relatedTaskOverviews()
	// coverageï¼ç²ç¥çèµäº§æµè¯è¦çåº¦åèââèå´(task_scope)åçèµäº§éï¼è¢« fact ç¢°è¿ç
	// å æ¯ + by_type(æç±»åç æ»æ°/å·²æµ)ãè¦çæªæµçå·ä½èµäº§ç± agent æéè° list_untested_assets èªè¡å¤æ­ãä»ä»»å¡ä¸ä¸ææã
	// èµäº§è¦çåº¦åè½å³é­æ¶(coverageDisabled)ï¼åªä¿ç host_count(ç®æ ä¸»æºæ°çæç¥ä¿¡æ¯)ï¼
	// ä¸¢å¼ denominator/tested/pct/by_type/note ç­è¦çåº¦åº¦éï¼é¿åæ±¡æä¸ä¸æãä¹ä¸è¯±å¯¼
	// å·²éèç add_task_scope/list_untested_assetsã
	if t.as != nil && t.ts != nil && t.taskID > 0 {
		{
			m := map[string]any{}
			if !t.coverageDisabled {
				if cov, err := t.as.TaskCoverageWithSources(t.taskID); err == nil {
					m["denominator"] = cov.Denominator
					m["tested"] = cov.Tested
					m["by_type"] = cov.ByType
					m["note"] = "coverageèµäº§æµè¯è¦çåº¦ï¼åæ¬æ¥å£ç­åç§ç¸å³èµäº§ï¼ï¼ç²ç¥ä¼°è®¡ãä»ä¾åèï¼åå«å½åä»»å¡ä¸ç´æ¥å³èä»»å¡ç scopeãäºå®éç¹ï¼å³è scope åªè¯»ãå®¹å¨åèµäº§/å¤§éæä¸¾ä¼è®©å®åä½ï¼å¿æ®æ­¤è®¤ä¸ºå·²æµå®ï¼å¯ç¨ add_task_scope å¢è¡¥æ¬ä»»å¡èå´ãlist_untested_assets çæªæµèµäº§ãéå¸¸ä¸è°ç¨list_untested_assetsï¼æç§ä»»å¡æ¨è¿å³å¯ãï¼"
					if cov.Denominator == 0 {
						m["pct"] = nil
						m["status"] = "èå´æªéå®"
					} else {
						m["pct"] = cov.Pct
					}
				}
			}
			if hosts, err := t.as.HostsByTaskWithSources(t.taskID); err == nil {
				// åªç»ä¸»æºæ»æ°ï¼ä¸åæ host åè¡¨å¹³éºè¿ graph_overviewï¼å¤§èå´ä»»å¡éé£æ¯æ¯è½®
				// é½éå¤æºå¸¦çå¤§éå­ç¬¦ä¸²ï¼å¯¹è§åå³ç­ä»·å¼æéï¼ï¼å·ä½ä¸»æºæé list_assets æ¥ã
				m["host_count"] = len(hosts)
			}
			if len(m) > 0 {
				out["coverage"] = m
			}
		}
	}
	return out
}

func inheritedMap(m map[string]any, sourceTaskID int64) map[string]any {
	m["source_task_id"] = sourceTaskID
	m["inherited"] = true
	return m
}

const (
	relatedOverviewTotalTextRunes      = 48_000
	relatedOverviewMaxTextPerSource    = 8_000
	relatedOverviewMaxGoalsPerSource   = 8
	relatedOverviewMaxHintsPerSource   = 6
	relatedOverviewMaxFactsPerSource   = 12
	relatedOverviewMaxFindingsPerTask  = 6
	relatedOverviewMaxIntentsPerTask   = 8
	relatedOverviewMaxScopePerSource   = 12
	relatedOverviewMaxDigestsPerSource = 6
)

// overviewTextBudget bounds inherited prompt text while preserving a fair slice
// for every direct source. Full evidence remains available through the on-demand
// read tools, so truncation here does not discard persisted blackboard data.
type overviewTextBudget struct {
	remaining int
	truncated bool
}

func relatedOverviewBudgetForSources(sourceCount int) int {
	if sourceCount <= 0 {
		return 0
	}
	if sourceCount > db.MaxTaskSourceCount {
		sourceCount = db.MaxTaskSourceCount
	}
	perSource := relatedOverviewTotalTextRunes / sourceCount
	if perSource > relatedOverviewMaxTextPerSource {
		perSource = relatedOverviewMaxTextPerSource
	}
	return perSource
}

func (b *overviewTextBudget) take(value any, fieldLimit int) string {
	var text string
	switch value := value.(type) {
	case string:
		text = strings.TrimSpace(value)
	case nil:
		return ""
	default:
		text = strings.TrimSpace(fmt.Sprint(value))
	}
	if text == "" {
		return ""
	}
	if b.remaining <= 0 || fieldLimit <= 0 {
		b.truncated = true
		return ""
	}
	runes := []rune(text)
	limit := fieldLimit
	if limit > b.remaining {
		limit = b.remaining
	}
	if len(runes) > limit {
		b.truncated = true
		if limit == 1 {
			text = "â¦"
		} else {
			text = string(runes[:limit-1]) + "â¦"
		}
		runes = []rune(text)
	}
	b.remaining -= len(runes)
	return text
}

func recentTerminalIntents(store *db.ExplorationStore, limit int) []*db.Node {
	if limit <= 0 {
		return []*db.Node{}
	}
	const batch = 300
	cursor := int64(0)
	out := make([]*db.Node, 0, limit)
	for len(out) < limit {
		page, more, err := store.ListByKindPage(db.KindIntent, cursor, batch)
		if err != nil || len(page) == 0 {
			break
		}
		for _, intent := range page {
			switch intent.State {
			case "done", "blocked", "exhausted", "stopped":
				out = append(out, intent)
			}
			if len(out) >= limit {
				break
			}
		}
		if !more {
			break
		}
		cursor = page[len(page)-1].ID
	}
	return out
}

// relatedTaskOverviews distills persistent blackboard state from direct source
// tasks. It intentionally reads each source's local store methods, never its own
// related sources, so inheritance is one level only.
func (t *ToolSet) relatedTaskOverviews() []map[string]any {
	sources, err := t.ts.DirectSourceStores()
	if err != nil {
		return []map[string]any{}
	}
	if len(sources) > db.MaxTaskSourceCount {
		sources = sources[:db.MaxTaskSourceCount]
	}
	perSourceTextBudget := relatedOverviewBudgetForSources(len(sources))
	out := make([]map[string]any, 0, len(sources))
	for _, source := range sources {
		ts := source.Store
		// Â§2 cross-task: render the source task's OWN folded view â fold out the
		// members it has already folded, and surface its cold_digests read-only.
		hidden := hiddenMembersFor(ts)
		budget := overviewTextBudget{remaining: perSourceTextBudget}
		item := map[string]any{
			"source_task_id": source.Task.TaskID,
			"inherited":      true,
			"task": map[string]any{
				"description": budget.take(source.Task.Description, 800),
				"goal":        budget.take(source.Task.Goal, 800),
				"status":      source.Task.Status,
			},
		}
		stats, statsErr := ts.Stats()

		edges, _ := ts.Edges(5000)
		parentsOf := map[int64][]int64{}
		yieldsOf := map[int64][]int64{}
		factFrom := map[int64]int64{}
		for _, edge := range edges {
			switch edge.Rel {
			case db.RelDerivedFrom, db.RelSpawns:
				parentsOf[edge.To] = append(parentsOf[edge.To], edge.From)
			case db.RelYields:
				yieldsOf[edge.From] = append(yieldsOf[edge.From], edge.To)
				factFrom[edge.To] = edge.From
			}
		}

		goals, _ := ts.ListByKind(db.KindGoal, relatedOverviewMaxGoalsPerSource)
		goalSummary := make([]map[string]any, 0, len(goals))
		for _, goal := range goals {
			var payload map[string]any
			_ = json.Unmarshal(goal.Payload, &payload)
			goalSummary = append(goalSummary, inheritedMap(map[string]any{
				"id": goal.ID, "state": goal.State, "text": budget.take(payload["text"], 400),
			}, source.Task.TaskID))
		}
		item["goals"] = goalSummary

		hints, _ := ts.ListByKind(db.KindHint, relatedOverviewMaxHintsPerSource)
		hintSummary := make([]map[string]any, 0, len(hints))
		for _, hint := range hints {
			var payload map[string]any
			_ = json.Unmarshal(hint.Payload, &payload)
			hintSummary = append(hintSummary, inheritedMap(map[string]any{
				"id": hint.ID, "state": hint.State, "text": budget.take(payload["text"], 400),
			}, source.Task.TaskID))
		}
		item["hints"] = hintSummary

		facts, _ := ts.ListByKind(db.KindFact, relatedOverviewMaxFactsPerSource)
		findings, _ := ts.ListByKind(db.KindFinding, relatedOverviewMaxFindingsPerTask)
		intentNodes, _ := ts.ListByKind(db.KindIntent, 300)
		terminalIntent := make(map[int64]bool, len(intentNodes))
		for _, intent := range intentNodes {
			terminalIntent[intent.ID] = inheritedIntentSummaryState(intent.State)
		}
		item["facts"] = len(facts)
		item["findings"] = len(findings)
		if statsErr == nil {
			item["facts"] = stats[db.KindFact]
			item["findings"] = stats[db.KindFinding]
			if stats[db.KindGoal] > len(goals) || stats[db.KindHint] > len(hints) ||
				stats[db.KindFact] > len(facts) || stats[db.KindFinding] > len(findings) {
				budget.truncated = true
			}
		}
		recentFindings := make([]map[string]any, 0, len(findings))
		for _, finding := range findings {
			entry := inheritedMap(compactFinding(finding), source.Task.TaskID)
			entry["summary"] = budget.take(entry["summary"], 400)
			recentFindings = append(recentFindings, entry)
		}
		item["recent_findings"] = recentFindings
		recentFacts := make([]map[string]any, 0, len(facts))
		for _, fact := range facts {
			if hidden(fact.ID) {
				continue // folded into this source's cold_digests â shown there (Â§2/Â§6.2)
			}
			m := inheritedMap(compactNode(fact), source.Task.TaskID)
			m["summary"] = budget.take(m["summary"], 400)
			if from := factFrom[fact.ID]; from > 0 && terminalIntent[from] {
				m["from_intent"] = from
			}
			var payload map[string]any
			if json.Unmarshal(fact.Payload, &payload) == nil {
				if confidence, ok := payload["confidence"].(string); ok && confidence != "" {
					m["confidence"] = confidence
				}
			}
			recentFacts = append(recentFacts, m)
		}
		item["recent_facts"] = recentFacts

		recentDoneRaw := recentTerminalIntents(ts, relatedOverviewMaxIntentsPerTask)
		recentDone := recentDoneRaw[:0] // in-place filter: drop this source's folded intents (Â§2)
		for _, intent := range recentDoneRaw {
			if hidden(intent.ID) {
				continue
			}
			recentDone = append(recentDone, intent)
		}
		for _, intent := range recentDone {
			intent.Inherited = true
			intent.SourceTaskID = source.Task.TaskID
		}
		intentResults := compactIntents(recentDone, parentsOf, yieldsOf)
		for i, intent := range recentDone {
			intentResults[i]["summary"] = budget.take(intentResults[i]["summary"], 400)
			acts, _, err := ts.ActivityPageForTerminalIntent(intent.ID, 0, 20)
			if err != nil {
				continue
			}
			var resultSummary, textFallback string
			for _, activity := range acts {
				switch activity.Kind {
				case "result":
					resultSummary = activity.Summary
				case "text":
					textFallback = activity.Summary
				}
			}
			if resultSummary == "" {
				resultSummary = textFallback
			}
			if resultSummary != "" {
				intentResults[i]["result_summary"] = budget.take(resultSummary, 800)
			}
		}
		item["recent_intent_results"] = intentResults
		// Â§2 cross-task: the source task's folded cold region, read-only, newest-member
		// first & capped like the current task's. Members (and overflow digests) are
		// resolvable via expand_digest(id)/node_detail(id), which search source tasks.
		if cds, more := coldDigestsRecent(ts, relatedOverviewMaxDigestsPerSource); len(cds) > 0 {
			for _, cd := range cds {
				cd["inherited"] = true
				cd["source_task_id"] = source.Task.TaskID
			}
			item["cold_digests"] = cds
			if len(more) > 0 {
				item["cold_digests_more"] = more // è¢«æªæ­çæ´æ§ digest ç idï¼expand_digest(id) å±å¼
			}
		}
		if statsErr == nil {
			item["node_stats"] = stats
		}

		if t.as != nil {
			if scopeRows, err := t.as.ListTaskScope(source.Task.TaskID); err == nil && len(scopeRows) > 0 {
				scopeCount := len(scopeRows)
				if len(scopeRows) > relatedOverviewMaxScopePerSource {
					scopeRows = scopeRows[:relatedOverviewMaxScopePerSource]
					budget.truncated = true
				}
				scope := make([]map[string]any, 0, len(scopeRows))
				for _, row := range scopeRows {
					entry := map[string]any{"kind": row.Kind, "source": budget.take(row.Source, 300)}
					switch {
					case row.Domain != "":
						entry["value"] = budget.take(row.Domain, 400)
					case row.Net != "":
						entry["value"] = budget.take(row.Net, 400)
					case row.Value != "":
						entry["value"] = budget.take(row.Value, 400)
					case row.CompanyID != nil:
						entry["company_id"] = *row.CompanyID
					}
					scope = append(scope, entry)
				}
				item["asset_scope"] = scope
				item["asset_scope_count"] = scopeCount
			}
			if coverage, err := t.as.TaskCoverage(source.Task.TaskID, source.Task.ExplorationID); err == nil {
				item["asset_coverage"] = map[string]any{
					"denominator": coverage.Denominator,
					"tested":      coverage.Tested,
					"pct":         coverage.Pct,
					"by_type":     coverage.ByType,
				}
			}
		}
		if budget.truncated {
			item["summary_truncated"] = true
		}
		out = append(out, item)
	}
	return out
}

func inheritedIntentSummaryState(state string) bool {
	switch state {
	case "done", "blocked", "exhausted", "stopped":
		return true
	default:
		return false
	}
}

// compactNode distills any exploration node to id + summary + state, dropping the
// big detail/evidence (fetch that on demand via node_detail).
func compactNode(n *db.Node) map[string]any {
	var p map[string]any
	_ = json.Unmarshal(n.Payload, &p)
	m := map[string]any{"id": n.ID, "state": n.State, "summary": p["summary"]}
	if n.Inherited {
		inheritedMap(m, n.SourceTaskID)
	}
	return m
}

// compactFinding is compactNode plus the vuln-specific vulnclass/severity.
func compactFinding(n *db.Node) map[string]any {
	var p map[string]any
	_ = json.Unmarshal(n.Payload, &p)
	m := map[string]any{"id": n.ID, "state": n.State, "summary": p["summary"]}
	if n.Inherited {
		inheritedMap(m, n.SourceTaskID)
	}
	if vc, ok := p["vulnclass"]; ok && vc != nil && vc != "" {
		m["vulnclass"] = vc
	}
	if sv, ok := p["severity"]; ok && sv != nil && sv != "" {
		m["severity"] = sv
	}
	return m
}

func (t *ToolSet) listFindings() actool.CoreTool {
	return t.readExpTool("list_findings", "åæ¬ä»»å¡åç´æ¥å³èä»»å¡çãç¡®è®¤æ¼æ´ã(ç´§åï¼id+task_id+intent_id+vulnclass+severity+æè¦+ç¶æ)ãå³èä»»å¡æ¡ç®å¸¦ source_task_id/inherited=true ä¸åªè¯»ãè¿éåªå«æ¼æ´ï¼æ®éæ¢ç´¢äºå®ç¨ list_factsï¼è¯¦æç¨ node_detail(id)ã",
		obj(map[string]any{}),
		func(context.Context, json.RawMessage) (actool.Result, error) {
			f, _ := t.ts.ListByKindWithSources(db.KindFinding, 500)
			if err := t.ts.PopulateFindingTrafficIDs(f); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			intentOf, _ := t.ts.FindingIntentsWithSources() // finding id -> äº§çå®ç intent id
			taskID := t.taskID
			if taskID <= 0 {
				taskID, _ = t.ts.TaskID()
			}
			out := make([]map[string]any, 0, len(f))
			for _, n := range f {
				m := compactFinding(n)
				if n.FindingID > 0 {
					m["finding_id"], m["finding_node_id"], m["traffic_count"] = n.FindingID, n.ID, n.TrafficCount
				}
				if n.Inherited {
					m["task_id"] = n.SourceTaskID
				} else {
					m["task_id"] = taskID
				}
				if iid, ok := intentOf[n.ID]; ok {
					m["intent_id"] = iid
				}
				out = append(out, m)
			}
			return jsonResult(out)
		})
}

// factsPageSize is the default page size for list_facts. Facts pile up on long
// tasks; returning all of them at once (the old behaviour) could blow up the
// context, so default to the newest page and let the agent page/filter for more.
const factsPageSize = 20

func (t *ToolSet) listFacts() actool.CoreTool {
	return t.readExpTool("list_facts", "åé¡µåæ¬ä»»å¡åç´æ¥å³èä»»å¡çãæ¢ç´¢äºå®/ç»è®ºãï¼ææ°å¨å(ç´§åï¼id+æè¦+ç¶æï¼æè¦è¿é¿ä¼æªæ­ï¼å¨æç¨ node_detail(id))ãåæ°åå¯éï¼limit(é»è®¤ 20ï¼ä¸é 100)ãbefore(æ¸¸æ ï¼ä¼ ä¸ä¸é¡µè¿åç next_before åæ´æ§çä¸é¡µï¼çç¥/0=ææ°ä¸é¡µ)ãq(ææè¦å³é®è¯è¿æ»¤)ãè¿å {facts, total, has_more, next_before}ï¼total æ¯è¿æ»¤åçæ»æ°ï¼has_more=true æ¶ç¨ next_before ç»§ç»­ç¿»é¡µãå³èä»»å¡æ¡ç®å¸¦ source_task_id/inherited=true ä¸åªè¯»ãæ¼æ´ç list_findingsã",
		obj(map[string]any{
			"limit":  intp("è¿åæ¡æ°ï¼é»è®¤ 20ï¼ä¸é 100"),
			"before": intp("åé¡µæ¸¸æ ï¼åªè¿å id å°äºè¯¥å¼çæ´æ§äºå®ï¼çç¥æ 0 = ææ°ä¸é¡µ"),
			"q":      str("æäºå®æè¦å³é®è¯è¿æ»¤ï¼ä¸åºåå¤§å°åï¼ï¼çç¥ = ä¸è¿æ»¤"),
		}),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			var a struct {
				Limit  int    `json:"limit"`
				Before int64  `json:"before"`
				Q      string `json:"q"`
			}
			_ = json.Unmarshal(in, &a)
			limit := a.Limit
			if limit <= 0 {
				limit = factsPageSize
			}
			if limit > 100 {
				limit = 100
			}
			f, hasMore, total, err := t.ts.ListByKindPageWithSources(db.KindFact, a.Before, limit, strings.TrimSpace(a.Q))
			if err != nil {
				return actool.Result{}, err
			}
			out := make([]map[string]any, 0, len(f))
			for _, n := range f {
				out = append(out, compactFact(n))
			}
			res := map[string]any{"facts": out, "total": total, "has_more": hasMore}
			if hasMore && len(f) > 0 {
				res["next_before"] = f[len(f)-1].ID // ä¼ åå®åä¸ä¸é¡µ(æ´æ§ç)
			}
			return jsonResult(res)
		})
}

// factSummaryMax caps a fact summary in list_facts output. Facts carry one-line
// conclusions, but nothing enforces brevity; a runaway summary must not bloat a
// whole page. Full text stays available via node_detail(id).
const factSummaryMax = 160

// compactFact is compactNode with the summary rune-capped for list_facts, so a
// page of facts stays bounded regardless of how long any single summary grew.
func compactFact(n *db.Node) map[string]any {
	m := compactNode(n)
	if s, ok := m["summary"].(string); ok && len([]rune(s)) > factSummaryMax {
		m["summary"] = string([]rune(s)[:factSummaryMax]) + "â¦"
		m["summary_truncated"] = true
	}
	return m
}

func (t *ToolSet) nodeDetail() actool.CoreTool {
	return t.readExpTool("node_detail", "æ id åæ¬ä»»å¡æç´æ¥å³èä»»å¡çãæ¢ç´¢å¾èç¹ãå®æ´åå®¹ãç»§æ¿èç¹å¸¦ source_task_id/inherited=true ä¸åªè¯»ãä»é list_facts/list_findings/graph_overview è¿åçæ¢ç´¢èç¹ idï¼èµäº§è¯·ç¨ list_assets/asset_neighborsã",
		obj(map[string]any{"id": idp("æ¢ç´¢å¾èç¹ id(éèµäº§ id)")}, "id"),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			var a struct {
				ID json.RawMessage `json:"id"`
			}
			_ = json.Unmarshal(in, &a)
			id := pid(a.ID)
			if id <= 0 {
				return actool.Errorf("id å¿å¡«"), nil
			}
			n, err := t.ts.GetNodeWithSources(id)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			if n == nil {
				return actool.Errorf(fmt.Sprintf("æªæ¾å°æ¢ç´¢èç¹ %dãè¥ä½ æ³æ¥çæ¯èµäº§ï¼è¯·ç¨ list_assets / asset_neighborsï¼èµäº§ä¸æ¢ç´¢èç¹æ¯ä¸åç id ç©ºé´ï¼èµäº§ id ä¸è½ä¼ ç» node_detailï¼ã", id)), nil
			}
			if err := t.ts.PopulateFindingTrafficIDs([]*db.Node{n}); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			return jsonResult(n) // full payload incl. detail / evidence, plus explicit finding IDs
		})
}

// --- planner write tools ---

// intentItem æ¯ add_intent æ¹é/åæ¡çä¸æ¡æ¢ç´¢æ¹åã
type intentItem struct {
	Summary   string            `json:"summary"`
	AssetIDs  []json.RawMessage `json:"asset_ids"`
	ParentIDs []json.RawMessage `json:"parent_ids"`
	Priority  int               `json:"priority"`
}

// addOneIntent åå»ºä¸æ¡æå¾èç¹å¹¶è¿ä¸æ¸¸è¡ç¼ï¼è¿å idã
// çº¦æï¼æå¾åªè½éå¨å·²ç¡®è®¤ç¥è¯ä¸ââæ¯ä¸ª parent_id å¿é¡»æ¯å·²å­å¨ç fact/finding
// èç¹ï¼ä¸è½æå¨å«çæå¾/ç®æ /æç¤ºä¸ï¼ãé¡¶å±å¨æ°æ¹åçç©º parent_idsï¼ååºè¿ origin factã
// è¿æ ·"æ¯ä¸ªæå¾é½è¿å° fact èç¹ãä¸æ¯åç°é©±å¨èéå­ç©ºè§å"ä»åå»ºè·¯å¾ä¸è¢«å¼ºå¶ã
func (t *ToolSet) addOneIntent(it intentItem) (int64, error) {
	if strings.TrimSpace(it.Summary) == "" {
		return 0, fmt.Errorf("summary ä¸è½ä¸ºç©º")
	}
	// åæ ¡éªéç¹ï¼å»ºèç¹åï¼é¿ååéç¹çä¸å­¤å¿æå¾ï¼ã
	parents := pidList(it.ParentIDs)
	for _, pidv := range parents {
		n, err := t.ts.GetNodeWithSources(pidv)
		if err != nil || n == nil {
			return 0, fmt.Errorf("parent_id %d ä¸å­å¨äºæ¬ä»»å¡æç´æ¥å³èä»»å¡ï¼parent_ids å¿é¡»æ¯å·²å­å¨çãäºå®(fact)/åç°(finding)ãèç¹ idï¼é¡¶å±å¨æ°æ¹åè¯·çç©º parent_ids", pidv)
		}
		if n.Kind != db.KindFact && n.Kind != db.KindFinding {
			return 0, fmt.Errorf("parent_id %d æ¯ %q èç¹ï¼ä¸è½ä½ä¸ºæå¾éç¹ï¼æå¾åªè½éå¨å·²ç¡®è®¤çãäºå®(fact)/åç°(finding)ãä¸ï¼ä¸è½æå¨æå¾/ç®æ /æç¤ºä¸ï¼é¡¶å±å¨æ°æ¹åè¯·çç©º parent_ids", pidv, n.Kind)
		}
	}
	priority := it.Priority
	if priority == 0 {
		priority = 5
	}
	anchors := pidList(it.AssetIDs)
	seenAnchors := map[int64]bool{}
	uniqueAnchors := anchors[:0]
	for _, id := range anchors {
		if !seenAnchors[id] {
			seenAnchors[id] = true
			uniqueAnchors = append(uniqueAnchors, id)
		}
	}
	anchors = uniqueAnchors
	if t.as != nil && t.taskID > 0 && len(anchors) > 0 {
		visible, err := t.as.GetByIDsInScope(t.taskID, anchors)
		if err != nil {
			return 0, fmt.Errorf("èµäº§å¯è§èå´æ ¡éªå¤±è´¥ï¼%w", err)
		}
		if len(visible) != len(anchors) {
			return 0, fmt.Errorf("ç®æ èµäº§ä¸å±äºæ¬ä»»å¡æç´æ¥å³èä»»å¡ï¼å¦éä½¿ç¨å¨å±èµäº§ï¼è¯·ç±ç¨æ·å¼å¯ãå±äº«å¨å±èµäº§ã")
		}
	}
	// èµäº§æ¦æªï¼æå¾ç»å®çèµäº§è¥å½ä¸­ç³»ç»èµäº§æ¦æªè§åï¼åç¦æ­¢ä¸åè¯¥æå¾ã
	if t.as != nil && len(anchors) > 0 {
		hits, err := t.as.CheckAssetsIntercept(t.taskID, anchors)
		if err != nil {
			return 0, fmt.Errorf("èµäº§æ¦æªæ ¡éªå¤±è´¥ï¼%w", err)
		}
		if len(hits) > 0 {
			var b strings.Builder
			fmt.Fprintf(&b, "æå¾ã%sãç»å®çèµäº§æªéè¿æµè¯èå´æ ¡éªï¼è¯·åæ­¢å¯¹ç¸å³èµäº§è¿è¡æµè¯ï¼", it.Summary)
			for _, h := range hits {
				fmt.Fprintf(&b, "\n - %s", h.Describe())
			}
			return 0, fmt.Errorf("%s", b.String())
		}
	}
	payload := map[string]any{"summary": it.Summary}
	if len(anchors) > 0 {
		payload["asset_ids"] = anchors
	}
	id, err := t.ts.AddIntent(payload, priority, anchors, "planner")
	if err != nil {
		return 0, err
	}
	// upstream lineage: link each (validated) fact/finding parent â this intent, so
	// "multiple facts combine into one new intent" is expressible.
	for _, parent := range parents {
		_ = t.ts.Link(parent, db.RelDerivedFrom, id)
	}
	// a top-level intent (no explicit parent) connects to the origin fact, so every
	// intent still traces back to a fact node â at task start the only fact is the
	// origin, and the first intents derive from it.
	if len(parents) == 0 {
		if origin, _ := t.ts.OriginFactID(); origin > 0 {
			_ = t.ts.Link(origin, db.RelDerivedFrom, id)
		}
	}
	return id, nil
}

func (t *ToolSet) addIntent() actool.CoreTool {
	return t.writeExpTool("add_intent", "çæãæ¢ç´¢æ¹åãåå¥ frontierï¼å¹¶è¿å¥æ¢ç´¢é¾è·¯ãæå¾æ¯å¼æ¾çæ¢ç´¢æ¹åï¼ä¸æ¯åºå®ç±»åââç¨ summary ä¸å¥è¯èªç±æè¿°è¦æ¢ç´¢/éªè¯/å©ç¨ä»ä¹ã\n"+
		"âä¼åæ¹éï¼ä¸è½®ç­åºçå¤ä¸ªæ°æ¹åæ¾è¿ intents æ°ç»ä¸æ¬¡æäº¤ï¼æ¯éæ¡è°ç¨çå¾è¿ï¼ãè¿å ids æ°ç»ï¼ä¸ intents ç­é¿ååºï¼å¤±è´¥é¡¹ id=0ï¼è¯¦æè§ errorsï¼ãåæ¡åçç¥ intents ç´æ¥ç»é¡¶å± summaryã",
		obj(map[string]any{
			"intents":    map[string]any{"type": "array", "description": "ãä¼åç¨è¿ä¸ªãè¦æ°å¢çæ¢ç´¢æ¹åæ°ç»ï¼æé¡ºåºå¤çãæ¯ä¸ªåç´ å­æ®µåä¸æ¹é¡¶å±å­æ®µï¼summary/asset_ids/parent_ids/priorityï¼ãè¿å ids ä¸æ¬æ°ç»ç­é¿ãååºã", "items": map[string]any{"type": "object"}},
			"summary":    str("[åæ¡] ä¸å¥è¯æè¿°è¿ä¸ªæ¢ç´¢æ¹åï¼åä»ä¹+ä¸ºä»ä¹ãå·²åæ¸æ¹åå³å¯ï¼ä¸ä¾èµèµäº§ idã"),
			"asset_ids":  map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "æ¬æ¹åè¦æµè¯/æ»å»çãç®æ èµäº§ idãï¼**å°½éä¼ **ï¼0/1/å¤ä¸ªï¼æ¯ list_assets è¿åçèµäº§ idï¼ä¸æ¯æ¢ç´¢èç¹ idï¼ï¼è¿æ¡æ¢ç´¢æ¹åéå¯¹åªäºèµäº§ï¼ç«ç¹/æ¥å£/åæ°/ä¸»æºç­ï¼ãåªè¦æ¹åå´ç»æäºå·ä½èµäº§å°±å¡å¿ä¼ ä¸ââå®æ¯ãè¿æ¡æ¢ç´¢æåªäºç®æ ãçç»æåæ è®°ï¼ç¨äºè¦çå»éãææå¾è¿å¥èµäº§é¾è·¯ãä»å½çº¯å¨å±ä¾¦å¯ãç¡®å®æ²¡æå·ä½ç®æ èµäº§æ¶æçç©ºã"},
			"parent_ids": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "ä¸æ¸¸éç¹ idï¼å¯éï¼0/1/å¤ä¸ªï¼ï¼æ¬æ¹åç±åªäºãå·²ç¡®è®¤çäºå®(fact)/åç°(finding)ãç»¼åå¾åºã**åªè½å¡«å·²å­å¨ç fact/finding èç¹ id,ä¸è½å¡«æå¾/ç®æ /æç¤º**ââæå¾å¿é¡»éå¨å·²ç¡®è®¤ç¥è¯ä¸,åç°é©±å¨èéå­ç©ºè§åãå¤ä¸ªäºå®å±åäº§çä¸ä¸ªæ°æå¾å°±ä¼ å¤ä¸ª;é¡¶å±å¨æ°ä¾¦å¯æ¹åè¯·çç©ºï¼ä¼èªå¨æå°ä»»å¡èµ·ç¹ origin factï¼ã"},
			"priority":   intp("ä¼åçº§ 0-10ï¼é»è®¤5"),
		}),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			var a struct {
				Intents    []intentItem `json:"intents"`
				intentItem              // åæ¡æ¨¡å¼ï¼é¡¶å± summary/asset_ids/parent_ids/priority
			}
			_ = json.Unmarshal(in, &a)
			batch := len(a.Intents) > 0
			items := a.Intents
			if !batch {
				items = []intentItem{a.intentItem}
			}

			ids := make([]int64, len(items))
			errs := map[string]string{}
			createdAny := false
			for i, it := range items {
				id, err := t.addOneIntent(it)
				if err != nil {
					errs[strconv.Itoa(i)] = err.Error()
					continue
				}
				ids[i] = id
				createdAny = true
			}

			// äººç»ä¸» agent ç´ææå¾ â è¥ä»»å¡å·² doneï¼æ  open ç®æ ç goalless åæ¯ï¼ï¼æå®
			// æå runningï¼worker æè½é¢è¿æ¡æå¾æ§è¡ãresumeTask ä»ç±ä¸» agent ç Chat æ¥å¥
			// (SetResumeTask)ï¼planner ç ToolSet ä¸º nilï¼æ planner èªå·±è° add_intent æ¶æ­¤æ®µ
			// no-opï¼ä¸å½±åå¶æ­£å¸¸äº§æå¾ãæå¾èç¹å·²å¨ä¸é¢å»ºå¥½(open)ï¼å¤æ´»æ¶ä¸ä¼è¢«è¯¯å¤æ½å¹²ã
			if createdAny && t.resumeTask != nil {
				t.resumeTask()
			}

			if !batch { // åæ¡ï¼ä¿æåè¿å
				if e, bad := errs["0"]; bad {
					return actool.Errorf(e), nil
				}
				return actool.Text(fmt.Sprintf("intent created: %d", ids[0])), nil
			}
			out := map[string]any{"ids": ids}
			if len(errs) > 0 {
				out["errors"] = errs
			}
			return jsonResult(out)
		})
}

func (t *ToolSet) listGoals() actool.CoreTool {
	return t.readExpTool("list_goals", "ååºæ¬ä»»å¡çç®æ èç¹åå¶ç¶æï¼open/metï¼ï¼ç¨äºå¤æ­æ¯å¦è¾¾æã",
		obj(map[string]any{}),
		func(context.Context, json.RawMessage) (actool.Result, error) {
			g, _ := t.ts.ListByKind(db.KindGoal, 100)
			return jsonResult(g)
		})
}

func (t *ToolSet) proveGoal() actool.CoreTool {
	return t.writeExpTool("prove_goal", "å½ä½ å¤æ­æä¸ªåç°/äºå®è¯æäºæä¸ªç®æ è¾¾ææ¶è°ç¨ï¼æè¯æ®èç¹è¿å°ç®æ èç¹ï¼å¹¶æ è®°ç®æ  metã",
		obj(map[string]any{
			"goal_id":     idp("ç®æ èç¹ id"),
			"evidence_id": idp("è¯æå®çåç°/äºå®èç¹ id"),
			"reason":      str("ä¸ºä»ä¹è¿ä¸ªè¯æ®æ»¡è¶³è¯¥ç®æ "),
		}, "goal_id", "evidence_id"),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			var a struct {
				GoalID     json.RawMessage `json:"goal_id"`
				EvidenceID json.RawMessage `json:"evidence_id"`
				Reason     string          `json:"reason"`
			}
			_ = json.Unmarshal(in, &a)
			goal, ev := pid(a.GoalID), pid(a.EvidenceID)
			if goal == 0 || ev == 0 {
				return actool.Errorf("goal_id å evidence_id å¿å¡«"), nil
			}
			goalNode, err := t.ts.GetNode(goal)
			if err != nil || goalNode == nil || goalNode.Kind != db.KindGoal {
				return actool.Errorf("goal_id å¿é¡»æ¯æ¬ä»»å¡çç®æ èç¹ï¼å³èä»»å¡ç®æ åªè¯»ï¼"), nil
			}
			evidenceNode, err := t.ts.GetNodeWithSources(ev)
			if err != nil || evidenceNode == nil || (evidenceNode.Kind != db.KindFact && evidenceNode.Kind != db.KindFinding) {
				return actool.Errorf("evidence_id å¿é¡»æ¯æ¬ä»»å¡æç´æ¥å³èä»»å¡çäºå®/æ¼æ´èç¹"), nil
			}
			_ = t.ts.Link(ev, db.RelProves, goal)
			_ = t.ts.SetNodeState(goal, "met")
			// æ¯æ è®°ä¸ä¸ªç®æ  metï¼å°±æ£æ¥æ¬ä»»å¡æ¯å¦ãææç®æ ãé½å·² metï¼è¥æ¯ï¼èªå¨å¤å®
			// ä»»å¡å®æï¼ç½® GoalMetï¼ï¼æ éåä¾èµæ¨¡åæ¾å¼è° goal_metã
			if goals, err := t.ts.ListByKind(db.KindGoal, 1000); err == nil && len(goals) > 0 {
				allMet := true
				for _, g := range goals {
					if g.State != "met" {
						allMet = false
						break
					}
				}
				if allMet {
					t.GoalMet = true
					t.Reason = fmt.Sprintf("ææ %d ä¸ªç®æ åå·² metï¼æåç± goal %d è§¦åï¼", len(goals), goal)
					return actool.Text(fmt.Sprintf("goal %d marked metï¼æ¬ä»»å¡ææç®æ åå·²è¾¾æï¼ä»»å¡èªå¨å¤å®å®æ", goal)), nil
				}
			}
			return actool.Text(fmt.Sprintf("goal %d marked met", goal)), nil
		})
}

func (t *ToolSet) goalMet() actool.CoreTool {
	return writeTool("goal_met", "ãç«å³ç»ææ´ä¸ªä»»å¡ãââä»å½ä½ ç¡®è®¤ä»»å¡çãå¨é¨ç®æ é½å·²çæ­£è¾¾æãæ´ä½æ¶å®ãæ¶æè°ï¼æ³¨ææ¯ä»»å¡ãæ´ä½ãå®æï¼ä»ä»è¾¾æäºå¶ä¸­æä¸ä¸ªç®æ /æä¸ä¸ªæ¼æ´ãä¸ç®ãââé£ç§æåµç¨ prove_goal æ è®°è¯¥ç®æ å³å¯ï¼ãâ ï¸å®ä¸æ¯ç¨æ¥âç»ææ¬è½®è§åâçï¼æ¬è½®æ²¡ææ°æå¾è¦æ´¾ãæå¨ç­ worker äº§åºï¼é½ãç´æ¥ç»ææ¬è½®å³å¯ï¼ä¸è¦è°æ¬å·¥å·ãï¼0 ä¸ªæå¾æ¯å®å¨æ­£å¸¸çï¼ãæ­£å¸¸å¤å®ä¼åç¨ prove_goal éä¸ªè¯æç®æ ï¼goal_met åªæ¯ç»è¿éä¸ªè¯æãç´æ¥ä»å¨å±æ¶å®çææ®µã",
		obj(map[string]any{"reason": str("è¾¾æçç±ï¼å¿é¡»æ¯ç®æ çæ­£è¾¾æçè¯æ®ï¼ä¸è½æ¯âæ¬è½®æ æ°æ¹åâè¿ç±»ç»ææ¬è½®ççç±ï¼")}, "reason"),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			var a struct{ Reason string }
			_ = json.Unmarshal(in, &a)
			t.GoalMet = true
			t.Reason = a.Reason
			return actool.Text("acknowledged: goal marked met"), nil
		})
}

// --- worker write tools ---

func (t *ToolSet) addFinding() actool.CoreTool {
	return writeTool("report_finding", "è®°å½ç¡®è®¤çæ¼æ´ï¼ç¨ evidence æä¾å½ä»¤è¾åºãæ¥å¿ç­å¯éªè¯è¯æ®ãä»»å¡ä¸ä¸æä¼ å½å intent_idãè¿åç finding_id æ¯ç¬ç«æ¼æ´è®°å½ IDï¼finding_node_id æ¯æ¢ç´¢èç¹ IDï¼ç¬¬ä¸è¡ä¿çè¯¥èç¹ç¼å·ï¼ã", obj(map[string]any{
		"vulnclass": str("æ¼æ´ç±»å«"), "name": str("æ¼æ´åç§°"), "severity": str("critical|high|medium|low"), "summary": str("åç°æè¦"),
		"intent_id": idp("å½åä»»å¡çæå¾ id"), "asset_ids": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "åå½±åèµäº§ id"},
		"evidence":         str("è¯æ®/PoC ææ¬"),
		"evidence_hint_id": idp("å¯éï¼æ¬ä»»å¡ä¸­å¯¹åºæ­¤æ¼æ´çæç¤ºèç¹ IDï¼èªå¨æºå¸¦å¶ç»æå traffic_refsï¼ä¸è½å¼ç¨ç»§æ¿æç¤ºæå¶ä»æ¼æ´çæç¤º"),
		"traffic_refs": map[string]any{"type": "array", "description": "å¯éï¼HTTP/HTTPS æ¼æ´åæ£ç´¢å¹¶éæ¡æ ¸å®è¯·æ±/ååºç¡®å®æ¯ææ¼æ´ç»è®ºï¼åæå¤ç°é¡ºåºå¡«åçå® IDãTCP ç­é HTTP æ¼æ´ãæªééææ¾ä¸å°ç¡®åè®°å½æ¶çç¥æä¼  []ï¼ä¸é»æ­¢ä¸æ¥ï¼å¯å¨ evidence è¯´æåå å¹¶æä¾å¶ä»å¯éªè¯è¯æ®ãä¸è¦çæµ IDãæåå/æ¶é´æ¨å®å³èæä»ä¸ºè¡¥åéå¤æ¢æµãç¨é baseline æ­£å¸¸å¯¹ç§ / proof æ¼æ´è¯æ / verification è¡¥åéªè¯ / supporting è¾å©è¯æ®ã",
			"items": obj(map[string]any{"traffic_id": str("traffic_search è¿åççå®æµé ID"), "role": map[string]any{"type": "string", "enum": []string{"baseline", "proof", "verification", "supporting"}}, "note": str("è¯¥æµéå¦ä½æ¯ææ¼æ´ç»è®º")}, "traffic_id")},
	}, "vulnclass", "severity", "summary"), func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
		var a struct {
			VulnClass, Name, Severity, Summary, Evidence string
			IntentID                                     json.RawMessage   `json:"intent_id"`
			AssetIDs                                     []json.RawMessage `json:"asset_ids"`
			TrafficRefs                                  []db.TrafficRef   `json:"traffic_refs"`
			EvidenceHintID                               json.RawMessage   `json:"evidence_hint_id"`
		}
		if err := json.Unmarshal(in, &a); err != nil {
			return actool.Errorf(err.Error()), nil
		}
		if t.ts == nil {
			return actool.Errorf("report_finding éè¦ä»»å¡ä¸ä¸æï¼å¹³å°å¯¹è¯è¯·éè¿ add_task_hint åå¯¹åºä»»å¡äº¤æ¥æ¼æ´ï¼å¹¶å¨æç¤ºä¸­æºå¸¦å·²æç traffic_refsï¼ç±ä»»å¡ Agent ç»è®°ãå·²ç»è®°æ¼æ´å¯ç¨ bind_finding_traffic è¡¥ç»ã"), nil
		}
		// Auto-binding off: ignore the evidence params instead of rejecting the call.
		// stripTrafficParameters already removes them from the advertised schema, but
		// models routinely emit fields anyway â failing here would discard a confirmed
		// finding over a stray parameter. The success path below reports evidence_status
		// "not_bound" with the "å·²å³é­ï¼å¯å¨é¡µé¢äººå·¥å³è" note, which is what the caller needs.
		if !findingTrafficBindingEnabled() {
			a.TrafficRefs, a.EvidenceHintID = nil, nil
		}
		if len(a.EvidenceHintID) > 0 && pid(a.EvidenceHintID) <= 0 {
			return actool.Errorf("evidence_hint_id å¿é¡»ä¸ºææçæç¤ºèç¹ IDï¼æ äº¤æ¥æç¤ºæ¶çç¥"), nil
		}
		refs, err := t.findingRefsFromHint(pid(a.EvidenceHintID), a.TrafficRefs)
		if err != nil {
			return actool.Errorf(err.Error()), nil
		}
		input := db.RecordFindingInput{TaskID: t.taskID, ExplorationID: t.ts.ID(), IntentID: pid(a.IntentID), VulnClass: a.VulnClass, Name: a.Name, Severity: a.Severity, Summary: a.Summary, Evidence: a.Evidence, Worker: t.worker, AssetIDs: pidList(a.AssetIDs)}
		var recorded *db.RecordedFinding
		if t.findingRecorder != nil {
			recorded, err = t.findingRecorder.Record(ctx, input, refs)
		} else if len(refs) > 0 {
			return actool.Errorf("æµéè¯æ®å­å¨ä¸å¯ç¨ï¼æªç»è®°æ¼æ´"), nil
		} else {
			recorded, err = t.ts.RecordFinding(ctx, input)
		}
		if err != nil {
			return actool.Errorf(err.Error()), nil
		}
		if t.notifyFinding != nil {
			iid := input.IntentID
			if iid <= 0 {
				iid = t.ownerNode
			}
			t.notifyFinding(iid, a.Summary)
		} else if t.notify != nil {
			t.notify()
		}
		t.writes.Findings++
		// Keep the first line's node-ID contract for existing reporter triggers.
		for i := range recorded.Traffic.Bindings {
			recorded.Traffic.Bindings[i].Snapshot.ReqHead = ""
			recorded.Traffic.Bindings[i].Snapshot.RespHead = ""
		}
		result := struct {
			*db.RecordedFinding
			EvidenceStatus string `json:"evidence_status"`
			EvidenceNote   string `json:"evidence_note,omitempty"`
		}{RecordedFinding: recorded, EvidenceStatus: "bound"}
		if len(recorded.Traffic.Bindings) == 0 {
			result.EvidenceStatus = "not_bound"
			result.EvidenceNote = "æ¼æ´å·²ä¿å­ï¼æªç»å®æµéãTCP/æ åæå½¢å¯æ­£å¸¸ç»§ç»­ï¼è¥å·²ææ ¸å®ç HTTP æµéï¼è¯·ç¨å¯ç¨ç bind_finding_traffic ææ¼æ´é¡µé¢è¡¥ç»ï¼åå®æè¯æ®äº¤æ¥ãä¸è¦éå¤åå»ºæ¼æ´ã"
			if !findingTrafficBindingEnabled() {
				result.EvidenceNote = "æ¼æ´å·²ä¿å­ãAgent èªå¨ç»å®æµéå·²å³é­ï¼å¯å¨é¡µé¢äººå·¥å³èæµéã"
			}
		}
		raw, _ := json.Marshal(result)
		return actool.Text(fmt.Sprintf("finding recorded: %d\n%s", recorded.NodeID, raw)), nil
	})
}

// recordFact writes a general exploration RESULT/conclusion (not a vuln, not a
// new asset) into the EXPLORATION graph, chained to the intent that produced it.
// This is the home for observations and â importantly â negative results
// ("port closed", "param not injectable", "no login found"). Such conclusions
// must NOT be stuffed into the asset graph via upsert_asset.
// factItem æ¯ record_fact æ¹é/åæ¡çä¸æ¡äºå®ã
type factItem struct {
	Intelligence []db.IntelligenceInput `json:"intelligence"`
	Summary      string                 `json:"summary"`
	Detail       string                 `json:"detail"`
	Evidence     string                 `json:"evidence"`   // ä¸è¡å³é®è¯æ®ï¼å½ä»¤+å³é®è¾åºè¡ï¼ï¼æ¯æç»è®ºãä¾¿äºäºåæ ¸å¯¹
	Confidence   string                 `json:"confidence"` // observedï¼ç´æ¥çå°ï¼| inferredï¼æ®ç°è±¡æ¨æ­ï¼
	IntentID     json.RawMessage        `json:"intent_id"`
	AssetIDs     []json.RawMessage      `json:"asset_ids"`
}

// recordOneFact åä¸æ¡ fact èç¹å¹¶è¿å°æå¾ï¼intentâyieldsâfactï¼ãdefaultIntent ä¸º
// æ¹éæ¶çé»è®¤æå¾ï¼æ¬æ¡æªç» intent_id æ¶ç¨ï¼ã
func (t *ToolSet) recordOneFact(it factItem, defaultIntent int64) (int64, error) {
	if strings.TrimSpace(it.Summary) == "" {
		return 0, fmt.Errorf("summary ä¸è½ä¸ºç©º")
	}
	payload := map[string]any{"summary": it.Summary}
	if it.Detail != "" {
		payload["detail"] = it.Detail
	}
	if e := strings.TrimSpace(it.Evidence); e != "" {
		payload["evidence"] = e
	}
	if c := strings.TrimSpace(it.Confidence); c != "" {
		payload["confidence"] = c
	}
	intent := pid(it.IntentID)
	if intent <= 0 {
		intent = defaultIntent
	}
	if intent > 0 {
		node, err := t.ts.GetNode(intent)
		if err != nil || node == nil || node.Kind != db.KindIntent {
			return 0, fmt.Errorf("intent_id å¿é¡»æ¯æ¬ä»»å¡çæå¾ï¼å³èä»»å¡æå¾åªè¯»ï¼")
		}
	}
	// a fact is its OWN node kind (distinct from a vuln finding).
	id, err := t.ts.AddNode(db.KindFact, payload, 5, "confirmed", t.worker, pidList(it.AssetIDs))
	if err != nil {
		return 0, err
	}
	if intent > 0 {
		_ = t.ts.Link(intent, db.RelYields, id) // chain: intent -> fact
	}
	t.writes.Facts++
	return id, nil
}

func (t *ToolSet) recordFact() actool.CoreTool {
	return t.writeExpTool("record_fact", "ææ¢ç´¢ãäºå®/ç»è®ºãåå¥æ¢ç´¢å¾ï¼è¿å°äº§çå®çæå¾ï¼intent_idï¼ãç¨äºè®°å½æ¢ç´¢ç»æââåæ¬æçº¹/æä¸¾ç­ãæ­£åç»è®ºãï¼å'ç«¯å£å³é­'/'åæ°ä¸å¯æ³¨å¥'/'æªåç°ç»å½å¥å£'ç­ãå¦å®ç»è®ºãã\n"+
		"â ï¸ä¸æ¬¡æ¢ç´¢çå¤ä¸ªè§å¯è¦ãæ±æ»æä¸æ¡äºå®ãï¼ä¸è¦ææå¤æ¡ï¼å¯ä»¥åå¹¶æä¸æ¡äºå®çå°±å°½éç¨ä¸æ¡äºå®è¡¨ç¤ºï¼summary=å¯¹æ¬æ¬¡ç»è®ºçæ»ç»æ§ä¸å¥è¯ï¼detail=ç¸å³ç»èï¼å¯å«å¤ä¸ªå·ä½é¡¹ï¼ãä¾ï¼æçº¹æå¾âä¸æ¡äºå® {summary:'è¯å«äº X ç«ç¹çææ¯æ ä¸ååºç¹å¾', detail:'nginx 1.25 / Vue3 / 200 / title=.. / body_len=..'}ï¼èä¸æ¯ç¶æç ãæçº¹ãæ é¢åè®°ä¸æ¡ãä¸æ¡æå¾éå¸¸åªäº§åºä¸æ¡äºå®ï¼æå¤ªç¢ä¼è®©å¾è°±æ éè¨èã\n"+
		"âfacts æ°ç»ç¨äºä¸æ¬¡åå¤æ¡ãå½¼æ­¤ä¸åãçç»è®ºï¼æ¯æ¡å¯çç¥ intent_idï¼é»è®¤ç¨é¡¶å± intent_idï¼ãè¿å ids æ°ç»ï¼ä¸ facts ç­é¿ååºã\n"+
		"â ï¸åªåä½ å¨å·¥å·è¾åºéãçå®çå°ãçç»è®ºï¼ä¸è¦èè¡¥ãevidence ä¸ confidence ç¨æ¥é²æ­¢ä¸åç¡®çç»è®ºæ±¡æå¾è°±ï¼\n"+
		"  Â· evidence=æ¯ææ¬ç»è®ºçãä¸è¡ãå³é®è¯æ®ï¼å½ä»¤+æè½è¯æçé£ä¸ä¸¤è¡è¾åºï¼ï¼**å¡å¿ç®æ´**ââç»èå·²å¨ detailï¼è¿éä¸è¦åç²å¤§æ®µè¾åºã\n"+
		"  Â· confidence=observedï¼è¾åºéç´æ¥çå°ï¼| inferredï¼æ®ç°è±¡æ¨æ­ï¼ã\n"+
		"  Â· **å¦å®ç±»ç»è®º**ï¼ä¸å¯æ³¨å¥/ç«¯å£å³é­/æªåç°å¥å£ç­ï¼åªå\"è§å¯ + è¯æ¢æ§è¯»æ³\"ââéè¿°ä½ å®éçå°ä»ä¹ï¼æ¹åæ¯å¦æ¾å¼ç±è§åèç»¼åå¨å±å®ï¼å¡å¿ç» evidenceï¼ææ®µæ²¡ç©·å°½æè¯æ®å¼±ï¼å«åªæ¢ä¸æ¬¡ãçèµ·æ¥åï¼æ  inferredï¼ç¡®å·²ç©·å°½ä¸ç´æ¥çå°ææ  observedã",
		obj(map[string]any{
			"facts":      map[string]any{"type": "array", "description": "ãæå¤æ¡ä¸åç»è®ºæ¶ç¨ãäºå®æ°ç»ï¼åç´ å­æ®µåä¸æ¹é¡¶å±å­æ®µï¼summary/detail/evidence/confidence/intent_id/asset_idsï¼ï¼çç¥ intent_id åç¨é¡¶å± intent_idãè¿å ids ä¸æ¬æ°ç»ç­é¿ãååºã", "items": map[string]any{"type": "object"}},
			"summary":    str("å¯¹æ¬æ¬¡æ¢ç´¢ç»è®ºçãæ»ç»æ§ä¸å¥è¯ãï¼æ¯å¯¹ detail çæ¦æ¬ï¼"),
			"intent_id":  idp("äº§çæ¬äºå®çæå¾ idï¼ä½ é¢å°çæå¾ï¼æ¹éæ¶ä½ä¸ºåæ¡é»è®¤ï¼"),
			"detail":     str("æ¬äºå®çç¸å³ç»èï¼æè¿æ¬¡æ¢ç´¢çå¤ä¸ªè§å¯äºå®é½åè¿è¿é"),
			"evidence":   str("ãä¸è¡ãå³é®è¯æ®ï¼å½ä»¤ + æè½è¯æç»è®ºçé£ä¸ä¸¤è¡è¾åºãå¡å¿ç®æ´ï¼ä¸è¦ç²å¤§æ®µè¾åºï¼ç»èæ¾ detailï¼ã"),
			"confidence": str("observedï¼è¾åºéç´æ¥çå°ï¼| inferredï¼æ®ç°è±¡æ¨æ­ï¼ãå¦å®ç»è®ºå¡å¿å¦å®æ æ³¨ã"),
			"asset_ids":  map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "ç¸å³èµäº§ idï¼å¯éï¼0/1/å¤ä¸ªï¼ï¼è¯¥äºå®æ¶ååªäºèµäº§"},
		}),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			var a struct {
				Facts    []factItem `json:"facts"`
				factItem            // åæ¡æ¨¡å¼ + æ¹éé»è®¤ intent_id
			}
			_ = json.Unmarshal(in, &a)
			batch := len(a.Facts) > 0
			items := a.Facts
			if !batch {
				items = []factItem{a.factItem}
			}
			defaultIntent := pid(a.factItem.IntentID) // é¡¶å± intent_id = æ¹éé»è®¤

			ids := make([]int64, len(items))
			errs := map[string]string{}
			for i, it := range items {
				id, err := t.recordOneFact(it, defaultIntent)
				if err != nil {
					errs[strconv.Itoa(i)] = err.Error()
					continue
				}
				ids[i] = id
				if intelligenceEnabled() {
					if len(it.Intelligence) > 20 {
						errs[strconv.Itoa(i)] = "äºå®å·²ä¿å­ï¼ææ¥æ¯æ¬¡æå¤ 20 æ¡"
						continue
					}
					for _, intel := range it.Intelligence {
						if len(intel.AssetIDs) == 0 {
							intel.AssetIDs = pidList(it.AssetIDs)
						}
						if _, err := t.saveIntelligence(ctx, id, intel); err != nil {
							errs[strconv.Itoa(i)] = fmt.Sprintf("äºå® #%d å·²ä¿å­ï¼ææ¥æªä¿å­ï¼%s", id, err)
							break
						}
					}
				}
			}

			if !batch { // åæ¡ï¼ä¿æåè¿å
				if e, bad := errs["0"]; bad {
					return actool.Errorf(e), nil
				}
				return actool.Text(fmt.Sprintf("fact recorded: %d", ids[0])), nil
			}
			out := map[string]any{"ids": ids}
			if len(errs) > 0 {
				out["errors"] = errs
			}
			return jsonResult(out)
		})
}

type hintItem struct {
	Text        string            `json:"text"`
	AssetIDs    []json.RawMessage `json:"asset_ids"`
	TrafficRefs []db.TrafficRef   `json:"traffic_refs"`
}

// addOneHint æä¸æ¡ hint èç¹(active/human)å°æ¢ç´¢å¾,å¯éå®èµäº§,è¿å idã
func (t *ToolSet) addOneHint(it hintItem) (int64, error) {
	if len(it.TrafficRefs) > 0 && !findingTrafficBindingEnabled() {
		return 0, fmt.Errorf("Agent èªå¨ç»å®æµéå·²å³é­ï¼æªä¿å­æºå¸¦ traffic_refs çæç¤ºï¼å¯å¨ç³»ç»è®¾ç½®å¼å¯ï¼æä»äº¤æ¥æå­")
	}
	if strings.TrimSpace(it.Text) == "" {
		return 0, fmt.Errorf("text ä¸è½ä¸ºç©º")
	}
	var anchors []int64
	for _, raw := range it.AssetIDs {
		if tid := pid(raw); tid > 0 {
			anchors = append(anchors, tid)
		}
	}
	refs, err := db.NormalizeTrafficRefs(it.TrafficRefs)
	if err != nil {
		return 0, err
	}
	payload := map[string]any{"text": it.Text}
	if len(refs) > 0 {
		payload["traffic_refs"] = refs
	}
	// å¤é planner ä¸å¨æ­¤å¤éæ¡åââç± addHint å¨æ´æ¹åå®åç»ä¸è§¦åä¸æ¬¡ï¼å¸¦ä¸æç¤ºææ¬ï¼ï¼
	// é¿åä¸æ¬¡ add_hint å¤æ¡æç¤ºéæ¡å·å± planner çè§¦åè¡ã
	return t.ts.AddNode(db.KindHint, payload, 0, "active", "human", anchors)
}

type goalItem struct {
	Text      string `json:"text"`
	VulnClass string `json:"vulnclass"`
}

// addOneGoal æä¸æ¡ goal èç¹(open)å°æ¢ç´¢å¾:è¿å°ä»»å¡æ ¹(origin fact,rel spawns)ã
// origin å t.worker(ç¼ºç system):goals æè§£å¨åå¥çè®° "goals"ãä¸» agent è¿è¡æ¶è®°
// "human"ãå¤é planner ç± setGoals å¨æ´æ¹åå®åç»ä¸å(è§ä¸),è¿éåªè´è´£è½åºã
// normalizeGoalText folds the cosmetic differences a model introduces between two
// calls about the same objective: extra spaces and letter case.
func normalizeGoalText(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

func (t *ToolSet) addOneGoal(it goalItem) (int64, error) {
	text := strings.TrimSpace(it.Text)
	if text == "" {
		return 0, fmt.Errorf("text ä¸è½ä¸ºç©º")
	}
	// The same objective comes back on a retry, and a batch can carry it twice.
	// Reuse the node we already have: every extra copy has to be proved on its
	// own before the task may close, so duplicates silently block completion.
	if existing, err := t.ts.ListByKind(db.KindGoal, 0); err == nil {
		want := normalizeGoalText(text)
		for _, n := range existing {
			var p map[string]any
			if json.Unmarshal(n.Payload, &p) != nil {
				continue
			}
			if cur, ok := p["text"].(string); ok && normalizeGoalText(cur) == want {
				return n.ID, nil
			}
		}
	}
	payload := map[string]any{"text": text}
	if vc := strings.TrimSpace(it.VulnClass); vc != "" {
		payload["vulnclass"] = vc
	}
	origin := t.worker
	if origin == "" {
		origin = "system"
	}
	id, err := t.ts.AddNode(db.KindGoal, payload, 0, "open", origin, nil)
	if err != nil {
		return 0, err
	}
	if of, _ := t.ts.OriginFactID(); of > 0 && id > 0 {
		_ = t.ts.Link(of, db.RelSpawns, id) // goals descend from the task root (origin fact)
	}
	return id, nil
}

// setGoals ç»ãæ¬ä»»å¡ãæ°å¢æ¢ç´¢ç®æ (goal èç¹)ãæ¢æ¯ç®æ æè§£å¨çæäº¤å·¥å·,ä¹æ¯ä¸»
// agent è¿è¡æ¶è¡¥ç®æ çå·¥å·ââåä¸ä¸ªåç®¡å·¥å·,å¯å¨ web ç«¯æ¹æè¿°/schemaãæ agent ç»å®ã
func (t *ToolSet) setGoals() actool.CoreTool {
	return writeTool("set_goals",
		"ç»ãæ¬ä»»å¡ãæ°å¢æ¢ç´¢ç®æ (goal)ãç®æ =æç»å¯äº¤ä»/å¯æ ¸éªçç»æ,ä¸æ¯æ»å»æ­¥éª¤æä¾¦å¯å¨ä½ã\n"+
			"âä¼åæ¹é:å¤ä¸ªç®æ æ¾è¿ goals æ°ç»ä¸æ¬¡æäº¤,è¿å ids ä¸ä¹ç­é¿ååº(å¤±è´¥é¡¹ id=0,è¯¦æè§ errors)ãåæ¡åçç¥ goals ç´æ¥ç»é¡¶å± textã\n"+
			"vulnclass å¯é:å¯¹åºæ¼æ´ç±»(å¦ SQLi/IDOR),ä¸å¡é»è¾ç±»ç®æ çç©ºãç®æ æ¯å¦è¾¾æç±ç³»ç»å¤å®æ è®° met,æ¬å·¥å·åªè´è´£æ°å¢ã",
		obj(map[string]any{
			"goals":     map[string]any{"type": "array", "description": "ãä¼åç¨è¿ä¸ªãè¦æ°å¢çç®æ æ°ç»,æé¡ºåºå¤çãæ¯ä¸ªåç´ :text(å¿å¡«,ä¸ä¸ªç¬ç«å¯éªè¯çæç»ç®æ )+ vulnclass(å¯é)ãè¿å ids ä¸æ¬æ°ç»ç­é¿ãååºã", "items": map[string]any{"type": "object"}},
			"text":      str("[åæ¡] ä¸ä¸ªç¬ç«å¯éªè¯çæç»ç®æ "),
			"vulnclass": str("[åæ¡] å¯¹åºæ¼æ´ç±»(è¥æç¡®),å¦ SQLi/IDOR;ä¸å¡é»è¾ç®æ å¯çç©º"),
		}),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			if t.ts == nil {
				return actool.Errorf("set_goals æªå¯ç¨: ExplorationStore æªåå§å"), nil
			}
			var a struct {
				Goals    []goalItem `json:"goals"`
				goalItem            // åæ¡æ¨¡å¼:é¡¶å± text/vulnclass
			}
			_ = json.Unmarshal(in, &a)
			batch := len(a.Goals) > 0
			items := a.Goals
			if !batch {
				items = []goalItem{a.goalItem}
			}

			ids := make([]int64, len(items))
			errs := map[string]string{}
			var addedTexts []string
			for i, it := range items {
				id, err := t.addOneGoal(it)
				if err != nil {
					errs[strconv.Itoa(i)] = err.Error()
					continue
				}
				ids[i] = id
				addedTexts = append(addedTexts, strings.TrimSpace(it.Text))
			}
			if len(addedTexts) > 0 {
				// å¤é planner(æ´æ¹ä¸æ¬¡)ãä¼å notifyGoal:ä¸æ¬¡ set_goals è®°ä¸æ¡ãäººæ°å¢äº
				// N ä¸ªç®æ :â¦ãè§¦å,ä¸éæ¡å·å±;æè§£å¨/worker æ æ­¤åè° â éåçº¯ notify(æè§£å¨
				// round-0 è¿ notify ä¹æ²¡æ¥,å³æ æä½,å ä¸ºæ­¤æ¶ planner å°æªå¯å¨)ã
				switch {
				case t.notifyGoal != nil:
					t.notifyGoal(addedTexts)
				case t.notify != nil:
					t.notify()
				}
				// ä¸» agent è¿è¡æ¶æ°å¢ç®æ  â æå·²å®æ/æåçä»»å¡æå running ç»§ç»­è·(ç»æé¨ä¼
				// åææ®é notify,å¿é¡»æ¾å¼å¤æ´»)ãä» mainagent æ¥äºæ­¤åè°;æè§£å¨/worker ä¸º nilã
				if t.resumeTask != nil {
					t.resumeTask()
				}
			}

			if !batch { // åæ¡:ä¿æåè¿å
				if e, bad := errs["0"]; bad {
					return actool.Errorf(e), nil
				}
				return actool.Text(fmt.Sprintf("goal added: %d", ids[0])), nil
			}
			out := map[string]any{"ids": ids}
			if len(errs) > 0 {
				out["errors"] = errs
			}
			return jsonResult(out)
		})
}

type constraintItem struct {
	Text string `json:"text"`
	Type string `json:"type"` // allow | deny
}

// addOneConstraint è½ä¸æ¡æä½çº¦æå° task_constraintsãorigin å t.worker(ç¼ºç system):
// æè§£å¨å "goals"ãä¸» agent å "human"ã
func (t *ToolSet) addOneConstraint(it constraintItem) (int64, error) {
	text := strings.TrimSpace(it.Text)
	if text == "" {
		return 0, fmt.Errorf("text ä¸è½ä¸ºç©º")
	}
	kind := strings.TrimSpace(strings.ToLower(it.Type))
	if kind == "" {
		kind = "deny" // é»è®¤æç¦æ­¢å¤ç:æªæ æ³¨ç±»åæ¶æ´ä¿å®
	}
	if kind != "allow" && kind != "deny" {
		return 0, fmt.Errorf("type å¿é¡»æ¯ allow æ deny")
	}
	return t.ts.AddConstraint(kind, text, t.worker)
}

// setConstraints ç»ãæ¬ä»»å¡ãæ°å¢æä½çº¦æ(allow=åè®¸åä»ä¹ / deny=ç¦æ­¢åä»ä¹)ãæ¢æ¯ç®æ 
// æè§£å¨ round-0 æ½çº¦æçæäº¤å·¥å·,ä¹æ¯ä¸» agent è¿è¡æ¶è¡¥çº¦æçå·¥å·ââåä¸åç®¡å·¥å·,å¯å¨ web
// ç«¯æ¹æè¿°/schemaãæ agent ç»å®ãçº¦æä¼è¢«æ³¨å¥ planner/worker çç³»ç»æç¤ºä»¥çº¦ææ¢ç´¢è¾¹çã
func (t *ToolSet) setConstraints() actool.CoreTool {
	return writeTool("set_constraints",
		"ç»ãæ¬ä»»å¡ãæ°å¢æä½çº¦æ,ç¨æ¥æ¡å®æ¢ç´¢è¾¹ç:type=allow(åè®¸åçæä½)æ deny(ç¦æ­¢åçæä½)ã\n"+
			"çº¦æ=å¯¹ãå¯ä»¥/ä¸å¯ä»¥ååªäºæä½ãçè§å®(å¦ãä»æµå½åç«¯å£,ä¸æ«å¶ä»ç«¯å£ããç¦æ­¢å¯¹çäº§åºååæä½ããåªåè®¸è¢«å¨ä¾¦å¯ã),ä¸æ¯ç®æ ãä¹ä¸æ¯æ»å»æ­¥éª¤ã\n"+
			"âä¼åæ¹é:å¤æ¡æ¾è¿ constraints æ°ç»ä¸æ¬¡æäº¤,è¿å ids ä¸ä¹ç­é¿ååº(å¤±è´¥é¡¹ id=0,è¯¦æè§ errors)ãåæ¡åçç¥ constraints ç´æ¥ç»é¡¶å± text/typeã\n"+
			"åªç»è®°ä»»å¡ç®æ /æè¿°éãæç¡®ååºãççº¦æ,ä¸è¦èé ;æ¿ä¸åç±»åæ¶ç¨ deny(æ´ä¿å®)ã",
		obj(map[string]any{
			"constraints": map[string]any{"type": "array", "description": "ãä¼åç¨è¿ä¸ªãè¦æ°å¢ççº¦ææ°ç»,æé¡ºåºå¤çãæ¯ä¸ªåç´ :text(å¿å¡«,ä¸æ¡çº¦æ)+ type(allow|deny)ãè¿å ids ä¸æ¬æ°ç»ç­é¿ãååºã", "items": map[string]any{"type": "object"}},
			"text":        str("[åæ¡] ä¸æ¡æä½çº¦æçåå®¹"),
			"type":        str("[åæ¡] allow(åè®¸)æ deny(ç¦æ­¢);ç¼ºçæ deny å¤ç"),
		}),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			if t.ts == nil {
				return actool.Errorf("set_constraints æªå¯ç¨: ExplorationStore æªåå§å"), nil
			}
			var a struct {
				Constraints    []constraintItem `json:"constraints"`
				constraintItem                  // åæ¡æ¨¡å¼:é¡¶å± text/type
			}
			_ = json.Unmarshal(in, &a)
			batch := len(a.Constraints) > 0
			items := a.Constraints
			if !batch {
				items = []constraintItem{a.constraintItem}
			}
			ids := make([]int64, len(items))
			errs := map[string]string{}
			for i, it := range items {
				id, err := t.addOneConstraint(it)
				if err != nil {
					errs[strconv.Itoa(i)] = err.Error()
					continue
				}
				ids[i] = id
			}
			if !batch { // åæ¡:ä¿æç®åè¿å
				if e, bad := errs["0"]; bad {
					return actool.Errorf(e), nil
				}
				return actool.Text(fmt.Sprintf("constraint added: %d", ids[0])), nil
			}
			out := map[string]any{"ids": ids}
			if len(errs) > 0 {
				out["errors"] = errs
			}
			return jsonResult(out)
		})
}

func (t *ToolSet) addHint() actool.CoreTool {
	return t.writeExpTool("add_hint", "æäººç±»/ä¸» agent çæç¥æç¤ºæå°æ¢ç´¢å¾ï¼è§åèä¸æ¬¡çææå¾æ¶ä¼è¯»å°å®ã\n"+
		"âä¼åæ¹éï¼å¤æ¡æç¤ºæ¾è¿ hints æ°ç»ä¸æ¬¡æäº¤ï¼æ¯éæ¡è°ç¨çå¾è¿ï¼ãè¿å ids æ°ç»ï¼ä¸ hints ç­é¿ååºï¼å¤±è´¥é¡¹ id=0ï¼è¯¦æè§ errorsï¼ãåæ¡åçç¥ hints ç´æ¥ç»é¡¶å± textã",
		obj(map[string]any{
			"hints":        map[string]any{"type": "array", "description": "ãä¼åç¨è¿ä¸ªãè¦æ°å¢çæç¤ºæ°ç»ï¼æé¡ºåºå¤çãæ¯ä¸ªåç´ å­æ®µåä¸æ¹é¡¶å±å­æ®µï¼text/asset_ids/traffic_refsï¼ãè¿å ids ä¸æ¬æ°ç»ç­é¿ãååºã", "items": obj(map[string]any{"text": str("æç¤ºåå®¹"), "asset_ids": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}}, "traffic_refs": HintTrafficSchema()})},
			"text":         str("[åæ¡] æç¤ºåå®¹ï¼å¦'éç¹æè®¤è¯åæ¥å£'"),
			"traffic_refs": HintTrafficSchema(),
			"asset_ids":    map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "éå®çèµäº§ idï¼å¯éï¼0/1/å¤ä¸ªï¼"},
		}),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			var a struct {
				Hints    []hintItem `json:"hints"`
				hintItem            // åæ¡æ¨¡å¼ï¼é¡¶å± text/asset_ids
			}
			_ = json.Unmarshal(in, &a)
			batch := len(a.Hints) > 0
			items := a.Hints
			if !batch {
				items = []hintItem{a.hintItem}
			}

			ids := make([]int64, len(items))
			errs := map[string]string{}
			var addedTexts []string
			for i, it := range items {
				id, err := t.addOneHint(it)
				if err != nil {
					errs[strconv.Itoa(i)] = err.Error()
					continue
				}
				ids[i] = id
				addedTexts = append(addedTexts, strings.TrimSpace(it.Text))
			}
			if len(addedTexts) > 0 {
				// å¤é plannerï¼æ´æ¹ä¸æ¬¡ï¼ãä¼å notifyHintï¼ä¸æ¬¡ add_hint è®°ä¸æ¡ãäººæ°å¢äº
				// N æ¡æç¥æç¤ºï¼â¦ãè§¦åï¼è®© planner æç¡®"æ¬è½®ç±æ°å¢ hint è§¦å"å¹¶çå°æç¤ºåå®¹ï¼
				// æªæ¥è¯¥åè°æ¶éåçº¯ notifyï¼bare wakeï¼hint ä»æå¨å¾éä¾å¶èªè¡è¯»åï¼ã
				switch {
				case t.notifyHint != nil:
					t.notifyHint(addedTexts)
				case t.notify != nil:
					t.notify()
				}
			}

			if !batch { // åæ¡ï¼ä¿æåè¿å
				if e, bad := errs["0"]; bad {
					return actool.Errorf(e), nil
				}
				return actool.Text(fmt.Sprintf("hint added: %d", ids[0])), nil
			}
			out := map[string]any{"ids": ids}
			if len(errs) > 0 {
				out["errors"] = errs
			}
			return jsonResult(out)
		})
}

// killWorkTool lets the planner terminate a single running work (by intent id).
func (t *ToolSet) killWorkTool() actool.CoreTool {
	return t.writeExpTool("kill_work", "ç»æ­¢ä¸æ¡æ­£å¨è¿è¡çæå¾(work)ãç¨äºå«åè·å/æ æä¹çæ¢ç´¢ï¼è¢«ç»æ­¢çæå¾æ è®°ä¸º stoppedï¼ä¸åèªå¨éé¢ãåç¨ get_worker_output ççå®å¨å¹²ååå³å®ã",
		obj(map[string]any{"intent_id": idp("è¦ç»æ­¢çæå¾ idï¼= work å¥æï¼")}, "intent_id"),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			if t.killWork == nil {
				return actool.Errorf("kill_work å½åä¸å¯ç¨"), nil
			}
			var a struct {
				IntentID json.RawMessage `json:"intent_id"`
			}
			_ = json.Unmarshal(in, &a)
			id := pid(a.IntentID)
			if id <= 0 {
				return actool.Errorf("intent_id å¿å¡«"), nil
			}
			node, err := t.ts.GetNode(id)
			if err != nil || node == nil || node.Kind != db.KindIntent {
				return actool.Errorf("intent_id å¿é¡»æ¯æ¬ä»»å¡çæå¾ï¼å³èä»»å¡æå¾åªè¯»ï¼"), nil
			}
			if err := t.killWork(id); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			return actool.Text(fmt.Sprintf("å·²åæå¾ %d ç work åéç»æ­¢ä¿¡å·", id)), nil
		})
}

// steerWorkTool lets the planner inject a mid-run course-correction into a running
// work WITHOUT killing it: the message reaches the worker before its next tool call,
// which re-plans its next step (already-gathered context is kept). For in-intent
// nudges ("åå Xãèç¦ Y"); if the whole direction is wrong use kill_work + a new intent.
func (t *ToolSet) steerWorkTool() actool.CoreTool {
	return t.writeExpTool("steer_work", "ç»ä¸æ¡æ­£å¨è¿è¡çæå¾(work)å®æ¶æ³¨å¥çº åæä»¤ï¼ä¸ææ­å®ãä¸ä¸¢å·²æè¿å±ï¼worker ä¼å¨ä¸ä¸æ­¥å¨ä½åæ¶å°ä½ çæä»¤å¹¶æ®æ­¤è°æ´ãç¨äº'å«åèµ° Xãèç¦ Y'è¿ç±»ãæå¾åãçº åï¼è¥æ¹åæ´ä¸ªéäºåºæ¹ç¨ kill_work åä¸æ°æå¾ãå»ºè®®åç¨ get_worker_output çå®å¨å¹²åã",
		obj(map[string]any{
			"intent_id": idp("è¦çº åçæå¾ idï¼= work å¥æï¼"),
			"message":   str("ç» worker ççº åæä»¤ï¼æç¡®è®©å®åæ­¢ä»ä¹ãè½¬åä»ä¹"),
		}, "intent_id", "message"),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			if t.steerWork == nil {
				return actool.Errorf("steer_work å½åä¸å¯ç¨"), nil
			}
			var a struct {
				IntentID json.RawMessage `json:"intent_id"`
				Message  string          `json:"message"`
			}
			_ = json.Unmarshal(in, &a)
			id := pid(a.IntentID)
			if id <= 0 {
				return actool.Errorf("intent_id å¿å¡«"), nil
			}
			node, err := t.ts.GetNode(id)
			if err != nil || node == nil || node.Kind != db.KindIntent {
				return actool.Errorf("intent_id å¿é¡»æ¯æ¬ä»»å¡çæå¾ï¼å³èä»»å¡æå¾åªè¯»ï¼"), nil
			}
			if strings.TrimSpace(a.Message) == "" {
				return actool.Errorf("message å¿å¡«"), nil
			}
			if err := t.steerWork(id, a.Message); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			return actool.Text(fmt.Sprintf("å·²åæå¾ %d ç work æ³¨å¥çº åæä»¤ï¼ä¸ä¸æ­¥çæï¼", id)), nil
		})
}

// getWorkerOutput returns a work's final (oræªè³ä¸­æ­¢æ¶ç) conclusion text by intent id.
func (t *ToolSet) getWorkerOutput() actool.CoreTool {
	return t.readExpTool("get_worker_output", "åæ¬ä»»å¡æç´æ¥å³èä»»å¡ææ¡æå¾(work)çæç»è¾åºç»è®ºãå³èä»»å¡ç»æå¸¦ source_task_id/inherited=true ä¸åªè¯»ãæ­£å¸¸ç»æè¿åå¶æ»ç»ï¼è¢«ç»æ­¢(stopped)/å¼å¸¸ç work è¿åå¶æªè³ä¸­æ­¢æ¶çæåè¾åºã",
		obj(map[string]any{"intent_id": idp("æå¾ idï¼= work å¥æï¼")}, "intent_id"),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			var a struct {
				IntentID json.RawMessage `json:"intent_id"`
			}
			_ = json.Unmarshal(in, &a)
			id := pid(a.IntentID)
			if id <= 0 {
				return actool.Errorf("intent_id å¿å¡«"), nil
			}
			intentNode, err := t.ts.GetNodeWithSources(id)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			if intentNode == nil || intentNode.Kind != db.KindIntent {
				return actool.Errorf("intent_id ä¸å±äºæ¬ä»»å¡æå¶ç´æ¥å³èä»»å¡"), nil
			}
			acts, _, err := t.ts.ActivityListWithSources(id, 0, 1000)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			var chosen, fallback *db.Activity
			for i := range acts {
				switch acts[i].Kind {
				case "result":
					chosen = &acts[i]
					fallback = &acts[i]
				case "text":
					fallback = &acts[i]
				}
			}
			pick := chosen
			if pick == nil {
				pick = fallback
			}
			if pick == nil {
				if intentNode.Inherited {
					return jsonResult(inheritedMap(map[string]any{
						"intent_id": id, "final_text": "ï¼è¯¥ work å°æ ä»»ä½è¾åºï¼",
					}, intentNode.SourceTaskID))
				}
				return actool.Text("ï¼è¯¥ work å°æ ä»»ä½è¾åºï¼"), nil
			}
			detail, _ := t.ts.ActivityDetailWithSources(pick.ID)
			if detail == "" {
				detail = pick.Summary
			}
			result := map[string]any{
				"intent_id": id, "final_text": detail,
				"summary": pick.Summary, "is_error": pick.IsError,
			}
			if intentNode.Inherited {
				inheritedMap(result, intentNode.SourceTaskID)
			}
			return jsonResult(result)
		})
}

// traceSteps renders summary-only trace rows, re-truncating each summary to 100
// chars â the stored summary is capped at 200 for the UI transcript; the trace
// tools want it tighter since a whole work's step list is many rows.
func traceSteps(acts []db.Activity) []map[string]any {
	steps := make([]map[string]any, 0, len(acts))
	for i := range acts {
		step := map[string]any{
			"step_id": acts[i].ID, "kind": acts[i].Kind, "tool": acts[i].Tool,
			"is_error": acts[i].IsError, "summary": firstLine(acts[i].Summary, 100),
		}
		if acts[i].Inherited {
			inheritedMap(step, acts[i].SourceTaskID)
		}
		steps = append(steps, step)
	}
	return steps
}

// getWorkerTrace exposes a work's execution PROCESS (not just its final output):
// list step summaries, keyword-search within one work, or pull full detail of a
// few specific steps. Thinking steps are excluded everywhere.
func (t *ToolSet) getWorkerTrace() actool.CoreTool {
	return t.readExpTool("get_worker_trace",
		"æ¥çææ¡æå¾(work)çãæ§è¡è¿ç¨ãï¼åºå«äº get_worker_output åªç»æç»ç»è®ºï¼ãä¸ç§ç¨æ³ï¼\n"+
			"â  åªä¼  intent_id â è¿åè¯¥ work æ¯ä¸æ­¥çæè¦æµï¼summaryâ¤100å­ï¼å« step_idï¼åªæ¯å¨ä½è½®å»ï¼ä¸å«å®æ´è¾åºï¼ï¼\n"+
			"â¡ intent_id + q â åªè¿åå½ä¸­å³é®å­çæ­¥éª¤æè¦ï¼å¨æè¦åå®æ´è¾åºéé½æï¼ä»åªç» summaryï¼è¦çåå®¹ç¨â¢ï¼ï¼\n"+
			"â¢ intent_id + step_ids â è¿åè¿äºæ­¥éª¤çå®æ´åå®¹(detail)ï¼ä¸æ¬¡æå¤å 5 ä¸ªï¼è¶åºåªè¿åå 5 ä¸ªå¹¶å¨ notice/omitted_step_ids éåç¥æªåçã\n"+
			"å¸åæµç¨ï¼åâ /â¡å®ä½å¯çæ­¥éª¤ç step_idï¼åç¨â¢åå¶å®æ´è¾åºãä¸å«æè(thinking)æ­¥éª¤ãæ¯æç´æ¥å³èä»»å¡çåå² traceï¼å¶ç»æå¸¦ source_task_id/inherited=true ä¸åªè¯»ã",
		obj(map[string]any{
			"intent_id": idp("æå¾ idï¼= work å¥æï¼"),
			"q":         str("å³é®å­ï¼åªè¿åæè¦/å®æ´è¾åºå½ä¸­å®çæ­¥éª¤ï¼å¯éï¼ä¸ step_ids äºæ¥ï¼"),
			"step_ids":  map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "è¦åå®æ´åå®¹ç step_idï¼æ¥èªâ /â¡è¿åï¼ä¸æ¬¡æå¤å 5 ä¸ªï¼å¤ä¼ åªè¿åå 5 ä¸ªï¼å¶ä½å¨ omitted_step_ids éååºï¼"},
			"limit":     intp("æè¦æµ/æ£ç´¢çè¿åä¸éï¼å¯éï¼"),
		}, "intent_id"),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			var a struct {
				IntentID json.RawMessage   `json:"intent_id"`
				Q        string            `json:"q"`
				StepIDs  []json.RawMessage `json:"step_ids"`
				Limit    int               `json:"limit"`
			}
			_ = json.Unmarshal(in, &a)
			id := pid(a.IntentID)
			if id <= 0 {
				return actool.Errorf("intent_id å¿å¡«"), nil
			}
			intentNode, nodeErr := t.ts.GetNodeWithSources(id)
			if nodeErr != nil {
				return actool.Errorf(nodeErr.Error()), nil
			}
			if intentNode == nil || intentNode.Kind != db.KindIntent {
				return actool.Errorf("intent_id ä¸å±äºæ¬ä»»å¡æå¶ç´æ¥å³èä»»å¡"), nil
			}
			// â¢ detail drill-down by step ids, thinking excluded by the store.
			if len(a.StepIDs) > 0 {
				// Dedup + drop invalid ids first so garbage/duplicates don't eat into
				// the per-call cap. detail is returned in full (untruncated), so the
				// cap bounds one tool result; over the cap we serve the first N and
				// tell the model exactly which ids were deferred, instead of erroring
				// and forcing it to re-plan the call.
				const maxStepIDs = 5
				var ids []int64
				seen := make(map[int64]bool)
				for _, raw := range a.StepIDs {
					if v := pid(raw); v > 0 && !seen[v] {
						seen[v] = true
						ids = append(ids, v)
					}
				}
				var omitted []int64
				if len(ids) > maxStepIDs {
					omitted = append(omitted, ids[maxStepIDs:]...)
					ids = ids[:maxStepIDs]
				}
				acts, err := t.ts.ActivityByIDsWithSources(ids)
				if err != nil {
					return actool.Errorf(err.Error()), nil
				}
				steps := make([]map[string]any, 0, len(acts))
				for i := range acts {
					if acts[i].NodeID == nil || *acts[i].NodeID != id || acts[i].Inherited != intentNode.Inherited ||
						(acts[i].Inherited && acts[i].SourceTaskID != intentNode.SourceTaskID) {
						continue
					}
					step := map[string]any{
						"step_id": acts[i].ID, "kind": acts[i].Kind, "tool": acts[i].Tool,
						"is_error": acts[i].IsError, "detail": acts[i].Detail,
					}
					if acts[i].Inherited {
						inheritedMap(step, acts[i].SourceTaskID)
					}
					steps = append(steps, step)
				}
				result := map[string]any{"intent_id": id, "steps": steps, "returned_step_ids": ids}
				if len(omitted) > 0 {
					// returned_step_ids/omitted_step_ids let the model decide programmatically
					// whether another call is worth it; the notice states the same in prose.
					result["omitted_step_ids"] = omitted
					result["notice"] = fmt.Sprintf(
						"æ¯æ¬¡æå¤å %d ä¸ªæ­¥éª¤çå®æ´åå®¹ï¼æ¬æ¬¡å·²è¿åå %d ä¸ªï¼%vï¼ï¼æªåç %d ä¸ªä¸º %vã"+
							"è¥è¿äºåå®¹å·²è¶³å¤å®ä½ï¼åæ éååå©ä½æ­¥éª¤ï¼ç¡®éç»§ç»­æ¶ï¼ç¨è¿äº step_id åè°ä¸æ¬¡ã",
						maxStepIDs, len(ids), ids, len(omitted), omitted)
				}
				if intentNode.Inherited {
					inheritedMap(result, intentNode.SourceTaskID)
				}
				return jsonResult(result)
			}
			// â /â¡ summary stream, optionally keyword-filtered; 100-char summaries.
			var acts []db.Activity
			var err error
			if strings.TrimSpace(a.Q) != "" {
				acts, err = t.ts.ActivityTraceSearchWithSources(id, a.Q, a.Limit)
			} else {
				acts, err = t.ts.ActivityTraceWithSources(id, a.Limit)
			}
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			result := map[string]any{"intent_id": id, "steps": traceSteps(acts)}
			if intentNode.Inherited {
				inheritedMap(result, intentNode.SourceTaskID)
			}
			return jsonResult(result)
		})
}

// searchAllWorkerTraces keyword-searches EVERY work's process in this task â for
// finding what a worker saw but never wrote back as a fact. Returns only matching
// summaries (â¤100 chars), each tagged with its intent_id for follow-up drill-down.
func (t *ToolSet) searchAllWorkerTraces() actool.CoreTool {
	return t.readExpTool("search_all_worker_traces",
		"ãéå¸¸ä¸æ¨èä½¿ç¨ï¼å ä¸ºç³»ç»ä¸­å·²ç»ç»äºå¤§é¨åä¿¡æ¯äºãå¨ãæ¬ä»»å¡å¶ä» work çæ§è¡è¿ç¨ãéæå³é®å­(q)æ£ç´¢ââç¨äºæ¾åæä¸ª worker è§è¿ãå´æ²¡åè¿ fact çä¸è¥¿ï¼æè·¯å¾/token/æ¥éç­ï¼ã"+
			"å·²èªå¨æé¤ä½ èªå·±è¿æ¡æå¾çæ­¥éª¤ï¼é£äºæ¬å°±å¨ä½ ä¸ä¸æéï¼ã"+
			"åªè¿åå½ä¸­æ­¥éª¤çæè¦(summaryâ¤100å­)ï¼æ¯æ¡å¸¦ intent_idï¼æ®æ­¤åç¨ get_worker_trace(intent_id, step_ids=[...]) åå®æ´åå®¹ã",
		obj(map[string]any{
			"q":     str("å³é®å­ï¼å¨ææ work æ­¥éª¤çæè¦+å®æ´è¾åºéæï¼"),
			"limit": intp("è¿åä¸éï¼é»è®¤ 100ï¼å¯éï¼"),
		}, "q"),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			var a struct {
				Q     string `json:"q"`
				Limit int    `json:"limit"`
			}
			_ = json.Unmarshal(in, &a)
			if strings.TrimSpace(a.Q) == "" {
				return actool.Errorf("q å¿å¡«"), nil
			}
			// æé¤è°ç¨èèªèº«è¿æ¡æå¾çæ­¥éª¤ï¼worker çèªæ trace å·²å¨å¶ä¸ä¸æéï¼ã
			acts, err := t.ts.ActivityTraceSearchAllWithSources(t.ownerNode, a.Q, a.Limit)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			hits := make([]map[string]any, 0, len(acts))
			for i := range acts {
				var intent int64
				if acts[i].NodeID != nil {
					intent = *acts[i].NodeID
				}
				hit := map[string]any{
					"intent_id": intent, "step_id": acts[i].ID, "worker": acts[i].Worker,
					"kind": acts[i].Kind, "tool": acts[i].Tool, "is_error": acts[i].IsError,
					"summary": firstLine(acts[i].Summary, 100),
				}
				if acts[i].Inherited {
					inheritedMap(hit, acts[i].SourceTaskID)
				}
				hits = append(hits, hit)
			}
			return jsonResult(map[string]any{"query": a.Q, "hits": hits})
		})
}

// listWorkerTraces gives a worker (which has no graph_overview and can't see the
// intent graph) a lightweight index of the works in this task â intent_id +
// one-line summary + state â so it can DISCOVER which works to inspect via
// get_worker_trace. Without this a worker only knows intent_ids that come back
// from search_all_worker_traces hits. Excludes still-open intents (not yet run â
// no process to inspect).
func (t *ToolSet) listWorkerTraces() actool.CoreTool {
	return t.readExpTool("list_worker_traces",
		"ãéå¸¸ä¸æ¨èä½¿ç¨ï¼å ä¸ºç³»ç»ä¸­å·²ç»ç»äºå¤§é¨åä¿¡æ¯äºãååºæ¬ä»»å¡éãå·²è·è¿ç workï¼æå¾ï¼ãç´¢å¼ï¼intent_id + ä¸å¥è¯æ¹å(summary) + ç¶æã"+
			"ä½ (worker)çä¸å°æ¢ç´¢å¾ï¼ç¨å®æ¥åç°æåªäº work å¼å¾ç¿»çââåç¨ get_worker_trace(intent_id) çå¶æ­¥éª¤ãget_worker_trace(intent_id, step_ids=[...]) åè¯¦æã"+
			"åªåå·²æ§è¡ç(running/done/exhausted/blocked/stopped)ï¼ä¸å«è¿æ²¡è·ç openãæ³¨æï¼ä½ çä»»å¡è¾¹çä»æ¯ä½ é¢å°çé£æ¡æå¾ï¼çå«ç work åªä¸ºå¤ç¨è§å¯/é¿åéå¤å³å¨ã",
		obj(map[string]any{
			"q":     str("æ summary å³é®å­è¿æ»¤ï¼å¯éï¼"),
			"limit": intp("è¿åä¸éï¼é»è®¤ 50ï¼å¯éï¼"),
		}),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			var a struct {
				Q     string `json:"q"`
				Limit int    `json:"limit"`
			}
			_ = json.Unmarshal(in, &a)
			limit := a.Limit
			if limit <= 0 {
				limit = 50
			}
			all, err := t.ts.ListByKindWithSources(db.KindIntent, 500)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			q := strings.ToLower(strings.TrimSpace(a.Q))
			out := make([]map[string]any, 0, limit)
			for _, n := range all {
				if n.Inherited && n.State == "running" {
					continue
				}
				switch n.State {
				case "running", "done", "exhausted", "blocked", "stopped": // has run â has a process
				default:
					continue
				}
				var p map[string]any
				_ = json.Unmarshal(n.Payload, &p)
				summary, _ := p["summary"].(string)
				if q != "" && !strings.Contains(strings.ToLower(summary), q) {
					continue
				}
				item := map[string]any{"intent_id": n.ID, "summary": summary, "state": n.State}
				if n.Inherited {
					inheritedMap(item, n.SourceTaskID)
				}
				out = append(out, item)
				if len(out) >= limit {
					break
				}
			}
			return jsonResult(map[string]any{"works": out})
		})
}

// PlannerTools is the read + intent-generation + goal-judgement tool set.
func (t *ToolSet) PlannerTools() []actool.CoreTool {
	return []actool.CoreTool{
		t.graphOverview(), t.listFindings(), t.listFacts(), t.nodeDetail(),
		// cold-digest Â§6.1: restore folded cold nodes (digest body â members â detail).
		t.expandDigest(),
		t.getWorkerOutput(), t.getWorkerTrace(), t.searchAllWorkerTraces(), t.listGoals(), t.addIntent(), t.proveGoal(), t.goalMet(),
		t.killWorkTool(), t.steerWorkTool(),
		// report_findingï¼è§åæå¿ç å¤æ¶è¥èªèº«å·²ç¡®è¯æ¼æ´ï¼å¯ç´æ¥ç»è®°ï¼ä¸ worker åå·¥å·ï¼ã
		t.addFinding(),
		// list_companiesï¼æ¥çä¼ä¸åè¡¨ + scope + èµäº§æ°ï¼æ¿ company_id / çè§£å½å±èå´ï¼ã
		t.listCompanies(),
		// list_assetsï¼è§åæ¶æ DSL æ£ç´¢å¨èµäº§åºï¼éå list_untested_assets ç"èå´åæªæµ"è§è§ï¼
		// è¡¥ä¸"æåå/æçº¹/ç«¯å£/ç¶æç ç­æ¡ä»¶å¨æ´åºéæ¥"çè½åï¼ã
		t.listAssets(),
		// add_company_scopeï¼è§åæ¶å¯æåå/IP/CIDR/ICP/å³é®è¯çº³å¥æå¬å¸çèµäº§èå´ï¼èªå¨è®¤é¢å½ä¸­èµäº§ï¼ã
		t.addCompanyScope(),
		// add_task_scopeï¼ä¸»å¨ææ´æ ¹å/æ´å¬å¸/æå­å/IP çº³å¥æ¬ä»»å¡æµè¯èå´(è¦çåº¦åæ¯)ã
		t.addTaskScope(),
		// list_untested_assetsï¼æéæ¥æ¬ä»»å¡èå´åæªæµèµäº§(ç±»å+åé¡µ)ï¼èªè¡å³å®è¡¥æµã
		t.listUntestedAssets(),
	}
}
