package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
)

func TestXunjianSyncMirrorsWorkspaceIntoARTEX(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{ctx: ctx, m: m, engine: NewEngine(m)}
	task, err := m.CreateTask("xunjian sync test", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	modeKey := "task_xunjian_mode_" + task.ID
	if err := m.pg.SetBool(modeKey, true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		_, _ = m.pg.Exec("DELETE FROM settings WHERE key=$1", modeKey)
		_, _ = m.DeleteTask(task.ID, DeleteTaskOptions{DeleteAssets: true, DeleteFindings: true, DeleteFiles: true})
		_ = m.Close()
	})

	root := filepath.Join(m.dir, "tasks", task.ID)
	suffix := time.Now().UnixNano()
	domain := fmt.Sprintf("xjtest%d.com", suffix)
	apiHost := "api." + domain
	writeFile := func(rel, content string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o666); err != nil {
			t.Fatal(err)
		}
	}

	seedReg, _ := json.Marshal(map[string]any{"seeds": map[string]any{
		domain: map[string]any{"seed": domain, "value": domain, "seed_type": "domain", "generation": "G0", "recon_status": "pending", "approved": true},
	}})
	writeFile("seed_registry.json", string(seedReg))
	writeFile("recon/assets/ASSET_1000.json", `{"id":"S1000","value":"`+apiHost+`","asset_type":"domain","evidence":"dns","source":"scout-dns"}`)
	writeFile("recon/assets/ASSET_1001.json", `{"id":"S1001","value":"203.0.113.10","asset_type":"ip","evidence":"a record","source":"scout-dns"}`)
	writeFile("recon/assets/ASSET_1002.json", `{"id":"S1002","value":"https://`+apiHost+`/login","asset_url":"https://`+apiHost+`/login","asset_type":"api_endpoint","evidence":"curl 200","source":"scout-paths"}`)
	writeFile("recon/assets/ASSET_1003.json", `{"id":"S1003","value":"203.0.113.10:8443","asset_type":"port_service","evidence":"open","source":"scout-portscan"}`)
	writeFile("recon/assets/ASSET_1004.json", `{"id":"S1004","value":"nginx/1.25","asset_type":"framework","evidence":"server header","source":"scout-fingerprint"}`)
	writeFile("recon/assets/ASSET_1005.json", `{"id":"S1005","value":"admin:Admin@123","asset_type":"credential","evidence":"login response","source":"scout-leaks"}`)
	writeFile("AUTHORIZATION.md", "# AUTHORIZATION\n\n目标 "+domain+"\n")
	writeFile("reports/CRITICAL/r001-sqli-CRITICAL.md", "# r001 SQL 注入\n\nSQL 注入 完整报告正文 §0-§13\n")
	board, _ := json.Marshal(map[string]any{
		"findings": []any{map[string]any{
			"id": "F001", "title": "SQL 注入", "severity": "CRITICAL", "status": "verified",
			"target_url": "https://" + apiHost + "/login", "evidence": "sqlmap confirmed",
			"description": "login 参数注入", "discovered_by": "attacker-1", "type": "sqli",
		}},
		"attack_surface": []any{},
	})
	writeFile("findings_board.json", string(board))
	writeFile("findings/inbox/F999_DETAIL.md", "# 任意文件读取\n\n- title: 任意文件读取\n- severity: HIGH\n- status: unverified\n- target_url: https://"+apiHost+"/download\n- discovered_by: attacker-2\n- description: path traversal\n- evidence: ../../etc/passwd\n")

	if n := s.syncXunjianTask(task); n == 0 {
		t.Fatal("first sync imported 0 items")
	}
	if n := s.syncXunjianTask(task); n != 0 {
		t.Fatalf("second sync imported %d items, want 0 (idempotent)", n)
	}

	taskID, _ := strconv.ParseInt(task.ID, 10, 64)
	var fcount int
	if err := m.pg.QueryRow(`SELECT count(*) FROM findings WHERE task_id=$1`, taskID).Scan(&fcount); err != nil {
		t.Fatal(err)
	}
	if fcount != 2 {
		t.Fatalf("findings=%d, want 2", fcount)
	}
	// inbox-first finding with the same target as board F001 → alias (no duplicate row)
	writeFile("findings/inbox/F1798252100_DETAIL.md", "# 旧标题 SQLi\n\n- title: 旧标题 SQLi\n- severity: CRITICAL\n- target_url: https://"+apiHost+"/login\n- discovered_by: attacker-9\n")
	s.syncXunjianTask(task)
	if err := m.pg.QueryRow(`SELECT count(*) FROM findings WHERE task_id=$1`, taskID).Scan(&fcount); err != nil {
		t.Fatal(err)
	}
	if fcount != 2 {
		t.Fatalf("findings=%d after alias, want 2", fcount)
	}
	var report string
	if err := m.pg.QueryRow(`SELECT COALESCE(report,'') FROM findings WHERE task_id=$1 AND name=$2`, taskID, "SQL 注入").Scan(&report); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(report, "完整报告正文") {
		t.Fatalf("finding report not synced: %q", report)
	}
	var fstatus string
	if err := m.pg.QueryRow(`SELECT status FROM findings WHERE task_id=$1 AND name=$2`, taskID, "SQL 注入").Scan(&fstatus); err != nil {
		t.Fatal(err)
	}
	if fstatus != db.FindingConfirmed {
		t.Fatalf("finding status=%q, want %q (verified → confirmed)", fstatus, db.FindingConfirmed)
	}
	goals, err := task.Store.ListByKind(db.KindGoal, 10)
	if err != nil || len(goals) != 1 {
		t.Fatalf("goals=%d err=%v, want 1", len(goals), err)
	}
	cons, err := task.Store.ListConstraints()
	if err != nil || len(cons) != 6 {
		t.Fatalf("constraints=%d err=%v, want 6", len(cons), err)
	}
	intel, err := m.pg.ListIntelligence(context.Background(), db.IntelligenceFilter{TaskID: taskID, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if intel.Total != 2 {
		t.Fatalf("intelligence total=%d, want 2 (credential + framework lead)", intel.Total)
	}
	md := s.xunjianTaskReport(task)
	if !strings.Contains(md, "xunjian 正式报告") || !strings.Contains(md, "完整报告正文") {
		t.Fatalf("task report missing xunjian formal report: %q", md)
	}

	nodes, err := task.Store.Nodes(300)
	if err != nil {
		t.Fatal(err)
	}
	var intents, facts, findings int
	for _, n := range nodes {
		switch n.Kind {
		case db.KindIntent:
			intents++
		case db.KindFact:
			if n.State != db.StateOrigin {
				facts++
			}
		case db.KindFinding:
			findings++
		}
	}
	if intents != 1 {
		t.Fatalf("intents=%d, want 1", intents)
	}
	if findings != 2 {
		t.Fatalf("finding nodes=%d, want 2", findings)
	}
	if facts < 5 {
		t.Fatalf("fact nodes=%d, want >= 5 (seed + 4 mapped assets + framework)", facts)
	}

	edges, err := task.Store.Edges(500)
	if err != nil {
		t.Fatal(err)
	}
	var derived, yields int
	for _, e := range edges {
		switch e.Rel {
		case db.RelDerivedFrom:
			derived++
		case db.RelYields:
			yields++
		}
	}
	if derived == 0 || yields < 7 {
		t.Fatalf("edges derived_from=%d yields=%d, want derived>0 yields>=7", derived, yields)
	}

	g, err := m.Assets().BuildCoverageGraph(taskID, task.ExpID)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Nodes) == 0 {
		t.Fatal("coverage graph is empty after sync")
	}
	tested := 0
	for _, n := range g.Nodes {
		if n.Tested {
			tested++
		}
	}
	if tested == 0 {
		t.Fatal("coverage graph has no tested asset after sync")
	}

	if _, err := os.Stat(filepath.Join(root, "pipeline", ".artex_sync.json")); err != nil {
		t.Fatalf("sync ledger missing: %v", err)
	}
}

