package server

// xunjian → ARTEX 数据同步桥。
//
// xunjian 的 scout/attacker 只往任务工作区写文件（recon/assets/ASSET_*.json、
// findings_board.json、findings/inbox/F*_DETAIL.md、seed_registry.json），而
// ARTEX 的资产覆盖图 / 探索链路 / 漏洞列表读的是 assets、task_scope、
// exploration_nodes/edges、findings 表。本文件把 xunjian 工作区产物镜像进
// ARTEX 的数据模型，使任务详情的「资产覆盖图」「探索链路」「漏洞」有数据：
//
//	seed_registry.json 的种子      → 探索 intent（挂在 origin fact 下）+ 种子资产
//	recon/assets/ASSET_*.json      → assets 表（按类型 upsert）+ task_scope +
//	                                  exploration fact 节点（anchored，覆盖图标记已测）
//	board.attack_surface           → 同上（兜底，ASSET 文件缺失时）
//	findings_board.json findings   → findings 表 + finding 节点（intent --yields--> finding）
//	findings/inbox/*_DETAIL.md     → 尚未收割进 board 的 finding 也直接入库
//
// 幂等性由 <workspace>/pipeline/.artex_sync.json 账本 + findings 表 (task_id,name)
// 查重双保险保证；重复扫描不会产生重复节点/资产/漏洞。

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Autumn-27/artex/db"
)

// xunjianSyncState is the idempotency ledger persisted at
// <task-workspace>/pipeline/.artex_sync.json.
type xunjianSyncState struct {
	Seeds       map[string]int64  `json:"seeds"`             // seed value → exploration intent node id
	Assets      map[string]int64  `json:"assets"`            // asset key → assets.id
	Facts       map[string]int64  `json:"facts"`             // asset key → exploration fact node id
	Findings    map[string]int64  `json:"findings"`          // xunjian finding id → findings.id
	Reports     map[string]string `json:"reports,omitempty"`    // xunjian finding id → report file stamp
	Statuses    map[string]string `json:"statuses,omitempty"`   // xunjian finding id → applied ARTEX triage status
	Severities  map[string]string `json:"severities,omitempty"` // xunjian finding id → applied ARTEX severity
	Evidence    map[string]int64  `json:"evidence,omitempty"`   // xunjian finding id → DETAIL body size already merged
	Targets     map[string]string `json:"targets,omitempty"`    // xunjian finding id → target URL (alias dedupe)
	Intel       map[string]int64  `json:"intel,omitempty"`      // asset key → task_intelligence.id
	GoalID      int64             `json:"goal_id,omitempty"`
	Constraints int               `json:"constraints,omitempty"`
	UpdatedAt   int64             `json:"updated_at,omitempty"`
}

var xunjianSyncLocks sync.Map // taskID → *sync.Mutex

func xunjianSyncLock(taskID string) *sync.Mutex {
	v, _ := xunjianSyncLocks.LoadOrStore(taskID, &sync.Mutex{})
	return v.(*sync.Mutex)
}

func loadXunjianSyncState(path string) *xunjianSyncState {
	st := &xunjianSyncState{}
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, st)
	}
	if st.Seeds == nil {
		st.Seeds = map[string]int64{}
	}
	if st.Assets == nil {
		st.Assets = map[string]int64{}
	}
	if st.Facts == nil {
		st.Facts = map[string]int64{}
	}
	if st.Findings == nil {
		st.Findings = map[string]int64{}
	}
	if st.Reports == nil {
		st.Reports = map[string]string{}
	}
	if st.Statuses == nil {
		st.Statuses = map[string]string{}
	}
	if st.Severities == nil {
		st.Severities = map[string]string{}
	}
	if st.Evidence == nil {
		st.Evidence = map[string]int64{}
	}
	if st.Targets == nil {
		st.Targets = map[string]string{}
	}
	if st.Intel == nil {
		st.Intel = map[string]int64{}
	}
	return st
}

// xjIsReconConclusion reports whether a xunjian "finding" is actually a scout's
// dimension recon summary (维度侦察结论 / 维度发现汇总 / "xxx 维度：…") rather
// than a vulnerability. Those are mirrored as exploration facts, not findings.
func xjIsReconConclusion(title, body string) bool {
	for _, s := range []string{title, body} {
		if s == "" {
			continue
		}
		for _, kw := range []string{"维度侦察结论", "维度发现汇总", "维度：", "维度:"} {
			if strings.Contains(s, kw) {
				return true
			}
		}
	}
	return false
}

// xjIsBoardFid reports whether fid is a board-assigned finding id (F001, F002…)
// as opposed to an inbox DETAIL file id (F1798252100, F20261226T022608…).
func xjIsBoardFid(fid string) bool {
	if len(fid) != 4 || fid[0] != 'F' {
		return false
	}
	for i := 1; i < 4; i++ {
		if fid[i] < '0' || fid[i] > '9' {
			return false
		}
	}
	return true
}

func saveXunjianSyncState(path string, st *xunjianSyncState) {
	st.UpdatedAt = time.Now().Unix()
	raw, err := json.MarshalIndent(st, "", " ")
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o666); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

// xunjianSyncLoop mirrors every xunjian task workspace into ARTEX periodically
// so the asset coverage graph / exploration chain / findings stay populated
// while xunjian scouts and attackers work.
func (s *Server) xunjianSyncLoop() {
	ticker := time.NewTicker(8 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			s.syncXunjianTasks()
		}
	}
}

func (s *Server) syncXunjianTasks() {
	if s == nil || s.m == nil {
		return
	}
	for _, t := range s.m.List() {
		if t == nil || !s.taskXunjianMode(t) {
			continue
		}
		if s.engine != nil && s.engine.IsDeleting(t.ID) {
			continue
		}
		s.syncXunjianTask(t)
	}
}

