package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

// openHypothesisStore 建一个独立 exploration 并返回绑定它的 store；连不上库就 skip。
// 关连接先注册（t.Cleanup 是 LIFO），删数据清理后注册 → 删除在前、关连接在后。
func openHypothesisStore(t *testing.T) (*db.DB, *db.ExplorationStore) {
	t.Helper()
	d := testDB(t)
	t.Cleanup(func() { d.Close() })
	expID, err := d.CreateExploration("b4-hypothesis", "假设卡与 verdict 回写")
	if err != nil {
		t.Fatal(err)
	}
	cleanupExec(t, d, `DELETE FROM explorations WHERE id=$1`, expID)
	return d, d.Exploration(expID)
}

// addIntentRaw 直接调 add_intent 并返回结果文本（被拒时就是那句可读错误）。
func addIntentRaw(t *testing.T, ts *ToolSet, payload any) string {
	t.Helper()
	raw, _ := json.Marshal(payload)
	res, err := ts.addIntent().Call(context.Background(), raw, nil)
	if err != nil {
		t.Fatalf("add_intent Call err: %v", err)
	}
	return res.Flatten()
}

// recordFactRaw 直接调 record_fact 并返回结果文本。
func recordFactRaw(t *testing.T, ts *ToolSet, payload any) string {
	t.Helper()
	raw, _ := json.Marshal(payload)
	res, err := ts.recordFact().Call(context.Background(), raw, nil)
	if err != nil {
		t.Fatalf("record_fact Call err: %v", err)
	}
	return res.Flatten()
}

