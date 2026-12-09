package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/llmrec"
	"github.com/Autumn-27/artex/traffic"
)

const (
	settingEgressBlacklistRules = "egress_blacklist_rules_json"
	settingEgressBlacklistSync  = "egress_blacklist_sync_asset_intercept"
)

func (s *Server) loadCustomEgressBlacklist() []traffic.EgressBlacklistRule {
	if s == nil || s.m == nil || s.m.pg == nil {
		return []traffic.EgressBlacklistRule{}
	}
	raw, ok, err := s.m.pg.GetSetting(settingEgressBlacklistRules)
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return []traffic.EgressBlacklistRule{}
	}
	var rules []traffic.EgressBlacklistRule
	if err := json.Unmarshal([]byte(raw), &rules); err != nil {
		return []traffic.EgressBlacklistRule{}
	}
	if rules == nil {
		return []traffic.EgressBlacklistRule{}
	}
	for i := range rules {
		rules[i].Source = "custom"
	}
	return rules
}

func (s *Server) saveCustomEgressBlacklist(rules []traffic.EgressBlacklistRule) error {
	if s.m.pg == nil {
		return fmt.Errorf("database unavailable")
	}
	if rules == nil {
		rules = []traffic.EgressBlacklistRule{}
	}
	b, err := json.Marshal(rules)
	if err != nil {
		return err
	}
	return s.m.pg.SetSetting(settingEgressBlacklistRules, string(b))
}

func (s *Server) egressBlacklistSyncAssetEnabled() bool {
	if s == nil || s.m == nil || s.m.pg == nil {
		return false
	}
	return s.m.pg.GetBool(settingEgressBlacklistSync, false)
}

// translateAssetInterceptRules converts enabled global asset_intercept_rules
// into network-layer egress blacklist rules. Rules that only match URL paths
// without a concrete host are skipped because network-layer checks operate on
// destination host/IP/CIDR.
func translateAssetInterceptRules(in []db.AssetInterceptRule) []traffic.EgressBlacklistRule {
	out := make([]traffic.EgressBlacklistRule, 0, len(in))
	for _, r := range in {
		if !r.Enabled {
			continue
		}
		pat := strings.TrimSpace(r.Pattern)
		if pat == "" {
			continue
		}
		var kind, normalized string
		switch r.Kind {
		case "exact_domain":
			kind = "domain"
			normalized = pat
		case "fuzzy_domain":
			kind = "suffix"
			normalized = pat
		case "exact_ip":
			kind = "ip"
			normalized = pat
		case "cidr":
			kind = "cidr"
			normalized = pat
		case "exact_url", "fuzzy_url":
			raw := pat
			if !strings.Contains(raw, "://") {
				raw = "http://" + raw
			}
			u, err := url.Parse(raw)
			if err != nil || strings.TrimSpace(u.Hostname()) == "" {
				continue
			}
			h := u.Hostname()
			if net.ParseIP(h) != nil {
				kind = "ip"
				normalized = h
			} else if r.Kind == "fuzzy_url" {
				kind = "suffix"
				normalized = h
			} else {
				kind = "domain"
				normalized = h
			}
		default:
			continue
		}
		er := traffic.EgressBlacklistRule{
			ID:      fmt.Sprintf("asset-%d", r.ID),
			Enabled: true,
			Kind:    kind,
			Pattern: normalized,
			Note:    r.Note,
			Source:  "asset_intercept",
		}
		if err := traffic.NormalizeEgressRule(&er); err != nil {
			continue
		}
		out = append(out, er)
	}
	return out
}

// syncEgressBlacklist compiles and hot-loads custom egress blacklist rules plus
// optionally synced global asset_intercept_rules into the recording proxy.
func (s *Server) syncEgressBlacklist() {
	if s.m.traffic == nil {
		return
	}
	s.m.traffic.SetEgressBlacklist(s.effectiveEgressBlacklist())
}

// effectiveEgressBlacklist returns the rule set the recording proxy compiles:
// the operator's custom blacklist plus, when the sync switch is on, the global
// asset_intercept_rules translated into host/IP/CIDR form.
func (s *Server) effectiveEgressBlacklist() []traffic.EgressBlacklistRule {
	if s == nil || s.m == nil {
		return nil
	}
	custom := s.loadCustomEgressBlacklist()
	effective := make([]traffic.EgressBlacklistRule, 0, len(custom))
	effective = append(effective, custom...)
	if s.egressBlacklistSyncAssetEnabled() && s.m.pg != nil {
		if assetRules, err := s.m.pg.ListAssetInterceptRules(); err == nil {
			effective = append(effective, translateAssetInterceptRules(assetRules)...)
		}
	}
	return effective
}

// customToolTarget extracts the destination host:port and lower-case scheme
// from a rendered URL. The host keeps its port so port-scoped rules apply.
func customToolTarget(rawURL string) (host, scheme string, err error) {
	u, parseErr := url.Parse(strings.TrimSpace(rawURL))
	if parseErr != nil {
		return "", "", fmt.Errorf("http url 无法解析: %v", parseErr)
	}
	host = strings.TrimSpace(u.Host)
	if host == "" {
		return "", "", fmt.Errorf("http url 缺少主机名")
	}
	return host, strings.ToLower(u.Scheme), nil
}