// syncXunjianTask mirrors one xunjian task workspace into ARTEX. Safe to call
// from any goroutine; serialized per task. Returns the number of new items
// imported.
func (s *Server) syncXunjianTask(t *Task) int {
	if s == nil || s.m == nil || t == nil || t.Store == nil {
		return 0
	}
	as := s.m.Assets()
	if as == nil {
		return 0
	}
	mu := xunjianSyncLock(t.ID)
	mu.Lock()
	defer mu.Unlock()

	root := filepath.Join(s.m.dir, "tasks", t.ID)
	if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
		return 0
	}
	statePath := filepath.Join(root, "pipeline", ".artex_sync.json")
	st := loadXunjianSyncState(statePath)
	taskID, _ := strconv.ParseInt(t.ID, 10, 64)
	origin, _ := t.Store.OriginFactID()
	imported := 0

	// ── 1) seed_registry.json → exploration intents + seed assets ───────
	seeds := readXunjianSeedRegistry(root)
	for _, sd := range seeds {
		value := strings.TrimSpace(sd.Value)
		if value == "" || xjHostForbiddenTLD(xjHostOf(value)) {
			continue
		}
		intentID := st.Seeds[value]
		if intentID == 0 {
			payload := map[string]any{
				"summary":      "xunjian 种子侦察: " + value,
				"xunjian_seed": value,
				"seed_type":    sd.SeedType,
				"generation":   sd.Generation,
			}
			id, err := t.Store.AddIntent(payload, 8, nil, "xunjian")
			if err != nil {
				log.Printf("[xunjian-sync %s] seed intent %s: %v", t.ID, value, err)
				continue
			}
			if origin > 0 {
				_ = t.Store.Link(origin, db.RelDerivedFrom, id)
			}
			intentID = id
			st.Seeds[value] = id
			imported++
		}
		// Mirror xunjian's seed recon progress onto the intent state so the
		// overview / broadcast board show the sweep as live and complete.
		if want := xjSeedIntentState(sd); want != "" {
			if n, err := t.Store.GetNode(intentID); err == nil && n != nil && n.State != want {
				_ = t.Store.SetNodeState(intentID, want)
				imported++
			}
		}
		seedType := sd.SeedType
		if seedType == "" {
			seedType = "domain"
		}
		canon := xjCanonAssetType(seedType, value, "")
		if canon != "domain" && canon != "ip" {
			canon = "domain"
			seedType = "domain"
		}
		key := xjAssetKey(canon, value, "")
		aid := st.Assets[key]
		if aid == 0 {
			var scopeType string
			aid, scopeType = xunjianUpsertAsset(as, taskID, seedType, value, "")
			if aid > 0 {
				st.Assets[key] = aid
				imported++
				xjAddAutoScope(as, taskID, scopeType, value, "")
			}
		}
		if aid > 0 {
			_ = t.Store.Anchor(intentID, aid)
			_ = as.SetTaskAssetSource(taskID, aid, "xunjian", truncateRunes("xunjian 种子: "+value, 200), &intentID)
			if st.Facts[key] == 0 {
				fid, err := t.Store.AddNode(db.KindFact, map[string]any{
					"summary":      "xunjian 种子资产: " + value,
					"asset_type":   seedType,
					"xunjian_seed": value,
					"asset_ids":    []int64{aid},
				}, 5, "confirmed", "xunjian", []int64{aid})
				if err == nil {
					_ = t.Store.Link(intentID, db.RelYields, fid)
					st.Facts[key] = fid
					imported++
				}
			}
		}
	}

	// ── 1b) goal + constraints（总览：目标管理 / 操作约束）───────────────
	imported += s.xunjianSyncGoalAndConstraints(t, root, st, seeds)

	// ── 2) recon/assets/ASSET_*.json + board.attack_surface → assets ────
	board := readXunjianBoard(root)
	recs := readXunjianAssets(root)
	for _, a := range board.AttackSurface {
		value := firstMapStr(a, "asset", "endpoint", "target", "asset_url")
		if value == "" {
			continue
		}
		typ := firstMapStr(a, "asset_type", "type", "kind")
		if typ == "" && (strings.HasPrefix(value, "/") || strings.HasPrefix(strings.ToLower(value), "http")) {
			typ = "api_endpoint"
		}
		recs = append(recs, xjAssetRec{
			Value:    value,
			AssetURL: firstMapStr(a, "asset_url"),
			AssetType: typ,
			Evidence: firstMapStr(a, "evidence", "note", "description"),
			Source:   firstMapStr(a, "source", "discovered_by"),
		})
	}
	for _, a := range recs {
		value := strings.TrimSpace(a.Value)
		if value == "" {
			continue
		}
		assetURL := strings.TrimSpace(a.AssetURL)
		canon := xjCanonAssetType(a.AssetType, value, assetURL)
		key := xjAssetKey(canon, value, assetURL)
		if st.Assets[key] > 0 || st.Facts[key] > 0 {
			continue
		}
		if xjHostForbiddenTLD(xjHostOf(value)) || xjHostForbiddenTLD(xjHostOf(assetURL)) {
			continue
		}
		intentID := xjMatchSeedIntent(value, seeds, st)
		if intentID == 0 {
			intentID = xjMatchSeedIntent(assetURL, seeds, st)
		}
		evidence := truncateRunes(strings.TrimSpace(a.Evidence), 2000)
		summary := fmt.Sprintf("xunjian 资产[%s]: %s", canon, truncateRunes(value, 160))
		if canon != "other" {
			if aid, scopeType := xunjianUpsertAsset(as, taskID, a.AssetType, value, assetURL); aid > 0 {
				st.Assets[key] = aid
				imported++
				if intentID > 0 {
					_ = t.Store.Anchor(intentID, aid)
				}
				xjAddAutoScope(as, taskID, scopeType, value, assetURL)
				var srcNode *int64
				if intentID > 0 {
					srcNode = &intentID
				}
				_ = as.SetTaskAssetSource(taskID, aid, "xunjian", truncateRunes("xunjian 侦察: "+value, 200), srcNode)
				payload := map[string]any{
					"summary":          summary,
					"asset_type":       a.AssetType,
					"xunjian_asset_id": a.ID,
					"source":           a.Source,
					"asset_ids":        []int64{aid},
				}
				if evidence != "" {
					payload["detail"] = evidence
				}
				if fid, err := t.Store.AddNode(db.KindFact, payload, 5, "confirmed", "xunjian", []int64{aid}); err == nil {
					if intentID > 0 {
						_ = t.Store.Link(intentID, db.RelYields, fid)
					}
					st.Facts[key] = fid
				}
				continue
			}
			// upsert 失败（如 URL 无法解析）→ 退化为仅 fact 节点
		}
		// 非资产类情报（credential/framework/email/...）→ fact 节点 + 任务情报
		payload := map[string]any{
			"summary":          summary,
			"asset_type":       a.AssetType,
			"source":           a.Source,
			"xunjian_asset_id": a.ID,
		}
		if evidence != "" {
			payload["detail"] = evidence
		}
		var factID int64
		if fid, err := t.Store.AddNode(db.KindFact, payload, 3, "confirmed", "xunjian", nil); err == nil {
			factID = fid
			if intentID > 0 {
				_ = t.Store.Link(intentID, db.RelYields, fid)
			}
			st.Facts[key] = fid
			imported++
		}
		// 任务情报（「任务情报」tab）：凭据 / 线索
		if kind := xjIntelKind(a.AssetType); kind != "" && st.Intel[key] == 0 && s.m.pg != nil && taskID > 0 {
			ev := strings.TrimSpace(a.Evidence)
			if ev == "" {
				ev = "xunjian 侦察发现: " + firstNonEmpty(a.Source, "xunjian")
			}
			content := xjTruncateBytes(value, 32000)
			item, err := s.m.pg.RecordIntelligence(context.Background(), taskID, factID, firstNonEmpty(a.Source, "xunjian"), db.IntelligenceInput{
				Kind:       kind,
				Title:      truncateRunes(fmt.Sprintf("xunjian %s: %s", firstNonEmpty(a.AssetType, kind), value), 180),
				Content:    content,
				Evidence:   truncateRunes(ev, 2000),
				Confidence: "observed",
			})
			if err != nil {
				log.Printf("[xunjian-sync %s] intelligence %s: %v", t.ID, value, err)
			} else if item != nil {
				st.Intel[key] = item.ID
				imported++
			}
		}
	}

	// ── 3) findings_board.json findings + inbox DETAIL → findings ───────
	imported += s.xunjianSyncFindings(t, root, taskID, st, seeds, board)

	// ── 4) reports/{SEV}/r{NNN}*.md → findings.report（漏洞详情全文）─────
	imported += s.xunjianSyncReports(t, root, st, board)

	if imported > 0 || st.UpdatedAt == 0 {
		saveXunjianSyncState(statePath, st)
	}
	return imported
}