// TestHypothesisCardRequiresFalsify 是 B4 第一条验收：带 vuln_class 但缺 falsify_if
// → 返回可读错误（不静默接受）；补齐 → 建意图成功且顺手建了格子。
func TestHypothesisCardRequiresFalsify(t *testing.T) {
	_, es := openHypothesisStore(t)
	ts := NewToolSet(es, "planner")

	base := map[string]any{
		"summary":           "验证 /api/user/info 的 idor：换个 id 看能否读到别人资料",
		"hypothesis":        "接口只按 id 取用户资料、不校验归属，用户态即可越权读他人信息",
		"vuln_class":        "idor",
		"entry_point":       "GET /api/user/info?id=",
		"auth_state":        "user",
		"verify_cmd":        "curl -s -b cookie.txt 'http://t/api/user/info?id=2'",
		"expected_evidence": "返回 200 且 body 里的 username 不是当前登录用户",
		"est_cost":          2,
	}

	// 1) 缺 falsify_if → 报错，且错误里点名缺什么
	text := addIntentRaw(t, ts, base)
	if !strings.Contains(text, "falsify_if") {
		t.Fatalf("缺 falsify_if 应返回点名错误, got: %s", text)
	}
	// 2) 缺 verify_cmd 同理
	noVerify := map[string]any{}
	for k, v := range base {
		noVerify[k] = v
	}
	delete(noVerify, "verify_cmd")
	noVerify["falsify_if"] = "返回 403/404 或 body 与当前用户一致"
	text = addIntentRaw(t, ts, noVerify)
	if !strings.Contains(text, "verify_cmd") {
		t.Fatalf("缺 verify_cmd 应返回点名错误, got: %s", text)
	}
	// 3) 闭集外的 vuln_class
	badClass := map[string]any{}
	for k, v := range base {
		badClass[k] = v
	}
	badClass["vuln_class"] = "magic"
	badClass["falsify_if"] = "x"
	text = addIntentRaw(t, ts, badClass)
	if !strings.Contains(text, "vuln_class") {
		t.Fatalf("闭集外应报错, got: %s", text)
	}
	// 上面三次都不该留下任何节点
	if cells, _ := es.ListSurfaceCells("", 10); len(cells) != 0 {
		t.Fatalf("被拒的假设卡不该建格, got %d", len(cells))
	}
	if intents, _ := es.ListByKind(db.KindIntent, 10); len(intents) != 0 {
		t.Fatalf("被拒的假设卡不该留孤儿意图, got %d", len(intents))
	}

	// 4) 补齐 → 成功
	base["falsify_if"] = "返回 403/404，或多次换 id 拿到的都是当前用户自己的数据"
	text = addIntentRaw(t, ts, base)
	if !strings.Contains(text, "intent created") {
		t.Fatalf("补齐后应成功, got: %s", text)
	}

	// 格子被建出来了，且状态是 testing（已派出去在验）
	cells, err := es.ListSurfaceCells("", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(cells) != 1 {
		t.Fatalf("want 1 个格子, got %d", len(cells))
	}
	cell, _ := db.ParseSurfaceCell(cells[0])
	if cell.VulnClass != "idor" || cell.AuthState != "user" || cell.EntryPoint != "GET /api/user/info?id=" {
		t.Fatalf("格子字段不对: %+v", cell)
	}
	if cell.State != db.SurfaceStateTesting {
		t.Fatalf("派单后格子应为 testing, got %q", cell.State)
	}
	if cell.EstCost != 2 {
		t.Fatalf("est_cost 应落进格子（EV 的 Cost）, got %d", cell.EstCost)
	}

	// 意图 payload 里记了格子和假设卡，worker 领到就有验证方案
	intents, _ := es.ListByKind(db.KindIntent, 10)
	var p map[string]any
	if err := json.Unmarshal(intents[0].Payload, &p); err != nil {
		t.Fatal(err)
	}
	cellID, _ := p["surface_cell_id"].(float64)
	if int64(cellID) != cells[0].ID {
		t.Fatalf("意图应记 surface_cell_id=%d, payload=%v", cells[0].ID, p)
	}
	for _, k := range []string{"hypothesis", "verify_cmd", "expected_evidence", "falsify_if", "vuln_class", "entry_point", "auth_state"} {
		if _, ok := p[k]; !ok {
			t.Fatalf("意图 payload 缺假设卡字段 %q: %v", k, p)
		}
	}
}

// TestRecordFactVerdictWritesBackCell 是 B4 第二条验收：record_fact(verdict=rejected,
// surface_cell_id=X) 后 X 的 state 变 negative、tries +1。
func TestRecordFactVerdictWritesBackCell(t *testing.T) {
	_, es := openHypothesisStore(t)
	planner := NewToolSet(es, "planner")
	worker := NewToolSet(es, "worker-1")

	// 先派一条带假设卡的意图 → 拿到格子
	if text := addIntentRaw(t, planner, map[string]any{
		"summary":     "验证 /login 的 sqli",
		"vuln_class":  "sqli",
		"entry_point": "POST /login",
		"auth_state":  "anon",
		"verify_cmd":  "curl -s -d \"u=admin'-- -&p=x\" http://t/login",
		"falsify_if":  "返回固定错误页、且 ' 与 \\' 的行为无差异",
	}); !strings.Contains(text, "intent created") {
		t.Fatalf("派意图失败: %s", text)
	}
	cells, _ := es.ListSurfaceCells("", 10)
	if len(cells) != 1 {
		t.Fatalf("want 1 格, got %d", len(cells))
	}
	cellID := cells[0].ID
	intents, _ := es.ListByKind(db.KindIntent, 10)

	// verdict=rejected + surface_cell_id → negative, tries+1
	text := recordFactRaw(t, worker, map[string]any{
		"summary":         "拒绝了 /login 的 sqli：单引号与转义单引号返回同一错误页",
		"evidence":        "curl POST /login u=admin'-- - → 500 固定错误页；u=admin\\'-- - 同样 500",
		"confidence":      "observed",
		"intent_id":       intents[0].ID,
		"verdict":         "rejected",
		"surface_cell_id": cellID,
	})
	if !strings.Contains(text, "fact recorded") {
		t.Fatalf("record_fact 失败: %s", text)
	}
	n, err := es.GetNode(cellID)
	if err != nil || n == nil {
		t.Fatalf("读格子失败: %v", err)
	}
	if n.State != db.SurfaceStateNegative {
		t.Fatalf("rejected 应把格子写成 negative, got %q", n.State)
	}
	cell, _ := db.ParseSurfaceCell(*n)
	if cell.Tries != 2 {
		t.Fatalf("tries 应 +1（派单 1 + 回写 1 = 2）, got %d", cell.Tries)
	}
	if cell.EvidenceID == 0 {
		t.Fatal("回写应把这条事实记成格子的证据节点")
	}

	// 事实本身带 verdict，可被检索回溯
	facts, _ := es.ListByKind(db.KindFact, 10)
	if len(facts) == 0 {
		t.Fatal("没有 fact 落库")
	}
	var fp map[string]any
	_ = json.Unmarshal(facts[0].Payload, &fp)
	if fp["verdict"] != "rejected" {
		t.Fatalf("fact payload 应带 verdict=rejected, got %v", fp["verdict"])
	}
	if factCell, _ := fp["surface_cell_id"].(float64); int64(factCell) != cellID {
		t.Fatalf("fact payload 应记 surface_cell_id=%d", cellID)
	}

	// confirmed → exploited
	text = recordFactRaw(t, worker, map[string]any{
		"summary":         "另一条断言：该接口确实存在布尔盲注",
		"evidence":        "and 1=1 → 200/1203B；and 1=2 → 200/87B",
		"intent_id":       intents[0].ID,
		"verdict":         "confirmed",
		"surface_cell_id": cellID,
	})
	if !strings.Contains(text, "fact recorded") {
		t.Fatalf("record_fact 失败: %s", text)
	}
	if n, _ = es.GetNode(cellID); n.State != db.SurfaceStateExploited {
		t.Fatalf("confirmed 应把格子写成 exploited, got %q", n.State)
	}

	// inconclusive → suspected
	text = recordFactRaw(t, worker, map[string]any{
		"summary":         "再验一次，响应差异不稳定",
		"intent_id":       intents[0].ID,
		"verdict":         "inconclusive",
		"surface_cell_id": cellID,
	})
	if !strings.Contains(text, "fact recorded") {
		t.Fatalf("record_fact 失败: %s", text)
	}
	if n, _ = es.GetNode(cellID); n.State != db.SurfaceStateSuspected {
		t.Fatalf("inconclusive 应把格子写成 suspected, got %q", n.State)
	}

	// 非法 verdict 直接拒绝（不写一半）
	if text := recordFactRaw(t, worker, map[string]any{"summary": "x", "verdict": "probably"}); !strings.Contains(text, "verdict") {
		t.Fatalf("非法 verdict 应报错, got: %s", text)
	}
}

// TestRecordFactVerdictWithoutCellID 覆盖"模型没拿到 cell_id"的兜底：按意图上的假设卡
// 定位同一格，结论不会丢，且 tries 只 +1（不会因为建格+回写被算两次）。
func TestRecordFactVerdictWithoutCellID(t *testing.T) {
	_, es := openHypothesisStore(t)
	planner := NewToolSet(es, "planner")
	worker := NewToolSet(es, "worker-1")

	if text := addIntentRaw(t, planner, map[string]any{
		"summary":     "验证 /download 的 lfi",
		"vuln_class":  "lfi_traversal",
		"entry_point": "GET /download?file=",
		"verify_cmd":  "curl -s 'http://t/download?file=../../../../etc/passwd'",
		"falsify_if":  "返回固定 404 或内容不含 root:x:0:0",
	}); !strings.Contains(text, "intent created") {
		t.Fatalf("派意图失败: %s", text)
	}
	cells, _ := es.ListSurfaceCells("", 10)
	if len(cells) != 1 {
		t.Fatalf("want 1 格, got %d", len(cells))
	}
	intents, _ := es.ListByKind(db.KindIntent, 10)

	// 不给 surface_cell_id，也不给 entry_point/vuln_class —— 全部从意图补齐
	text := recordFactRaw(t, worker, map[string]any{
		"summary":    "拒绝了 /download 的路径穿越：参数被白名单归一",
		"evidence":   "file=../../etc/passwd → 200 + 'invalid filename'",
		"intent_id":  intents[0].ID,
		"verdict":    "rejected",
		"confidence": "observed",
	})
	if !strings.Contains(text, "fact recorded") {
		t.Fatalf("record_fact 失败: %s", text)
	}
	after, _ := es.ListSurfaceCells("", 10)
	if len(after) != 1 {
		t.Fatalf("不该新建第二个格子（同一格应被复用）, got %d", len(after))
	}
	if after[0].ID != cells[0].ID {
		t.Fatalf("应命中同一格 %d, got %d", cells[0].ID, after[0].ID)
	}
	if after[0].State != db.SurfaceStateNegative {
		t.Fatalf("state want negative, got %q", after[0].State)
	}
	cell, _ := db.ParseSurfaceCell(after[0])
	if cell.Tries != 2 {
		t.Fatalf("tries want 2（派单 1 + 回写 1）, got %d", cell.Tries)
	}
}

// TestSurfaceGapLifecycle 把 B1–B4 串起来验：派单 → 格子 testing 且不进 gaps_top；
// 意图没回写结论就进入终态 → 格子被回收进 gaps_top；结论回写 → negative 不再进。
func TestSurfaceGapLifecycle(t *testing.T) {
	_, es := openHypothesisStore(t)
	planner := NewToolSet(es, "planner")

	if text := addIntentRaw(t, planner, map[string]any{
		"summary":     "验证 /api/order 的 idor",
		"vuln_class":  "idor",
		"entry_point": "GET /api/order?id=",
		"verify_cmd":  "curl -s 'http://t/api/order?id=1002'",
		"falsify_if":  "返回 403 或只返回当前用户自己的订单",
	}); !strings.Contains(text, "intent created") {
		t.Fatalf("派意图失败: %s", text)
	}
	intents, _ := es.ListByKind(db.KindIntent, 10)
	cells, _ := es.ListSurfaceCells("", 10)
	cellID := cells[0].ID

	// 意图还活着（open）→ 这格正在验，不该出现在 gaps_top
	surf := planner.graphOverviewData()["surface"].(map[string]any)
	if gaps := surf["gaps_top"].([]Gap); len(gaps) != 0 {
		t.Fatalf("正在验的格子不该进 gaps_top: %+v", gaps)
	}

	// 意图进入终态但没回写结论 → 格子被晾住，必须回收进 gaps_top
	if err := es.SetIntentState(intents[0].ID, "exhausted"); err != nil {
		t.Fatal(err)
	}
	surf = planner.graphOverviewData()["surface"].(map[string]any)
	gaps := surf["gaps_top"].([]Gap)
	if len(gaps) != 1 || gaps[0].CellID != cellID {
		t.Fatalf("没回写结论的格子应被回收进 gaps_top: %+v", gaps)
	}
	if !strings.Contains(gaps[0].Why, "可回收") {
		t.Fatalf("why 应说明是被晾住可回收, got %q", gaps[0].Why)
	}

	// 回写 negative → 不再是缺口
	worker := NewToolSet(es, "worker-1")
	if text := recordFactRaw(t, worker, map[string]any{
		"summary": "否证了 /api/order 的 idor", "intent_id": intents[0].ID,
		"verdict": "rejected", "evidence": "id=1002 → 403",
	}); !strings.Contains(text, "fact recorded") {
		t.Fatalf("record_fact 失败: %s", text)
	}
	surf = planner.graphOverviewData()["surface"].(map[string]any)
	if gaps := surf["gaps_top"].([]Gap); len(gaps) != 0 {
		t.Fatalf("已否证的格子不该再进 gaps_top: %+v", gaps)
	}
	byState := surf["by_state"].(map[string]int)
	if byState[db.SurfaceStateNegative] != 1 {
		t.Fatalf("by_state 应记 1 个 negative: %+v", byState)
	}
	if byState[db.SurfaceStateTesting] != 0 {
		t.Fatalf("testing 应清零: %+v", byState)
	}
}
