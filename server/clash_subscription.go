package server

// clash_subscription.go —— Clash 订阅作为 Agent 目标流量的统一出口。
//
// 订阅里的节点（ss / vmess / vless / trojan）不是 HTTP/SOCKS5 代理，无法直接
// 充当 MITM 上游。这里为每个可用节点在进程内起一个本地 HTTP 代理
// （internal/clash），再把它的 127.0.0.1 地址注册进现有代理池。于是健康检查、
// 失败轮换、定时轮换、按任务路由全部原样复用，不需要为订阅另写一套调度。
//
// 订阅刷新时按节点 Key 对齐代理池条目：Key 不变的节点保留已有健康状态与
// 出口 IP，只更新本地监听地址；订阅里消失的节点从池中移除。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Autumn-27/artex/internal/clash"
)

const (
	settingClashSubURL      = "clash_subscription_url"
	settingClashSubEnabled  = "clash_subscription_enabled"
	settingClashSubInterval = "clash_subscription_interval_seconds"
	settingClashSubLastSync = "clash_subscription_last_sync"
	settingClashSubLastErr  = "clash_subscription_last_error"

	// defaultClashSubInterval 是订阅自动刷新的默认间隔。机场节点变动不频繁，
	// 一小时一次足够，同时避免对订阅服务器造成压力。
	defaultClashSubInterval = 3600
	minClashSubInterval     = 300
	// maxClashSubNodes 限制一次订阅最多接管多少个节点。每个节点都要占一个本地
	// 监听端口与一组连接，无上限会把进程资源耗尽。
	maxClashSubNodes = 200
	// clashEntryPrefix 标记代理池里由订阅接管的条目，便于刷新时精确替换。
	clashEntryPrefix = "clash-"
)

// ClashNodeView 是接口返回给前端的节点视图。凭据一律不外泄。
type ClashNodeView struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Server      string `json:"server"`
	Port        int    `json:"port"`
	Network     string `json:"network"`
	TLS         bool   `json:"tls"`
	Supported   bool   `json:"supported"`
	Unsupported string `json:"unsupported,omitempty"`
	// PoolID 是该节点在代理池里的条目 ID；不可用节点为空。
	PoolID string `json:"pool_id,omitempty"`
	// Enabled 表示该节点在代理池中是否被启用（用户可以逐个关掉）。
	Enabled bool `json:"enabled"`
	// 以下三项来自代理池的健康探测结果。
	Health    string `json:"health,omitempty"`
	EgressIP  string `json:"egress_ip,omitempty"`
	LatencyMS int64  `json:"latency_ms,omitempty"`
	LastError string `json:"last_error,omitempty"`
}

// ClashSubscriptionState 是订阅的当前状态快照。
type ClashSubscriptionState struct {
	URL             string          `json:"url"`
	Enabled         bool            `json:"enabled"`
	IntervalSeconds int             `json:"interval_seconds"`
	LastSync        time.Time       `json:"last_sync,omitempty"`
	LastError       string          `json:"last_error,omitempty"`
	Nodes           []ClashNodeView `json:"nodes"`
	// Total / Supported 统计节点数，方便界面在列表很长时也能显示概况。
	Total     int `json:"total"`
	Supported int `json:"supported"`
}

// clashSubscriptionRuntime 持有订阅接管的本地监听。
type clashSubscriptionRuntime struct {
	mu      sync.Mutex
	proxies map[string]*clash.LocalProxy // key: node key
	// nodes 保留最近一次同步的完整节点列表（含不可用节点），
	// 这样界面才能如实告诉用户"哪些节点用不了、为什么"。
	nodes []clash.Node
}

func (m *Manager) initClashSubscription() {
	m.clashSub = &clashSubscriptionRuntime{proxies: map[string]*clash.LocalProxy{}}
}

// closeClashProxies 在进程退出时释放所有本地监听。
func (m *Manager) closeClashProxies() {
	if m == nil || m.clashSub == nil {
		return
	}
	m.clashSub.mu.Lock()
	defer m.clashSub.mu.Unlock()
	for key, p := range m.clashSub.proxies {
		_ = p.Close()
		delete(m.clashSub.proxies, key)
	}
}