// xjReportFile is one formal xunjian report under <workspace>/reports/.
type xjReportFile struct {
	path string
	rel  string
	ref  string // r001 (lowercase) parsed from the basename, "" when the file has no rNNN prefix
}

var xjReportRefRe = regexp.MustCompile(`(?i)^r(\d{3})`)

// listXunjianReports walks reports/**/*.md (formal rNNN reports, CEILING reports
// and other markdown deliverables), skipping the ledger/index files.
func listXunjianReports(root string) []xjReportFile {
	base := filepath.Join(root, "reports")
	var out []xjReportFile
	_ = filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d == nil || d.IsDir() {
			return nil
		}
		name := d.Name()
		lower := strings.ToLower(name)
		if !strings.HasSuffix(lower, ".md") || strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".") || lower == "index.md" || lower == "readme.md" {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rf := xjReportFile{path: p, rel: filepath.ToSlash(rel)}
		if m := xjReportRefRe.FindStringSubmatch(name); m != nil {
			rf.ref = "r" + m[1]
		}
		out = append(out, rf)
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].rel < out[j].rel })
	return out
}

// xunjianSyncReports mirrors xunjian's formal reports (reports/{SEV}/r{NNN}-*.md)
// into findings.report so the finding detail page shows the full xunjian report.
// Reports are matched to findings through r0XX_ref (board / inbox frontmatter) or,
// when the ref is missing, by the finding title appearing in the report text.
func (s *Server) xunjianSyncReports(t *Task, root string, st *xunjianSyncState, board *xjBoard) int {
	if s.m.pg == nil {
		return 0
	}
	type fmeta struct{ fid, ref, title, target string }
	var metas []fmeta
	seen := map[string]bool{}
	addMeta := func(fid, ref, title, target string) {
		fid = strings.TrimSpace(fid)
		if fid == "" || seen[fid] {
			return
		}
		seen[fid] = true
		metas = append(metas, fmeta{fid: fid, ref: strings.TrimSpace(ref), title: strings.TrimSpace(title), target: strings.TrimSpace(target)})
	}
	for _, f := range board.Findings {
		addMeta(mapStr(f["id"]), mapStr(f["r0XX_ref"]), mapStr(f["title"]), firstMapStr(f, "target_url", "target", "asset"))
	}
	for _, d := range readXunjianInboxDetails(root) {
		addMeta(d.fid, d.meta["r0XX_ref"], d.meta["title"], firstNonEmpty(d.meta["target_url"], d.meta["target"]))
	}
	if len(metas) == 0 {
		return 0
	}
	files := listXunjianReports(root)
	if len(files) == 0 {
		return 0
	}
	byRef := map[string]string{}
	for _, f := range files {
		if f.ref != "" {
			if _, ok := byRef[f.ref]; !ok {
				byRef[f.ref] = f.path
			}
		}
	}
	claimed := map[string]bool{}
	contents := map[string]string{}
	readFile := func(p string) (string, bool) {
		if c, ok := contents[p]; ok {
			return c, c != ""
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			contents[p] = ""
			return "", false
		}
		c := string(raw)
		contents[p] = c
		return c, true
	}
	// matchBy scans unclaimed report files for a substring predicate.
	matchBy := func(pred func(string) bool) string {
		for _, f := range files {
			if claimed[f.path] {
				continue
			}
			if c, ok := readFile(f.path); ok && pred(c) {
				return f.path
			}
		}
		return ""
	}
	// 匹配分三轮，避免「目标 URL 太泛」的 finding 抢走别人带 r0XX_ref 的报告：
	//   Pass 1: r0XX_ref / 报告头 Finding ID
	//   Pass 2: 标题出现在报告正文
	//   Pass 3: 目标 URL（仅限带路径的具体 URL）出现在报告正文
	assigned := map[string]string{}
	eligible := func(m fmeta) bool { return st.Findings[m.fid] > 0 }
	for _, m := range metas {
		if !eligible(m) {
			continue
		}
		path := ""
		if m.ref != "" {
			if mm := xjReportRefRe.FindStringSubmatch(m.ref); mm != nil {
				path = byRef["r"+mm[1]]
			}
		}
		if path == "" {
			path = matchBy(func(c string) bool { return xjReportMentionsFid(c, m.fid) })
		}
		if path != "" && !claimed[path] {
			claimed[path] = true
			assigned[m.fid] = path
		}
	}
	for _, m := range metas {
		if !eligible(m) || assigned[m.fid] != "" || len(m.title) < 8 {
			continue
		}
		if path := matchBy(func(c string) bool { return strings.Contains(c, m.title) }); path != "" {
			claimed[path] = true
			assigned[m.fid] = path
		}
	}
	for _, m := range metas {
		if !eligible(m) || assigned[m.fid] != "" || !xjSpecificTarget(m.target) {
			continue
		}
		if path := matchBy(func(c string) bool { return strings.Contains(c, m.target) }); path != "" {
			claimed[path] = true
			assigned[m.fid] = path
		}
	}
	imported := 0
	for _, m := range metas {
		findingID := st.Findings[m.fid]
		path := assigned[m.fid]
		if findingID <= 0 || path == "" {
			continue
		}
		fi, err := os.Stat(path)
		if err != nil {
			continue
		}
		stamp := fmt.Sprintf("%d:%d", fi.Size(), fi.ModTime().UnixNano())
		if st.Reports[m.fid] == stamp {
			continue
		}
		raw, ok := readFile(path)
		if !ok {
			continue
		}
		text := strings.TrimSpace(raw)
		if text == "" {
			continue
		}
		if _, err := s.m.pg.SetFindingReport(findingID, text); err != nil {
			log.Printf("[xunjian-sync %s] finding %s report: %v", t.ID, m.fid, err)
			continue
		}
		st.Reports[m.fid] = stamp
		imported++
	}
	return imported
}