// customToolEgressReason is the policy decision for one outbound destination.
// It is split from the Server so tests can drive it with an in-memory rule set.
//
// Only operator-configured rules are applied. The tool is deliberately not
// blocked from private or loopback ranges here: reaching internal targets on
// purpose is a legitimate use of the product, and the rules are the operator's
// way of saying which destinations are off limits.
func customToolEgressReason(rules []traffic.EgressBlacklistRule, taskCheck traffic.TaskBlacklistChecker, taskID, host, scheme string) string {
	if reason, pattern := traffic.MatchEgressRules(rules, host, scheme); reason != "" {
		if pattern != "" {
			return fmt.Sprintf("目标 %s 被出站黑名单拦截: %s（规则 %s）", host, reason, pattern)
		}
		return fmt.Sprintf("目标 %s 被出站黑名单拦截: %s", host, reason)
	}
	if taskCheck != nil && strings.TrimSpace(taskID) != "" {
		if reason, _ := taskCheck(taskID, host, scheme); reason != "" {
			return fmt.Sprintf("目标 %s 被任务拦截规则阻止: %s", host, reason)
		}
	}
	return ""
}

// maxCustomToolRedirects bounds how many redirects a custom HTTP tool may
// follow. It matches net/http's default so destinations the policy allows keep
// behaving exactly as before.
const maxCustomToolRedirects = 10

// customToolRedirectGuard re-checks the policy on every redirect hop. The
// pre-flight check only sees the first destination, so without this a URL the
// policy allows could redirect to a host it blocks.
func customToolRedirectGuard(check func(rawURL string) string) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxCustomToolRedirects {
			return fmt.Errorf("重定向次数过多（上限 %d）", maxCustomToolRedirects)
		}
		if req != nil && req.URL != nil {
			if reason := check(req.URL.String()); reason != "" {
				return fmt.Errorf("重定向目标被拦截: %s", reason)
			}
		}
		return nil
	}
}

// checkEgressTarget enforces the operator's egress policy for one outbound URL,
// returning a non-empty reason when the destination is off limits.
//
// The recording proxy enforces this policy at its dial boundary, but tools that
// build their own HTTP clients do not always travel through it. On those paths a
// URL the model rendered reached the network unchecked, bypassing the blacklist
// and the task rules.
func (s *Server) checkEgressTarget(ctx context.Context, rawURL string) string {
	host, scheme, err := customToolTarget(rawURL)
	if err != nil {
		return err.Error()
	}
	return customToolEgressReason(s.effectiveEgressBlacklist(), s.checkTaskEgressBlacklist, llmrec.TaskIDFrom(ctx), host, scheme)
}

// GET /api/proxy/blacklist
func (s *Server) getEgressBlacklist(w http.ResponseWriter, r *http.Request) {
	custom := s.loadCustomEgressBlacklist()
	syncOn := s.egressBlacklistSyncAssetEnabled()
	synced := []traffic.EgressBlacklistRule{}
	if s.m.pg != nil {
		if assetRules, err := s.m.pg.ListAssetInterceptRules(); err == nil {
			synced = translateAssetInterceptRules(assetRules)
		}
	}
	events := []traffic.EgressBlockEvent{}
	if s.m.traffic != nil {
		events = s.m.traffic.BlockEvents(100)
	}
	writeJSON(w, 200, map[string]any{
		"rules":                custom,
		"synced_rules":         synced,
		"sync_asset_intercept": syncOn,
		"events":               events,
	})
}