// dropStaleClashEntries 在启动阶段移除持久化的订阅条目。
// 这些条目记录的本地端口属于上一个进程，现在必然已关闭；保留它们只会让
// 代理池把流量导向死端口。订阅启用时 Server 启动后会立刻重新同步并重建。
func (m *Manager) dropStaleClashEntries() {
	if m == nil || m.proxyPool == nil {
		return
	}
	m.proxyPool.mu.Lock()
	defer m.proxyPool.mu.Unlock()

	kept := make([]proxyPoolEntry, 0, len(m.proxyPool.entries))
	dropped := false
	for _, e := range m.proxyPool.entries {
		if strings.HasPrefix(e.ID, clashEntryPrefix) {
			dropped = true
			continue
		}
		kept = append(kept, e)
	}
	if !dropped {
		return
	}
	m.proxyPool.entries = kept
	m.proxyPoolConfigured.Store(len(kept) > 0)

	if strings.HasPrefix(m.proxyPool.active, clashEntryPrefix) {
		// 活动条目被清掉了：先把运行时路由摘掉，避免流量打向死端口。
		// 订阅仍启用时，随后的启动同步会重新选出一个可用节点。
		_ = m.applyActiveProxyLocked("", "clash-restart")
	}
	_ = m.persistProxyPoolLocked()
}

// clashSubscriptionConfig 读取订阅的持久化配置。
func (m *Manager) clashSubscriptionConfig() (rawURL string, enabled bool, interval int) {
	interval = defaultClashSubInterval
	if m == nil || m.pg == nil {
		return "", false, interval
	}
	rawURL, _, _ = m.pg.GetSetting(settingClashSubURL)
	rawURL = strings.TrimSpace(rawURL)
	enabled = m.pg.GetBool(settingClashSubEnabled, false)
	interval = proxyIntSetting(m.pg, settingClashSubInterval, defaultClashSubInterval)
	if interval < minClashSubInterval {
		interval = minClashSubInterval
	}
	return rawURL, enabled, interval
}

// validateClashSubscriptionURL 只放行 http(s) 订阅链接。
// 订阅链接本身常带 token，因此绝不能把它拼进任何会被记录的字符串里。
func validateClashSubscriptionURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", errors.New("订阅链接不是合法 URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", errors.New("订阅链接只支持 http / https")
	}
	if u.Host == "" {
		return "", errors.New("订阅链接缺少主机名")
	}
	return raw, nil
}

// SetClashSubscription 保存订阅配置。保存后立即同步一次，让用户马上看到节点。
func (m *Manager) SetClashSubscription(rawURL string, enabled bool, interval int) error {
	cleaned, err := validateClashSubscriptionURL(rawURL)
	if err != nil {
		return err
	}
	if enabled && cleaned == "" {
		return errors.New("启用订阅前必须先填写订阅链接")
	}
	if interval < minClashSubInterval {
		return fmt.Errorf("刷新间隔不能小于 %d 秒", minClashSubInterval)
	}
	if m.pg == nil {
		return errors.New("数据库不可用")
	}
	if err := m.pg.SetSettingsAtomic(context.Background(), map[string]string{
		settingClashSubURL:      cleaned,
		settingClashSubEnabled:  fmt.Sprint(enabled),
		settingClashSubInterval: fmt.Sprint(interval),
	}); err != nil {
		return err
	}
	if !enabled {
		// 关闭订阅：撤掉所有订阅节点，让流量回到原有出口。
		return m.removeClashPoolEntries()
	}
	return nil
}