// xjSpecificTarget reports whether target is a path-specific URL (not just
// scheme://host/), so matching a report by target URL is meaningful.
func xjSpecificTarget(target string) bool {
	target = strings.TrimSpace(target)
	if len(target) < 10 || !strings.Contains(target, "://") {
		return false
	}
	u, err := url.Parse(target)
	if err != nil {
		return false
	}
	p := strings.TrimSpace(u.Path)
	return (len(p) > 1 && p != "/") || u.RawQuery != ""
}

// xjReportMentionsFid reports whether a xunjian report header references the
// finding id (e.g. "- **Finding ID**: F001", "finding_id: F001").
func xjReportMentionsFid(content, fid string) bool {
	low := strings.ToLower(content)
	f := strings.ToLower(strings.TrimSpace(fid))
	if f == "" {
		return false
	}
	for _, pat := range []string{
		"finding id**: " + f,
		"finding id: " + f,
		"finding_id\": \"" + f,
		"finding_id: " + f,
		"finding_id=" + f,
		"finding " + f + " ",
		"finding " + f + "\n",
	} {
		if strings.Contains(low, pat) {
			return true
		}
	}
	return false
}

func (s *Server) xunjianSyncFindings(t *Task, root string, taskID int64, st *xunjianSyncState, seeds []xjSeedRec, board *xjBoard) int {
	imported := 0
	entries := make([]map[string]any, 0, len(board.Findings))
	seenFids := map[string]bool{}
	for _, f := range board.Findings {
		entries = append(entries, f)
		if fid := strings.TrimSpace(mapStr(f["id"])); fid != "" {
			seenFids[fid] = true
		}
	}
	// 尚未被 daemon 收割进 board 的 inbox DETAIL 也直接入库
	for _, d := range readXunjianInboxDetails(root) {
		if seenFids[d.fid] {
			continue
		}
		entries = append(entries, map[string]any{
			"id":            d.fid,
			"title":         d.meta["title"],
			"severity":      d.meta["severity"],
			"status":        d.meta["status"],
			"target_url":    firstNonEmpty(d.meta["target_url"], d.meta["target"]),
			"evidence":      d.meta["evidence"],
			"description":   d.meta["description"],
			"impact":        d.meta["impact"],
			"discovered_by": d.meta["discovered_by"],
			"type":          d.meta["type"],
			"cwe":           d.meta["cwe"],
			"r0XX_ref":      d.meta["r0XX_ref"],
		})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for _, f := range entries {
		fid := strings.TrimSpace(mapStr(f["id"]))
		if fid == "" {
			continue
		}
		title := strings.TrimSpace(mapStr(f["title"]))
		if title == "" {
			continue
		}
		target := strings.TrimSpace(firstMapStr(f, "target_url", "target", "asset"))
		body := readXunjianDetailBody(root, fid)
		if xjIsReconConclusion(title, body) {
			// scout 的「维度侦察结论/维度发现汇总」不是漏洞：记为 fact 节点（探索链路可见），
			// 不进 ARTEX「发现」/漏洞列表。
			key := "recon|" + fid
			if st.Facts[key] == 0 {
				payload := map[string]any{
					"summary":            "xunjian 侦察结论: " + truncateRunes(title, 160),
					"xunjian_finding_id": fid,
					"detail":             truncateRunes(strings.TrimSpace(body), 2000),
				}
				if nid, err := t.Store.AddNode(db.KindFact, payload, 3, "confirmed", "xunjian", nil); err == nil {
					if intentID := xjMatchSeedIntent(target, seeds, st); intentID > 0 {
						_ = t.Store.Link(intentID, db.RelYields, nid)
					}
					st.Facts[key] = nid
					imported++
				}
			}
			continue
		}
		findingID := st.Findings[fid]
		aliased := false
		if findingID == 0 {
			// 双保险：同名 finding 已在本任务入库则只补账本
			if s.m.pg != nil {
				var existing int64
				if err := s.m.pg.QueryRowContext(ctx, `SELECT id FROM findings WHERE task_id=$1 AND name=$2 ORDER BY id LIMIT 1`, taskID, title).Scan(&existing); err == nil && existing > 0 {
					findingID = existing
					st.Findings[fid] = existing
				}
			}
		}
		if findingID == 0 && target != "" {
			// 同一目标 URL 的「inbox 先入库 finding」与「board 收割 finding」合并：
			// attacker 重写 DETAIL（标题变化）后 daemon 收割成 F00x，按 target 识别为同一条。
			for fid2, id2 := range st.Findings {
				if id2 <= 0 || fid2 == fid || st.Targets[fid2] != target {
					continue
				}
				if xjIsBoardFid(fid) == xjIsBoardFid(fid2) {
					continue // 两条都是 board finding 或都是 inbox finding：不合并
				}
				findingID = id2
				st.Findings[fid] = id2
				aliased = true
				break
			}
		}
		if findingID == 0 {
			if xjHostForbiddenTLD(xjHostOf(target)) {
				continue
			}
			sev := xjNormalizeSeverity(mapStr(f["severity"]))
			vulnclass := strings.TrimSpace(firstMapStr(f, "type", "cwe", "vulnclass"))
			if vulnclass == "" {
				vulnclass = "xunjian"
			}
			summary := strings.TrimSpace(mapStr(f["description"]))
			if summary == "" {
				summary = title
			}
			if target != "" && !strings.Contains(summary, target) {
				summary = summary + "（目标: " + target + "）"
			}
			evidence := strings.TrimSpace(mapStr(f["evidence"]))
			if imp := strings.TrimSpace(mapStr(f["impact"])); imp != "" {
				evidence += "\n影响: " + imp
			}
			if ref := strings.TrimSpace(mapStr(f["r0XX_ref"])); ref != "" {
				evidence += "\n报告: " + ref
			}
			if stt := strings.TrimSpace(mapStr(f["status"])); stt != "" {
				evidence += "\nxunjian 状态: " + stt
			}
			evidence = "xunjian finding " + fid + "\n" + evidence
			if body != "" {
				evidence += "\n\n" + body
			}
			evidence = truncateRunes(evidence, 32000)
			worker := strings.TrimSpace(mapStr(f["discovered_by"]))
			if worker == "" {
				worker = "xunjian"
			}
			assetIDs := xjMatchAssetIDs(target, st)
			intentID := xjMatchSeedIntent(target, seeds, st)
			rec, err := t.Store.RecordFinding(ctx, db.RecordFindingInput{
				TaskID: taskID, ExplorationID: t.ExpID, IntentID: intentID,
				VulnClass: vulnclass, Name: title, Severity: sev,
				Summary: summary, Evidence: evidence, Worker: worker, AssetIDs: assetIDs,
			})
			if err != nil {
				log.Printf("[xunjian-sync %s] finding %s: %v", t.ID, fid, err)
				continue
			}
			findingID = rec.FindingID
			st.Findings[fid] = rec.FindingID
			imported++
		}
		if target != "" && st.Targets[fid] == "" {
			st.Targets[fid] = target
		}
		if aliased && xjIsBoardFid(fid) && s.m.pg != nil {
			// 别名合并到 board 的正式条目：用 board 的最新标题/摘要刷新
			_, _ = s.m.pg.SetFindingName(findingID, title)
			summary := strings.TrimSpace(mapStr(f["description"]))
			if summary == "" {
				summary = title
			}
			if target != "" && !strings.Contains(summary, target) {
				summary = summary + "（目标: " + target + "）"
			}
			_, _ = s.m.pg.SetFindingSummary(findingID, summary)
		}
		// xunjian 状态（verified/exploited/ceiling/unverified）→ ARTEX 处置状态
		if want := xjFindingStatus(mapStr(f["status"])); want != "" && st.Statuses[fid] != want && s.m.pg != nil {
			if _, err := s.m.pg.SetFindingStatus(findingID, want); err == nil {
				st.Statuses[fid] = want
				imported++
			}
		}
		// 严重度以 board 为准（inbox 先入库时可能没有 severity 元数据，board 收割后回填）
		if rawSev := strings.TrimSpace(mapStr(f["severity"])); rawSev != "" && s.m.pg != nil {
			sev := xjNormalizeSeverity(rawSev)
			if st.Severities[fid] != sev {
				if _, err := s.m.pg.SetFindingSeverity(findingID, sev); err == nil {
					st.Severities[fid] = sev
					imported++
				}
			}
		}
		// DETAIL 正文可能晚于 finding 落盘（board 先写、inbox 后补）→ 回填到 evidence
		if body != "" && s.m.pg != nil {
			if st.Evidence[fid] != int64(len(body)) {
				var cur string
				if err := s.m.pg.QueryRowContext(ctx, `SELECT COALESCE(evidence,'') FROM findings WHERE id=$1`, findingID).Scan(&cur); err == nil {
					merged := strings.TrimSpace(cur)
					if !strings.Contains(merged, strings.TrimSpace(body)) {
						merged = truncateRunes(merged+"\n\n"+body, 32000)
						if _, err := s.m.pg.SetFindingEvidence(findingID, merged); err == nil {
							imported++
						}
					}
					st.Evidence[fid] = int64(len(body))
				}
			}
		}
	}
	return imported
}

// xjFindingStatus maps a xunjian finding status to ARTEX's triage status.
func xjFindingStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "verified", "exploited", "ceiling":
		return db.FindingConfirmed
	case "unverified":
		return db.FindingPending
	}
	return ""
}

