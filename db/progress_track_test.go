package db

import (
	"testing"

	"github.com/Autumn-27/artex/internal/gate"
)

// 审核 P2-5：空转计数只按「不同意图」推进，同一意图一轮内写多条空 fact 不应触发熔断；
// 无攻击面身份的老意图整条不参与；有进展时清除计数与意图上的 no_progress 标记。
func TestProgressStreakCountsDistinctIntents(t *testing.T) {
	d, expID := openSurfaceTestDB(t)
	useGatePolicy(t, map[string]string{gate.SettingNoProgressTrip: "3"})
	const taskID = int64(999999) // exploration_progress.task_id 无外键，测试用占位 id
	key := ProgressKey(42, "GET /x?id=", "sqli")

	// 三个不同意图，同一结构键
	var intents []int64
	for i := 0; i < 3; i++ {
		id, err := d.Exploration(expID).AddIntent(map[string]any{
			"summary":     "test the same surface",
			"asset_ids":   []int64{42},
			"entry_point": "GET /x?id=",
			"vuln_class":  "sqli",
		}, 1, nil, "planner")
		if err != nil {
			t.Fatal(err)
		}
		intents = append(intents, id)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM exploration_progress WHERE task_id=$1`, taskID)
	})

	up, err := d.UpdateExplorationProgress(taskID, key, "sig1", intents[0], 3)
	if err != nil || up.Streak != 1 || up.Trip {
		t.Fatalf("first intent: %+v err=%v", up, err)
	}
	// 同一意图再报两条空 fact（不同摘要）——不能推进，更不能触发
	for _, sig := range []string{"sig2", "sig3"} {
		up, err = d.UpdateExplorationProgress(taskID, key, sig, intents[0], 3)
		if err != nil || up.Streak != 1 || up.Trip {
			t.Fatalf("same intent must not advance streak: %+v err=%v", up, err)
		}
	}
	up, _ = d.UpdateExplorationProgress(taskID, key, "sig4", intents[1], 3)
	if up.Streak != 2 || up.Trip {
		t.Fatalf("second intent: %+v", up)
	}
	up, _ = d.UpdateExplorationProgress(taskID, key, "sig5", intents[2], 3)
	if up.Streak != 3 || !up.Trip {
		t.Fatalf("third intent should trip: %+v", up)
	}
}

// 审核 P2-5：A → B → A 交错上报只涉及两条意图，不能因为"与上一条不同"就算 3 次。
func TestProgressStreakIgnoresInterleavedRepeat(t *testing.T) {
	d, expID := openSurfaceTestDB(t)
	useGatePolicy(t, map[string]string{gate.SettingNoProgressTrip: "3"})
	const taskID = int64(999997)
	key := ProgressKey(43, "POST /login", "sqli")
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM exploration_progress WHERE task_id=$1`, taskID)
		_, _ = d.Exec(`DELETE FROM exploration_progress_intent WHERE task_id=$1`, taskID)
	})

	var intents []int64
	for i := 0; i < 2; i++ {
		id, err := d.Exploration(expID).AddIntent(map[string]any{"summary": "same surface again"}, 1, nil, "planner")
		if err != nil {
			t.Fatal(err)
		}
		intents = append(intents, id)
	}

	if up, _ := d.UpdateExplorationProgress(taskID, key, "s1", intents[0], 3); up.Streak != 1 {
		t.Fatalf("A: %+v", up)
	}
	if up, _ := d.UpdateExplorationProgress(taskID, key, "s2", intents[1], 3); up.Streak != 2 {
		t.Fatalf("B: %+v", up)
	}
	// 回到 A：仍是 2 条不同意图，不得推进到 3
	up, err := d.UpdateExplorationProgress(taskID, key, "s3", intents[0], 3)
	if err != nil {
		t.Fatal(err)
	}
	if up.Streak != 2 || up.Trip {
		t.Fatalf("A→B→A 只涉及 2 条意图，不应熔断: %+v", up)
	}
}

// 老意图缺 asset/entry/vuln_class 时无法归键，TrackFactProgress 必须整条跳过。
func TestTrackFactProgressSkipsUnkeyedIntent(t *testing.T) {
	d, expID := openSurfaceTestDB(t)
	useGatePolicy(t, map[string]string{gate.SettingNoProgressTrip: "1"})
	ts := d.Exploration(expID)

	intentID, err := ts.AddIntent(map[string]any{"summary": "legacy intent without hypothesis card"}, 1, nil, "planner")
	if err != nil {
		t.Fatal(err)
	}
	factID, err := ts.AddNode(KindFact, map[string]any{"summary": "目录为空"}, 5, "confirmed", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	if ts.TrackFactProgress(999999, intentID, factID, map[string]any{"summary": "目录为空"}, 1) {
		t.Fatal("无攻击面身份的老意图不应参与熔断")
	}
	var n int
	_ = d.QueryRow(`SELECT count(*) FROM exploration_progress WHERE task_id=999999`).Scan(&n)
	if n != 0 {
		t.Fatalf("不应写入 progress 行，实际 %d", n)
	}
}

// 有进展时必须同时清掉 streak 与意图上的 no_progress 标记（审核 P2-5 后半段）。
func TestTrackFactProgressClearsMarkerOnProgress(t *testing.T) {
	d, expID := openSurfaceTestDB(t)
	useGatePolicy(t, map[string]string{gate.SettingNoProgressTrip: "1"})
	ts := d.Exploration(expID)
	const taskID = int64(999998)
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM exploration_progress WHERE task_id=$1`, taskID) })

	intentID, err := ts.AddIntent(map[string]any{
		"summary":     "probe surface",
		"asset_ids":   []int64{7},
		"entry_point": "GET /a",
		"vuln_class":  "sqli",
	}, 1, nil, "planner")
	if err != nil {
		t.Fatal(err)
	}
	factID, err := ts.AddNode(KindFact, map[string]any{"summary": "目录为空"}, 5, "confirmed", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !ts.TrackFactProgress(taskID, intentID, factID, map[string]any{"summary": "目录为空"}, 1) {
		t.Fatal("阈值为 1 时应触发")
	}
	var flagged bool
	if err := d.QueryRow(`SELECT COALESCE((payload->>'no_progress')::bool,false) FROM exploration_nodes WHERE id=$1`, intentID).Scan(&flagged); err != nil {
		t.Fatal(err)
	}
	if !flagged {
		t.Fatal("触发后意图应带 no_progress 标记")
	}

	fact2, err := ts.AddNode(KindFact, map[string]any{"summary": "拿到数据库回显，注入成立"}, 5, "confirmed", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	if ts.TrackFactProgress(taskID, intentID, fact2, map[string]any{"summary": "拿到数据库回显，注入成立"}, 1) {
		t.Fatal("有进展时不应触发")
	}
	if err := d.QueryRow(`SELECT COALESCE((payload->>'no_progress')::bool,false) FROM exploration_nodes WHERE id=$1`, intentID).Scan(&flagged); err != nil {
		t.Fatal(err)
	}
	if flagged {
		t.Fatal("有进展后应清除 no_progress 标记")
	}
	var n int
	_ = d.QueryRow(`SELECT count(*) FROM exploration_progress WHERE task_id=$1`, taskID).Scan(&n)
	if n != 0 {
		t.Fatal("有进展后应清除 streak 行")
	}
}