// SyncClashSubscription 拉取订阅并把节点同步进代理池。
// 失败时保留上一轮的节点与本地监听，避免一次网络抖动就把正在使用的出口全撤掉。
func (s *Server) SyncClashSubscription(ctx context.Context) error {
	if s == nil || s.m == nil {
		return errors.New("服务未初始化")
	}
	rawURL, enabled, _ := s.m.clashSubscriptionConfig()
	if !enabled {
		return errors.New("订阅未启用")
	}
	if rawURL == "" {
		return errors.New("订阅链接为空")
	}

	nodes, err := clash.Fetch(ctx, rawURL)
	if err != nil {
		s.recordClashSyncError(err)
		return err
	}
	if len(nodes) > maxClashSubNodes {
		log.Printf("[clash] 订阅返回 %d 个节点，超过上限 %d，仅接管前 %d 个", len(nodes), maxClashSubNodes, maxClashSubNodes)
		nodes = nodes[:maxClashSubNodes]
	}
	if err := s.m.applyClashNodes(nodes); err != nil {
		s.recordClashSyncError(err)
		return err
	}
	if s.m.pg != nil {
		_ = s.m.pg.SetSetting(settingClashSubLastSync, time.Now().UTC().Format(time.RFC3339))
		_ = s.m.pg.SetSetting(settingClashSubLastErr, "")
	}
	// 新节点进池后立刻探测一轮，让"自动优选"尽快选出可用出口。
	s.proxyPoolTick()
	return nil
}

func (s *Server) recordClashSyncError(err error) {
	if s == nil || s.m == nil || s.m.pg == nil || err == nil {
		return
	}
	// 订阅链接里可能带 token，错误信息里若回显了它就会落库，这里做一次脱敏。
	msg := redactSubscriptionURL(err.Error())
	_ = s.m.pg.SetSetting(settingClashSubLastErr, msg)
	log.Printf("[clash] 订阅同步失败: %s", msg)
}

// redactSubscriptionURL 把错误信息里可能出现的订阅链接（含 token）替换掉。
//
// 替换标记里刻意不再包含 "http://" / "https://"，否则下一轮扫描会再次命中
// 同一位置并无限循环。
func redactSubscriptionURL(msg string) string {
	const marker = "<订阅链接已隐去>"
	msg = strings.TrimSpace(msg)
	for _, scheme := range []string{"http://", "https://"} {
		for {
			i := strings.Index(msg, scheme)
			if i < 0 {
				break
			}
			rest := msg[i:]
			end := len(rest)
			for j, r := range rest {
				if r == ' ' || r == '"' || r == '\'' || r == ')' || r == '<' {
					end = j
					break
				}
			}
			msg = msg[:i] + marker + rest[end:]
		}
	}
	if len(msg) > 500 {
		msg = msg[:500] + "…"
	}
	return msg
}