func TestXunjianSeedIntentState(t *testing.T) {
	cases := []struct {
		rec  xjSeedRec
		want string
	}{
		{xjSeedRec{ReconStatus: "pending"}, ""},
		{xjSeedRec{ReconStatus: "pending", DimsActive: true}, "running"},
		{xjSeedRec{ReconStatus: "done", DimsActive: true}, "done"},
	}
	for _, c := range cases {
		if got := xjSeedIntentState(c.rec); got != c.want {
			t.Fatalf("xjSeedIntentState(%+v)=%q, want %q", c.rec, got, c.want)
		}
	}
	// Dimension status parsing: in_progress / processing / done mark the seed active.
	dir := t.TempDir()
	raw := `{"seeds":{"a.example.com":{"value":"a.example.com","seed_type":"domain","recon_status":"pending","dimensions":{"dns":{"status":"in_progress"},"cert":{"status":"pending"}}},"b.example.com":{"value":"b.example.com","recon_status":"pending","dimensions":{"dns":{"status":"pending"}}}}}`
	if err := os.WriteFile(filepath.Join(dir, "seed_registry.json"), []byte(raw), 0o666); err != nil {
		t.Fatal(err)
	}
	recs := readXunjianSeedRegistry(dir)
	if len(recs) != 2 {
		t.Fatalf("seeds=%d, want 2", len(recs))
	}
	if !recs[0].DimsActive || recs[1].DimsActive {
		t.Fatalf("DimsActive flags=%v,%v want true,false", recs[0].DimsActive, recs[1].DimsActive)
	}
}