// xjIntelKind maps a xunjian non-asset asset_type to ARTEX's task_intelligence
// kind ("credential" | "lead"); "" means the type is not mirrored.
func xjIntelKind(typ string) string {
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "credential", "creds", "password", "secret", "token", "apikey", "api_key":
		return "credential"
	case "framework", "sdk", "developer_org", "email", "certificate", "cert", "cloud_bucket", "cloud", "bucket", "lead":
		return "lead"
	}
	return ""
}

// xunjianSyncGoalAndConstraints mirrors the xunjian sweep into the overview's
// goal list and operation constraints: one goal node per task (met once the
// team-lead writes HUNT-REPORT.md) and the authorization red lines from
// AUTHORIZATION.md as task_constraints.
func (s *Server) xunjianSyncGoalAndConstraints(t *Task, root string, st *xunjianSyncState, seeds []xjSeedRec) int {
	imported := 0
	goalID := st.GoalID
	if goalID == 0 {
		if goals, err := t.Store.ListByKind(db.KindGoal, 10); err == nil && len(goals) > 0 {
			goalID = goals[0].ID
		}
	}
	var names []string
	for _, sd := range seeds {
		if v := strings.TrimSpace(sd.Value); v != "" && !xjHostForbiddenTLD(xjHostOf(v)) {
			names = append(names, v)
		}
	}
	if goalID == 0 && len(names) > 0 {
		text := "完成 xunjian 全维度巡查: " + strings.Join(names, ", ")
		if id, err := t.Store.AddGoal(map[string]any{"text": text}, "xunjian"); err == nil {
			goalID = id
			st.GoalID = id
			imported++
			if origin, _ := t.Store.OriginFactID(); origin > 0 {
				_ = t.Store.Link(origin, db.RelSpawns, id)
			}
		}
	}
	if goalID > 0 {
		if raw, err := os.ReadFile(filepath.Join(root, "HUNT-REPORT.md")); err == nil && strings.TrimSpace(string(raw)) != "" {
			if n, err := t.Store.GetNode(goalID); err == nil && n != nil && n.State != "met" {
				_ = t.Store.SetNodeState(goalID, "met")
				imported++
			}
		}
	}
	if st.Constraints == 0 && len(names) > 0 {
		if _, err := os.Stat(filepath.Join(root, "AUTHORIZATION.md")); err == nil {
			cons := []struct{ kind, text string }{
				{"allow", "目标 " + strings.Join(names, ", ") + " 及其关联资产（子域/同组织/同基础设施）"},
				{"deny", "中国大陆/香港/澳门资产零接触（域名后缀 .cn/.hk/.mo / IP 归属 / WHOIS / 云厂商任一命中即禁）"},
				{"deny", "本机环境（127.0.0.1/localhost/本机 Docker）不测"},
				{"deny", "凭据只读验证，不改密码/key/token/MFA"},
				{"deny", "禁止 DDOS/CC，任何 FUZZ 不得对系统造成压力"},
				{"deny", "禁止直写 findings_board.json（只经 bin/board_add.py）"},
			}
			n := 0
			for _, c := range cons {
				if _, err := t.Store.AddConstraint(c.kind, c.text, "xunjian"); err == nil {
					n++
				}
			}
			if n > 0 {
				st.Constraints = n
				imported += n
			}
		}
	} else if st.Constraints > 0 && len(names) > 0 {
		// 种子晚于授权书落盘时，把泛化的 allow 约束补上具体目标。
		if cons, err := t.Store.ListConstraints(); err == nil {
			for _, c := range cons {
				if c.Kind == "allow" && c.Origin == "xunjian" && strings.HasPrefix(c.Text, "目标及其关联资产") {
					_ = t.Store.UpdateConstraint(c.ID, "allow", "目标 "+strings.Join(names, ", ")+" 及其关联资产（子域/同组织/同基础设施）")
				}
			}
		}
	}
	return imported
}