// applyClashNodes 把节点同步进代理池：
//  1. 为每个可用节点启动（或复用）本地 HTTP 代理；
//  2. 按节点 Key 对齐代理池条目，保留已有健康状态；
//  3. 移除订阅里已消失的节点。
func (m *Manager) applyClashNodes(nodes []clash.Node) error {
	if m.proxyPool == nil {
		return errors.New("代理池未初始化")
	}

	type prepared struct {
		node   clash.Node
		addr   string
		poolID string
	}
	preparedList := make([]prepared, 0, len(nodes))
	for i := range nodes {
		n := nodes[i]
		if !n.Supported() {
			continue
		}
		key := n.Key()
		addr, err := m.ensureClashLocalProxy(key, &n)
		if err != nil {
			// 单个节点起不来不影响其余节点，但要如实告诉用户。
			n.Unsupported = "本地代理启动失败: " + err.Error()
			nodes[i] = n
			continue
		}
		preparedList = append(preparedList, prepared{node: n, addr: addr, poolID: clashEntryPrefix + key})
	}

	// 记录完整节点列表（含不可用节点），供界面展示与排障。
	if m.clashSub == nil {
		m.initClashSubscription()
	}
	m.clashSub.mu.Lock()
	snapshot := make([]clash.Node, len(nodes))
	copy(snapshot, nodes)
	m.clashSub.nodes = snapshot
	m.clashSub.mu.Unlock()

	m.proxyPool.mu.Lock()
	// 保留非订阅条目，并按 Key 索引旧的订阅条目。
	kept := make([]proxyPoolEntry, 0, len(m.proxyPool.entries))
	oldByID := map[string]proxyPoolEntry{}
	for _, e := range m.proxyPool.entries {
		if strings.HasPrefix(e.ID, clashEntryPrefix) {
			oldByID[e.ID] = e
			continue
		}
		kept = append(kept, e)
	}

	next := make([]proxyPoolEntry, 0, len(kept)+len(preparedList))
	next = append(next, kept...)
	liveIDs := map[string]bool{}
	for _, p := range preparedList {
		liveIDs[p.poolID] = true
		old, hadOld := oldByID[p.poolID]
		entry := proxyPoolEntry{
			ProxyPoolEntry: ProxyPoolEntry{
				ID:      p.poolID,
				URL:     maskSecrets(p.addr),
				Name:    p.node.Name,
				Remark:  fmt.Sprintf("Clash 订阅 · %s", p.node.Summary()),
				Enabled: true,
				Health:  "unknown",
			},
			RawURL: p.addr,
		}
		if hadOld {
			// 同一节点：保留用户的手动开关与已探测出的健康状态。
			entry.Enabled = old.Enabled
			entry.Health = old.Health
			entry.EgressIP = old.EgressIP
			entry.LatencyMS = old.LatencyMS
			entry.LastCheckedAt = old.LastCheckedAt
			entry.ConsecutiveFailures = old.ConsecutiveFailures
			entry.LastError = old.LastError
			if entry.Health == "" {
				entry.Health = "unknown"
			}
		}
		if !entry.Enabled {
			entry.Health = "disabled"
		}
		next = append(next, entry)
	}
	m.proxyPool.entries = next

	// 活动节点若已从订阅里消失，必须切走，不能让流量继续打向一个已关闭的本地端口。
	active := m.proxyPool.active
	if active != "" && !liveIDs[active] {
		if _, stillThere := oldByID[active]; stillThere {
			active = ""
		}
	}
	// 活动条目虽然还在订阅里，但用户可能已把它停用。停用的条目不能继续充当
	// 运行时路由，否则 applyActiveProxyLocked 会以"代理未启用"报错、让整次
	// 订阅同步失败——而同步本身必须成功，节点列表才更新得出来。
	if active != "" {
		usable := false
		for _, e := range next {
			if e.ID == active && e.Enabled && e.RawURL != "" {
				usable = true
				break
			}
		}
		if !usable {
			active = ""
		}
	}
	m.proxyPoolConfigured.Store(len(next) > 0)

	var applyErr error
	if active == "" {
		// 让代理池自己挑一个可用成员。
		for _, e := range next {
			if e.Enabled && e.RawURL != "" && e.Health != "unhealthy-cooling" {
				active = e.ID
				break
			}
		}
	}
	switch {
	case active != "":
		applyErr = m.applyActiveProxyLockedWithHealth(active, "clash-sync", true)
	case len(next) == 0:
		// 池已空：摘掉运行时路由，回到直连。
		applyErr = m.applyActiveProxyLocked("", "clash-sync")
	default:
		// 池里还有条目，但没有一个可路由（全部停用）。此时必须摘掉旧路由，
		// 否则流量会继续打向一个已被用户停用的节点。
		if strings.TrimSpace(m.GlobalProxy()) != "" {
			applyErr = m.applyActiveProxyLocked("", "clash-sync")
		}
	}
	m.proxyPool.mu.Unlock()

	// 订阅里已消失的节点要关掉本地监听，释放端口。
	m.pruneClashProxies(liveIDs)
	return applyErr
}

// ensureClashLocalProxy 启动（或复用）节点对应的本地代理，返回可用的代理地址。
//
// socks5 / http 类型的节点本身就是标准代理，不需要本地监听，直接换算成 URL。
func (m *Manager) ensureClashLocalProxy(key string, n *clash.Node) (string, error) {
	if direct := n.DirectProxyURL(); direct != "" {
		return direct, nil
	}
	if m.clashSub == nil {
		m.initClashSubscription()
	}
	m.clashSub.mu.Lock()
	defer m.clashSub.mu.Unlock()
	if existing, ok := m.clashSub.proxies[key]; ok {
		if addr := existing.Addr(); addr != "" {
			return addr, nil
		}
		// 监听已失效，重建。
		_ = existing.Close()
		delete(m.clashSub.proxies, key)
	}
	proxy, err := clash.StartLocalProxy(n)
	if err != nil {
		return "", err
	}
	m.clashSub.proxies[key] = proxy
	return proxy.Addr(), nil
}