// PUT /api/proxy/blacklist/settings
func (s *Server) updateEgressBlacklistSettings(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	var req struct {
		SyncAssetIntercept bool `json:"sync_asset_intercept"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	val := "false"
	if req.SyncAssetIntercept {
		val = "true"
	}
	if err := pg.SetSetting(settingEgressBlacklistSync, val); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.syncEgressBlacklist()
	s.getEgressBlacklist(w, r)
}

// POST /api/proxy/blacklist/rules
func (s *Server) createEgressBlacklistRule(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled *bool  `json:"enabled"`
		Kind    string `json:"kind"`
		Pattern string `json:"pattern"`
		Port    int    `json:"port"`
		Note    string `json:"note"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	now := time.Now().UTC().Format(time.RFC3339)
	rule := traffic.EgressBlacklistRule{
		ID:        fmt.Sprintf("eb-%d", time.Now().UnixNano()),
		Enabled:   enabled,
		Kind:      req.Kind,
		Pattern:   req.Pattern,
		Port:      req.Port,
		Note:      req.Note,
		Source:    "custom",
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := traffic.NormalizeEgressRule(&rule); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	rules := s.loadCustomEgressBlacklist()
	for _, existing := range rules {
		if existing.Kind == rule.Kind && existing.Pattern == rule.Pattern && existing.Port == rule.Port {
			writeErr(w, 409, "相同规则已存在")
			return
		}
	}
	rules = append([]traffic.EgressBlacklistRule{rule}, rules...)
	if err := s.saveCustomEgressBlacklist(rules); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.syncEgressBlacklist()
	writeJSON(w, 200, rule)
}

// PUT /api/proxy/blacklist/rules/{id}
func (s *Server) updateEgressBlacklistRule(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeErr(w, 400, "invalid rule id")
		return
	}
	var req struct {
		Enabled *bool   `json:"enabled"`
		Kind    *string `json:"kind"`
		Pattern *string `json:"pattern"`
		Port    *int    `json:"port"`
		Note    *string `json:"note"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	rules := s.loadCustomEgressBlacklist()
	idx := -1
	for i := range rules {
		if rules[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		writeErr(w, 404, "规则不存在")
		return
	}
	updated := rules[idx]
	if req.Enabled != nil {
		updated.Enabled = *req.Enabled
	}
	if req.Kind != nil {
		updated.Kind = *req.Kind
	}
	if req.Pattern != nil {
		updated.Pattern = *req.Pattern
	}
	if req.Port != nil {
		updated.Port = *req.Port
	}
	if req.Note != nil {
		updated.Note = *req.Note
	}
	updated.Source = "custom"
	updated.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if err := traffic.NormalizeEgressRule(&updated); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	rules[idx] = updated
	if err := s.saveCustomEgressBlacklist(rules); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.syncEgressBlacklist()
	writeJSON(w, 200, updated)
}

// DELETE /api/proxy/blacklist/rules/{id}
func (s *Server) deleteEgressBlacklistRule(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeErr(w, 400, "invalid rule id")
		return
	}
	rules := s.loadCustomEgressBlacklist()
	next := make([]traffic.EgressBlacklistRule, 0, len(rules))
	found := false
	for _, rule := range rules {
		if rule.ID == id {
			found = true
			continue
		}
		next = append(next, rule)
	}
	if !found {
		writeErr(w, 404, "规则不存在")
		return
	}
	if err := s.saveCustomEgressBlacklist(next); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.syncEgressBlacklist()
	writeJSON(w, 200, map[string]any{"deleted": id})
}

// DELETE /api/proxy/blacklist/events
func (s *Server) clearEgressBlockEvents(w http.ResponseWriter, _ *http.Request) {
	if s.m.traffic != nil {
		s.m.traffic.ClearBlockEvents()
	}
	writeJSON(w, 200, map[string]any{"cleared": true})
}

type cachedTaskEgressRules struct {
	block     []traffic.EgressBlacklistRule
	allow     []traffic.EgressBlacklistRule
	fetchedAt time.Time
}

var taskEgressRulesCache sync.Map // int64(taskID) -> cachedTaskEgressRules

const taskEgressCacheTTL = 3 * time.Second

// checkTaskEgressBlacklist evaluates task-scoped task_intercept_rules at the
// recording proxy egress boundary (#218 Phase 2). Built-in SSRF guard is always
// evaluated before this callback and cannot be bypassed by task allow rules.
func (s *Server) checkTaskEgressBlacklist(taskIDStr, rawHost, scheme string) (string, string) {
	if s == nil || s.m == nil || s.m.Assets() == nil {
		return "", ""
	}
	taskID, err := strconv.ParseInt(strings.TrimSpace(taskIDStr), 10, 64)
	if err != nil || taskID <= 0 {
		return "", ""
	}
	var entry cachedTaskEgressRules
	if v, ok := taskEgressRulesCache.Load(taskID); ok {
		if c, ok2 := v.(cachedTaskEgressRules); ok2 && time.Since(c.fetchedAt) < taskEgressCacheTTL {
			entry = c
		}
	}
	if entry.fetchedAt.IsZero() {
		blockRaw, allowRaw, err := s.m.Assets().TaskInterceptRulesSplit(taskID)
		if err != nil {
			return "", ""
		}
		entry = cachedTaskEgressRules{
			block:     translateAssetInterceptRules(blockRaw),
			allow:     translateAssetInterceptRules(allowRaw),
			fetchedAt: time.Now(),
		}
		taskEgressRulesCache.Store(taskID, entry)
	}
	if len(entry.block) == 0 {
		return "", ""
	}
	if len(entry.allow) > 0 {
		if reason, _ := traffic.MatchEgressRules(entry.allow, rawHost, scheme); reason != "" {
			return "", ""
		}
	}
	if reason, pat := traffic.MatchEgressRules(entry.block, rawHost, scheme); reason != "" {
		return fmt.Sprintf("task #%d intercept rule: %s", taskID, reason), pat
	}
	return "", ""
}

// loadTaskEgressRules returns translated block rules for one task (used for gateway sync).
func (s *Server) loadTaskEgressRules(taskIDStr string) []traffic.EgressBlacklistRule {
	if s == nil || s.m == nil || s.m.Assets() == nil {
		return nil
	}
	taskID, err := strconv.ParseInt(strings.TrimSpace(taskIDStr), 10, 64)
	if err != nil || taskID <= 0 {
		return nil
	}
	blockRaw, _, err := s.m.Assets().TaskInterceptRulesSplit(taskID)
	if err != nil || len(blockRaw) == 0 {
		return nil
	}
	return translateAssetInterceptRules(blockRaw)
}