// xunjianTaskReport builds the 报告 tab content for a xunjian task: the
// team-lead's HUNT-REPORT.md when it exists, otherwise an ARTEX summary of the
// synced findings followed by the full formal reports (reports/**/r*.md).
func (s *Server) xunjianTaskReport(t *Task) string {
	root := filepath.Join(s.m.dir, "tasks", t.ID)
	if raw, err := os.ReadFile(filepath.Join(root, "HUNT-REPORT.md")); err == nil && strings.TrimSpace(string(raw)) != "" {
		return string(raw)
	}
	findings, _ := t.Store.ListByKind(db.KindFinding, 1000)
	type fv struct{ name, sev, summary, vulnclass string }
	var fs []fv
	bySev := map[string]int{}
	for _, n := range findings {
		var p struct {
			VulnClass string `json:"vulnclass"`
			Name      string `json:"name"`
			Severity  string `json:"severity"`
			Summary   string `json:"summary"`
		}
		_ = json.Unmarshal(n.Payload, &p)
		sev := strings.ToLower(strings.TrimSpace(p.Severity))
		bySev[sev]++
		fs = append(fs, fv{name: p.Name, sev: sev, summary: p.Summary, vulnclass: p.VulnClass})
	}
	rank := map[string]int{"critical": 4, "high": 3, "medium": 2, "low": 1}
	sort.SliceStable(fs, func(i, j int) bool { return rank[fs[i].sev] > rank[fs[j].sev] })
	title := t.Description
	if strings.TrimSpace(t.Name) != "" {
		title = t.Name
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# 渗透测试报告 — %s\n\n", title)
	fmt.Fprintf(&b, "- **任务目标**：%s\n", t.Goal)
	fmt.Fprintf(&b, "- **生成时间**：%s\n\n", time.Now().Format("2006-01-02 15:04:05"))
	fmt.Fprintf(&b, "## 摘要\n\n- 确认发现：**%d** 个\n", len(fs))
	fmt.Fprintf(&b, "- 严重度：CRITICAL %d / HIGH %d / MEDIUM %d / LOW %d\n\n", bySev["critical"], bySev["high"], bySev["medium"], bySev["low"])
	if len(fs) > 0 {
		b.WriteString("## 发现\n\n")
		for i, f := range fs {
			name := f.name
			if name == "" {
				name = f.vulnclass
			}
			if name == "" {
				name = "未分类"
			}
			fmt.Fprintf(&b, "### %d. [%s] %s\n\n", i+1, strings.ToUpper(f.sev), name)
			if f.summary != "" {
				fmt.Fprintf(&b, "%s\n\n", f.summary)
			}
		}
	}
	reports := listXunjianReports(root)
	if len(reports) > 0 {
		b.WriteString("## xunjian 正式报告\n\n")
		total := 0
		for _, rf := range reports {
			raw, err := os.ReadFile(rf.path)
			if err != nil {
				continue
			}
			text := strings.TrimSpace(string(raw))
			if text == "" {
				continue
			}
			if total > 0 && total+len(text) > 400_000 {
				break
			}
			total += len(text)
			fmt.Fprintf(&b, "---\n\n<!-- %s -->\n\n%s\n\n", rf.rel, text)
		}
	}
	return b.String()
}

// ── workspace readers ────────────────────────────────────────────────────

type xjSeedRec struct {
	Value       string
	SeedType    string
	Generation  string
	ReconStatus string
	Approved    bool
	DimsActive  bool // any of the 55 dimensions is processing/done
}

// xjSeedIntentState maps xunjian's seed recon progress to an ARTEX intent state.
func xjSeedIntentState(sd xjSeedRec) string {
	if strings.EqualFold(sd.ReconStatus, "done") {
		return "done"
	}
	if sd.DimsActive {
		return "running"
	}
	return ""
}

func readXunjianSeedRegistry(root string) []xjSeedRec {
	raw, err := os.ReadFile(filepath.Join(root, "seed_registry.json"))
	if err != nil {
		return nil
	}
	var doc struct {
		Seeds map[string]struct {
			Seed        string `json:"seed"`
			Value       string `json:"value"`
			SeedType    string `json:"seed_type"`
			Generation  string `json:"generation"`
			ReconStatus string `json:"recon_status"`
			Approved    bool   `json:"approved"`
			Dimensions  map[string]struct {
				Status string `json:"status"`
			} `json:"dimensions"`
		} `json:"seeds"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil
	}
	out := make([]xjSeedRec, 0, len(doc.Seeds))
	for k, v := range doc.Seeds {
		val := strings.TrimSpace(v.Value)
		if val == "" {
			val = strings.TrimSpace(v.Seed)
		}
		if val == "" {
			val = strings.TrimSpace(k)
		}
		if val == "" {
			continue
		}
		typ := strings.TrimSpace(v.SeedType)
		if typ == "" {
			typ = "domain"
		}
		dimsActive := false
		for _, d := range v.Dimensions {
			if d.Status == "in_progress" || d.Status == "processing" || d.Status == "done" {
				dimsActive = true
				break
			}
		}
		out = append(out, xjSeedRec{Value: val, SeedType: typ, Generation: v.Generation, ReconStatus: v.ReconStatus, Approved: v.Approved, DimsActive: dimsActive})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Value < out[j].Value })
	return out
}

type xjAssetRec struct {
	ID           string `json:"id"`
	Value        string `json:"value"`
	AssetURL     string `json:"asset_url"`
	AssetType    string `json:"asset_type"`
	Evidence     string `json:"evidence"`
	Source       string `json:"source"`
	DiscoveredAt string `json:"discovered_at"`
}

type xjBoard struct {
	Findings      []map[string]any `json:"findings"`
	AttackSurface []map[string]any `json:"attack_surface"`
}

func readXunjianBoard(root string) *xjBoard {
	b := &xjBoard{}
	raw, err := os.ReadFile(filepath.Join(root, "findings_board.json"))
	if err != nil {
		return b
	}
	if err := json.Unmarshal(raw, b); err != nil {
		return &xjBoard{}
	}
	return b
}

func readXunjianAssets(root string) []xjAssetRec {
	base := filepath.Join(root, "recon", "assets")
	var paths []string
	_ = filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d == nil || d.IsDir() {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, "ASSET_") && strings.HasSuffix(name, ".json") {
			paths = append(paths, p)
		}
		return nil
	})
	sort.Strings(paths)
	var out []xjAssetRec
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		trimmed := strings.TrimSpace(string(raw))
		if strings.HasPrefix(trimmed, "[") {
			var arr []xjAssetRec
			if err := json.Unmarshal(raw, &arr); err == nil {
				for _, a := range arr {
					if strings.TrimSpace(a.Value) != "" {
						out = append(out, a)
					}
				}
			}
			continue
		}
		var a xjAssetRec
		if err := json.Unmarshal(raw, &a); err != nil || strings.TrimSpace(a.Value) == "" {
			continue
		}
		out = append(out, a)
	}
	return out
}

type xjInboxDetail struct {
	fid  string
	name string
	meta map[string]string
}

func readXunjianInboxDetails(root string) []xjInboxDetail {
	dir := filepath.Join(root, "findings", "inbox")
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []xjInboxDetail
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, "F") {
			continue
		}
		base := strings.TrimSuffix(name, ".harvested")
		base = strings.TrimSuffix(base, ".md")
		if !strings.HasSuffix(base, "_DETAIL") {
			continue
		}
		fid := strings.TrimSuffix(base, "_DETAIL")
		if fid == "" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		out = append(out, xjInboxDetail{fid: fid, name: name, meta: parseXunjianDetailMeta(string(raw))})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].fid < out[j].fid })
	return out
}

func readXunjianDetailBody(root, fid string) string {
	cands := []string{
		filepath.Join(root, "findings", fid+"_DETAIL.md"),
		filepath.Join(root, "findings", "inbox", fid+"_DETAIL.md"),
		filepath.Join(root, "findings", "inbox", fid+"_DETAIL.md.harvested"),
	}
	for _, p := range cands {
		if raw, err := os.ReadFile(p); err == nil {
			return string(raw)
		}
	}
	return ""
}

// parseXunjianDetailMeta parses the `- key: value` metadata block / `# title`
// line / YAML fenced frontmatter that xunjian attackers write into
// findings/inbox/F*_DETAIL.md (same contract as queue_daemon._parse_frontmatter).
func parseXunjianDetailMeta(raw string) map[string]string {
	meta := map[string]string{}
	lines := strings.Split(raw, "\n")
	for i, l := range lines {
		if i >= 10 {
			break
		}
		s := strings.TrimSpace(l)
		if strings.HasPrefix(s, "# ") {
			t := strings.TrimSpace(strings.TrimPrefix(s, "# "))
			if idx := strings.Index(t, "—"); idx > 0 {
				t = strings.TrimSpace(t[:idx])
			}
			if t != "" {
				meta["title"] = t
			}
			break
		}
	}
	setIf := func(k, v string) {
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(strings.Trim(v, "\"'"))
		if k != "" && v != "" {
			if _, ok := meta[k]; !ok {
				meta[k] = v
			}
		}
	}
	for _, l := range lines {
		if strings.HasPrefix(l, "- ") {
			kv := strings.TrimPrefix(l, "- ")
			if i := strings.Index(kv, ":"); i > 0 {
				setIf(kv[:i], kv[i+1:])
			}
		}
	}
	inFM := false
	for i, l := range lines {
		s := strings.TrimSpace(l)
		if i == 0 && s == "---" {
			inFM = true
			continue
		}
		if !inFM {
			continue
		}
		if s == "---" || s == "..." {
			break
		}
		s = strings.Trim(s, "*")
		if j := strings.Index(s, ":"); j > 0 {
			setIf(s[:j], s[j+1:])
		}
	}
	return meta
}

// ── asset mapping helpers ────────────────────────────────────────────────

func xjCanonAssetType(typ, value, assetURL string) string {
	t := strings.ToLower(strings.TrimSpace(typ))
	v := strings.TrimSpace(value)
	switch t {
	case "domain", "subdomain", "host":
		return "domain"
	case "ip", "ipv4", "ipv6":
		return "ip"
	case "port_service", "port", "service", "portservice":
		return "port_service"
	case "api_endpoint", "endpoint", "url", "web_endpoint":
		return "api_endpoint"
	case "cloud_bucket", "bucket", "cloud":
		return "cloud_bucket"
	case "framework", "credential", "email", "certificate", "sdk", "developer_org":
		return "other"
	}
	if net.ParseIP(strings.Trim(v, "[]")) != nil {
		return "ip"
	}
	if strings.HasPrefix(strings.ToLower(v), "http://") || strings.HasPrefix(strings.ToLower(v), "https://") {
		return "api_endpoint"
	}
	if strings.HasPrefix(v, "/") {
		return "api_endpoint"
	}
	if host, port := xjSplitHostPort(v); port > 0 && host != "" {
		return "port_service"
	}
	if xjLooksLikeDomain(v) {
		return "domain"
	}
	return "other"
}

func xjAssetKey(canon, value, assetURL string) string {
	if canon == "api_endpoint" {
		u := strings.TrimSpace(assetURL)
		if u == "" {
			u = strings.TrimSpace(value)
		}
		return "url|" + strings.TrimSuffix(strings.ToLower(u), "/")
	}
	return canon + "|" + strings.TrimSuffix(strings.ToLower(strings.TrimSpace(value)), "/")
}

func xjLooksLikeDomain(v string) bool {
	v = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(v)), ".")
	if v == "" || len(v) > 253 || strings.ContainsAny(v, "/ :@?#") {
		return false
	}
	labels := strings.Split(v, ".")
	if len(labels) < 2 {
		return false
	}
	for _, l := range labels {
		if l == "" || len(l) > 63 || strings.HasPrefix(l, "-") || strings.HasSuffix(l, "-") {
			return false
		}
		for _, c := range l {
			if !(c >= 'a' && c <= 'z') && !(c >= '0' && c <= '9') && c != '-' && c != '_' {
				return false
			}
		}
	}
	return true
}

func xjSplitHostPort(v string) (host string, port int) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", 0
	}
	if strings.Contains(v, "://") {
		u, err := url.Parse(v)
		if err != nil {
			return "", 0
		}
		p := u.Port()
		if p == "" {
			return u.Hostname(), 0
		}
		n, _ := strconv.Atoi(p)
		return u.Hostname(), n
	}
	if h, p, err := net.SplitHostPort(v); err == nil {
		n, _ := strconv.Atoi(p)
		return h, n
	}
	// "1.2.3.4:443/tcp" / "host:8443/udp" → strip the protocol suffix first.
	if i := strings.Index(v, "/"); i > 0 {
		v = v[:i]
	}
	if i := strings.LastIndex(v, ":"); i > 0 {
		if n, err := strconv.Atoi(v[i+1:]); err == nil {
			return v[:i], n
		}
	}
	return v, 0
}