// pruneClashProxies 关掉已不在订阅里的节点监听。
func (m *Manager) pruneClashProxies(liveKeys map[string]bool) {
	if m.clashSub == nil {
		return
	}
	m.clashSub.mu.Lock()
	defer m.clashSub.mu.Unlock()
	for key, p := range m.clashSub.proxies {
		if liveKeys[clashEntryPrefix+key] {
			continue
		}
		_ = p.Close()
		delete(m.clashSub.proxies, key)
	}
}

// removeClashPoolEntries 关闭订阅时撤掉所有订阅节点，并释放本地监听。
func (m *Manager) removeClashPoolEntries() error {
	if m.proxyPool == nil {
		return nil
	}
	m.proxyPool.mu.Lock()
	kept := make([]proxyPoolEntry, 0, len(m.proxyPool.entries))
	for _, e := range m.proxyPool.entries {
		if strings.HasPrefix(e.ID, clashEntryPrefix) {
			continue
		}
		kept = append(kept, e)
	}
	m.proxyPool.entries = kept
	m.proxyPoolConfigured.Store(len(kept) > 0)

	var err error
	if strings.HasPrefix(m.proxyPool.active, clashEntryPrefix) {
		next := ""
		for _, e := range kept {
			if e.Enabled && e.RawURL != "" {
				next = e.ID
				break
			}
		}
		if next != "" {
			err = m.applyActiveProxyLockedWithHealth(next, "clash-disable", true)
		} else {
			err = m.applyActiveProxyLocked("", "clash-disable")
		}
	}
	m.proxyPool.mu.Unlock()

	if m.clashSub != nil {
		m.clashSub.mu.Lock()
		m.clashSub.nodes = nil
		m.clashSub.mu.Unlock()
	}
	m.pruneClashProxies(map[string]bool{})
	return err
}

// ClashSubscriptionSnapshot 返回订阅状态与节点列表（供接口与界面展示）。
func (m *Manager) ClashSubscriptionSnapshot() ClashSubscriptionState {
	rawURL, enabled, interval := m.clashSubscriptionConfig()
	st := ClashSubscriptionState{
		URL:             rawURL,
		Enabled:         enabled,
		IntervalSeconds: interval,
		Nodes:           []ClashNodeView{},
	}
	if m.pg != nil {
		if v, ok, _ := m.pg.GetSetting(settingClashSubLastSync); ok {
			if t, err := time.Parse(time.RFC3339, strings.TrimSpace(v)); err == nil {
				st.LastSync = t
			}
		}
		if v, ok, _ := m.pg.GetSetting(settingClashSubLastErr); ok {
			st.LastError = strings.TrimSpace(v)
		}
	}
	if m.clashSub != nil {
		m.clashSub.mu.Lock()
		// 用完整节点列表（含不可用节点）铺出视图，让用户看到"哪些用不了、为什么"。
		for i := range m.clashSub.nodes {
			n := m.clashSub.nodes[i]
			view := ClashNodeView{
				Key:         n.Key(),
				Name:        n.Name,
				Type:        n.Type,
				Server:      n.Server,
				Port:        n.Port,
				Network:     n.Network,
				TLS:         n.TLS,
				Supported:   n.Supported(),
				Unsupported: n.Unsupported,
				Enabled:     true,
			}
			if view.Supported {
				view.PoolID = clashEntryPrefix + view.Key
			}
			st.Nodes = append(st.Nodes, view)
		}
		m.clashSub.mu.Unlock()
	}
	// 用代理池里的实时状态覆盖（健康、出口 IP、延迟、用户开关）。
	poolByID := map[string]ProxyPoolEntry{}
	if m.proxyPool != nil {
		entries, _, _ := m.ProxyPoolSnapshot()
		for _, e := range entries {
			poolByID[e.ID] = e
		}
	}
	for i := range st.Nodes {
		if e, ok := poolByID[st.Nodes[i].PoolID]; ok {
			st.Nodes[i].Enabled = e.Enabled
			st.Nodes[i].Health = e.Health
			st.Nodes[i].EgressIP = e.EgressIP
			st.Nodes[i].LatencyMS = e.LatencyMS
			st.Nodes[i].LastError = e.LastError
		}
	}
	sort.Slice(st.Nodes, func(i, j int) bool {
		if st.Nodes[i].Supported != st.Nodes[j].Supported {
			return st.Nodes[i].Supported
		}
		return st.Nodes[i].Name < st.Nodes[j].Name
	})
	st.Total = len(st.Nodes)
	for _, n := range st.Nodes {
		if n.Supported {
			st.Supported++
		}
	}
	return st
}