func TestXjIsReconConclusion(t *testing.T) {
	if !xjIsReconConclusion("nlv.gov.vn subdomain 维度侦察结论（subdomain）", "") {
		t.Fatal("title recon not detected")
	}
	if !xjIsReconConclusion("F1798251465807_DETAIL", "# F1798251465807_DETAIL — nlv.gov.vn DNS 维度侦察结论（dns）") {
		t.Fatal("body recon not detected")
	}
	if !xjIsReconConclusion("nlv.gov.vn ip-infra 维度：网段归属 + C段邻居暴露面", "") {
		t.Fatal("dimension title not detected")
	}
	if xjIsReconConclusion("opac.nlv.gov.vn:5530 portal-upload 未认证任意文件上传 + HTML-in-PNG 存储型 XSS", "## 摘要\n未认证上传") {
		t.Fatal("vuln finding misclassified as recon conclusion")
	}
}

func TestXjReportMentionsFid(t *testing.T) {
	if !xjReportMentionsFid("- **Finding ID**: F001\n", "F001") {
		t.Fatal("header match failed")
	}
	if !xjReportMentionsFid(`{"finding_id": "F002"}`, "F002") {
		t.Fatal("json match failed")
	}
	if !xjReportMentionsFid("finding_id: f003", "F003") {
		t.Fatal("kv match failed")
	}
	if xjReportMentionsFid("# r001 — some other vuln", "F001") {
		t.Fatal("unexpected match")
	}
}

func TestXunjianSyncSkipsForbiddenZone(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{ctx: ctx, m: m, engine: NewEngine(m)}
	task, err := m.CreateTask("xunjian sync redline", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	modeKey := "task_xunjian_mode_" + task.ID
	if err := m.pg.SetBool(modeKey, true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		_, _ = m.pg.Exec("DELETE FROM settings WHERE key=$1", modeKey)
		_, _ = m.DeleteTask(task.ID, DeleteTaskOptions{DeleteAssets: true, DeleteFindings: true, DeleteFiles: true})
		_ = m.Close()
	})
	root := filepath.Join(m.dir, "tasks", task.ID)
	writeFile := func(rel, content string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	writeFile("seed_registry.json", `{"seeds":{"example.cn":{"seed":"example.cn","value":"example.cn","seed_type":"domain","generation":"G0"}}}`)
	writeFile("recon/assets/ASSET_1.json", `{"id":"S1","value":"sub.example.cn","asset_type":"domain","evidence":"dns"}`)
	writeFile("recon/assets/ASSET_2.json", `{"id":"S2","value":"api.example.hk","asset_type":"domain","evidence":"dns"}`)
	writeFile("findings_board.json", `{"findings":[{"id":"F001","title":"CN 漏洞","severity":"HIGH","target_url":"https://sub.example.cn/x"}],"attack_surface":[]}`)

	s.syncXunjianTask(task)

	nodes, err := task.Store.Nodes(100)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range nodes {
		if strings.Contains(string(n.Payload), "example.cn") || strings.Contains(string(n.Payload), "example.hk") {
			t.Fatalf("forbidden-zone asset leaked into exploration graph: %s", string(n.Payload))
		}
	}
	var fcount int
	if err := m.pg.QueryRow(`SELECT count(*) FROM findings WHERE task_id=$1`, task.ID).Scan(&fcount); err != nil {
		t.Fatal(err)
	}
	if fcount != 0 {
		t.Fatalf("forbidden-zone finding synced: count=%d", fcount)
	}
}