// xjTruncateBytes cuts s to at most max bytes without splitting a UTF-8 rune.
func xjTruncateBytes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func xjHostOf(target string) string {
	h := strings.TrimSpace(target)
	if h == "" || strings.HasPrefix(h, "/") {
		return ""
	}
	if strings.Contains(h, "://") {
		u, err := url.Parse(h)
		if err != nil || u.Hostname() == "" {
			return ""
		}
		return strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	}
	if i := strings.IndexAny(h, "/?#"); i > 0 {
		h = h[:i]
	}
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(h)), ".")
}

func xjHostForbiddenTLD(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if host == "" || net.ParseIP(strings.Trim(host, "[]")) != nil {
		return false
	}
	for _, tld := range xjForbiddenTLDs {
		if host == tld || strings.HasSuffix(host, "."+tld) {
			return true
		}
	}
	return false
}

var xjPortServiceNames = map[int]string{
	21: "ftp", 22: "ssh", 23: "telnet", 25: "smtp", 53: "dns", 80: "http", 110: "pop3",
	143: "imap", 443: "https", 445: "smb", 993: "imaps", 995: "pop3s", 1433: "mssql",
	1521: "oracle", 2049: "nfs", 2375: "docker", 3306: "mysql", 3389: "rdp",
	5432: "postgres", 5900: "vnc", 6379: "redis", 8080: "http", 8443: "https",
	9200: "elasticsearch", 11211: "memcached", 27017: "mongodb",
}