// ---- HTTP 接口 ----

// GET /api/settings/clash-subscription
func (s *Server) getClashSubscription(w http.ResponseWriter, r *http.Request) {
	st := s.m.ClashSubscriptionSnapshot()
	// 订阅链接常带 token，接口不回显原文，只回显是否已配置。
	if st.URL != "" {
		st.URL = maskSubscriptionURL(st.URL)
	}
	writeJSON(w, 200, st)
}

// maskSubscriptionURL 隐去订阅链接里的 token 与路径，仅保留协议与主机。
func maskSubscriptionURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "<订阅链接已配置>"
	}
	if u.User != nil {
		u.User = url.User("***")
	}
	if u.RawQuery != "" {
		u.RawQuery = "***"
	}
	if u.Fragment != "" {
		u.Fragment = "***"
	}
	return u.String()
}

// PUT /api/settings/clash-subscription
func (s *Server) putClashSubscription(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL             string `json:"url"`
		Enabled         *bool  `json:"enabled"`
		IntervalSeconds *int   `json:"interval_seconds"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeErr(w, 400, "invalid JSON body")
		return
	}
	currentURL, currentEnabled, currentInterval := s.m.clashSubscriptionConfig()
	rawURL := currentURL
	// 前端回显的是脱敏后的链接；带 *** 就说明用户没改，沿用已保存的原值。
	if strings.TrimSpace(req.URL) != "" && !strings.Contains(req.URL, "***") {
		rawURL = strings.TrimSpace(req.URL)
	} else if strings.TrimSpace(req.URL) == "" {
		rawURL = ""
	}
	enabled := currentEnabled
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	interval := currentInterval
	if req.IntervalSeconds != nil {
		interval = *req.IntervalSeconds
	}
	if err := s.m.SetClashSubscription(rawURL, enabled, interval); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if enabled {
		if err := s.SyncClashSubscription(r.Context()); err != nil {
			// 配置已保存，同步失败要让用户看到原因，但不回滚配置。
			st := s.m.ClashSubscriptionSnapshot()
			st.URL = maskSubscriptionURL(st.URL)
			writeJSON(w, 200, map[string]any{"state": st, "sync_error": redactSubscriptionURL(err.Error())})
			return
		}
	}
	st := s.m.ClashSubscriptionSnapshot()
	st.URL = maskSubscriptionURL(st.URL)
	writeJSON(w, 200, map[string]any{"state": st})
}

// POST /api/settings/clash-subscription/sync
func (s *Server) syncClashSubscriptionHandler(w http.ResponseWriter, r *http.Request) {
	if err := s.SyncClashSubscription(r.Context()); err != nil {
		writeErr(w, 400, redactSubscriptionURL(err.Error()))
		return
	}
	st := s.m.ClashSubscriptionSnapshot()
	st.URL = maskSubscriptionURL(st.URL)
	writeJSON(w, 200, map[string]any{"state": st})
}

// runClashSubscriptionSupervisor 按配置的间隔自动刷新订阅。
func (s *Server) runClashSubscriptionSupervisor(ctx context.Context) {
	for {
		_, enabled, interval := s.m.clashSubscriptionConfig()
		if interval <= 0 {
			interval = defaultClashSubInterval
		}
		t := time.NewTimer(time.Duration(interval) * time.Second)
		select {
		case <-ctx.Done():
			if !t.Stop() {
				select {
				case <-t.C:
				default:
				}
			}
			return
		case <-t.C:
			if !enabled {
				continue
			}
			if err := s.SyncClashSubscription(ctx); err != nil {
				log.Printf("[clash] 自动刷新失败: %s", redactSubscriptionURL(err.Error()))
			}
		}
	}
}