func xjServiceNameForPort(port int) string {
	if s, ok := xjPortServiceNames[port]; ok {
		return s
	}
	return "tcp"
}

// xunjianUpsertAsset maps one xunjian asset into ARTEX's asset store and returns
// the asset id plus the task_scope classification to register.
func xunjianUpsertAsset(as *db.AssetStore, taskID int64, typ, value, assetURL string) (int64, string) {
	value = strings.TrimSpace(value)
	assetURL = strings.TrimSpace(assetURL)
	switch xjCanonAssetType(typ, value, assetURL) {
	case "domain":
		host := strings.TrimSuffix(strings.ToLower(value), ".")
		if host == "" || net.ParseIP(host) != nil || strings.ContainsAny(host, "/ :@?#") {
			return 0, ""
		}
		if _, isApex := db.RootDomain(host); isApex {
			if id, err := as.UpsertRootDomain(db.UpsertRootDomainReq{Domain: host, TaskID: taskID}); err == nil {
				return id, "root_domain"
			}
		} else {
			if id, err := as.UpsertSubdomain(db.UpsertSubdomainReq{Domain: host, TaskID: taskID}); err == nil {
				return id, "subdomain"
			}
		}
	case "ip":
		ip := strings.Trim(strings.TrimSpace(value), "[]")
		if net.ParseIP(ip) == nil {
			return 0, ""
		}
		if id, err := as.UpsertIP(db.UpsertIPReq{IP: ip, TaskID: taskID}); err == nil {
			return id, "ip"
		}
	case "api_endpoint":
		u := assetURL
		if u == "" && (strings.HasPrefix(strings.ToLower(value), "http://") || strings.HasPrefix(strings.ToLower(value), "https://")) {
			u = value
		}
		if u == "" || !strings.HasPrefix(strings.ToLower(u), "http") {
			return 0, ""
		}
		if id, err := as.UpsertEndpoint(db.UpsertEndpointReq{URL: u, Method: "GET", TaskID: taskID}); err == nil {
			return id, "endpoint"
		}
	case "port_service":
		host, port := xjSplitHostPort(value)
		if port <= 0 && assetURL != "" {
			host, port = xjSplitHostPort(assetURL)
		}
		if port <= 0 || host == "" {
			return 0, ""
		}
		req := db.UpsertOtherServiceReq{Port: port, ServiceName: xjServiceNameForPort(port), TaskID: taskID}
		if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
			req.IP = ip.String()
		} else {
			req.Domain = host
		}
		if id, err := as.UpsertOtherService(req); err == nil {
			return id, "service"
		}
	case "cloud_bucket":
		u := assetURL
		if u == "" && (strings.HasPrefix(strings.ToLower(value), "http://") || strings.HasPrefix(strings.ToLower(value), "https://")) {
			u = value
		}
		if u != "" && strings.HasPrefix(strings.ToLower(u), "http") {
			if id, err := as.UpsertHTTPService(db.UpsertHTTPServiceReq{URL: u, TaskID: taskID}); err == nil {
				return id, "service"
			}
		}
	}
	return 0, ""
}

func xjAddAutoScope(as *db.AssetStore, taskID int64, scopeType, value, assetURL string) {
	switch scopeType {
	case "root_domain", "subdomain":
		_ = as.AddAutoScope(taskID, scopeType, value, "", "")
	case "ip":
		_ = as.AddAutoScope(taskID, "ip", "", "", value)
	case "service":
		host, _ := xjSplitHostPort(value)
		if host == "" && assetURL != "" {
			host = xjHostOf(assetURL)
		}
		_ = as.AddAutoScope(taskID, "service", host, assetURL, host)
	case "endpoint":
		u := assetURL
		if u == "" {
			u = value
		}
		_ = as.AddAutoScope(taskID, "endpoint", "", u, "")
	}
}

func xjMatchSeedIntent(target string, seeds []xjSeedRec, st *xunjianSyncState) int64 {
	host := xjHostOf(target)
	if host != "" {
		best := int64(0)
		bestLen := 0
		for _, sd := range seeds {
			v := strings.ToLower(strings.TrimSpace(sd.Value))
			if v == "" {
				continue
			}
			if host == v || strings.HasSuffix(host, "."+v) {
				if len(v) > bestLen {
					if id := st.Seeds[sd.Value]; id > 0 {
						best, bestLen = id, len(v)
					}
				}
			}
		}
		if best > 0 {
			return best
		}
	}
	for _, sd := range seeds {
		if id := st.Seeds[sd.Value]; id > 0 {
			return id
		}
	}
	return 0
}

func xjMatchAssetIDs(target string, st *xunjianSyncState) []int64 {
	target = strings.TrimSpace(target)
	if target == "" {
		return nil
	}
	host := xjHostOf(target)
	low := strings.TrimSuffix(strings.ToLower(target), "/")
	seen := map[int64]bool{}
	var out []int64
	add := func(id int64) {
		if id > 0 && !seen[id] && len(out) < 8 {
			seen[id] = true
			out = append(out, id)
		}
	}
	for k, id := range st.Assets {
		i := strings.Index(k, "|")
		if i <= 0 {
			continue
		}
		kind, val := k[:i], k[i+1:]
		switch kind {
		case "domain", "ip", "seed":
			if host != "" && (val == host || strings.HasSuffix(host, "."+val)) {
				add(id)
			}
		case "url":
			if low != "" && (val == low || strings.HasPrefix(val, low+"/") || strings.HasPrefix(low, val+"/")) {
				add(id)
				continue
			}
			if host != "" {
				if u, err := url.Parse(val); err == nil && strings.EqualFold(u.Hostname(), host) {
					add(id)
				}
			}
		case "port":
			if host != "" && strings.HasPrefix(val, host+":") {
				add(id)
			}
		}
	}
	return out
}

func xjNormalizeSeverity(s string) string {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "CRITICAL", "CRIT":
		return db.SeverityCritical
	case "HIGH":
		return db.SeverityHigh
	case "MEDIUM", "MED":
		return db.SeverityMedium
	}
	return db.SeverityLow
}

func mapStr(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	case nil:
		return ""
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

func firstMapStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(mapStr(m[k])); v != "" {
			return v
		}
	}
	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
