package server

import (
	"strings"
	"testing"

	"github.com/Autumn-27/artex/internal/clash"
)

// clashTestManager 构造一个只带代理池与订阅运行时的 Manager。
// 不碰数据库，因此可以在没有 Postgres 的环境里跑。
func clashTestManager(t *testing.T) *Manager {
	t.Helper()
	m := &Manager{}
	m.proxyPool = &proxyPoolState{}
	m.initClashSubscription()
	t.Cleanup(func() { m.closeClashProxies() })
	return m
}

func clashTestNodes() []clash.Node {
	nodes, err := clash.Parse(`
proxies:
  - name: HK-01
    type: ss
    server: hk.example.com
    port: 8388
    cipher: aes-256-gcm
    password: secret
  - name: JP-01
    type: trojan
    server: jp.example.com
    port: 443
    password: tjpass
  - name: Bad
    type: hysteria2
    server: bad.example.com
    port: 443
`)
	if err != nil {
		panic(err)
	}
	return nodes
}

// TestApplyClashNodesRegistersPoolEntries 验证订阅节点被注册进代理池，
// 且不可用节点不会进池。
func TestApplyClashNodesRegistersPoolEntries(t *testing.T) {
	m := clashTestManager(t)
	if err := m.applyClashNodes(clashTestNodes()); err != nil {
		t.Fatalf("applyClashNodes 失败: %v", err)
	}

	entries := m.proxyPoolEntries()
	if len(entries) != 2 {
		t.Fatalf("期望 2 个池条目（不可用节点不应进池），得到 %d: %+v", len(entries), entries)
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.ID, clashEntryPrefix) {
			t.Fatalf("条目 ID 应带订阅前缀: %q", e.ID)
		}
		// 本地监听必须真的起来了，端口不能是 0。
		if !strings.HasPrefix(e.RawURL, "http://127.0.0.1:") {
			t.Fatalf("条目应指向本地监听，得到 %q", e.RawURL)
		}
		if strings.HasSuffix(e.RawURL, ":0") {
			t.Fatalf("本地监听端口无效: %q", e.RawURL)
		}
		if !e.Enabled {
			t.Fatalf("新条目应默认启用: %+v", e)
		}
	}

	// 订阅节点列表必须包含不可用节点，让界面能说明原因。
	m.clashSub.mu.Lock()
	total := len(m.clashSub.nodes)
	unsupported := 0
	for _, n := range m.clashSub.nodes {
		if !n.Supported() {
			unsupported++
		}
	}
	m.clashSub.mu.Unlock()
	if total != 3 || unsupported != 1 {
		t.Fatalf("应保留 3 个节点（含 1 个不可用），得到 total=%d unsupported=%d", total, unsupported)
	}

	// 自动优选：应已选出一个活动节点。
	if active := m.proxyPoolActiveID(); !strings.HasPrefix(active, clashEntryPrefix) {
		t.Fatalf("应自动选中一个订阅节点，得到 %q", active)
	}
}

// TestApplyClashNodesPreservesStateAcrossRefresh 验证订阅刷新时，
// 同一节点保留健康状态与用户的手动开关。
func TestApplyClashNodesPreservesStateAcrossRefresh(t *testing.T) {
	m := clashTestManager(t)
	if err := m.applyClashNodes(clashTestNodes()); err != nil {
		t.Fatalf("首次同步失败: %v", err)
	}
	entries := m.proxyPoolEntries()
	target := entries[0].ID

	// 模拟：用户手动停用该节点，且探测已得出健康状态与出口 IP。
	m.proxyPool.mu.Lock()
	for i := range m.proxyPool.entries {
		if m.proxyPool.entries[i].ID == target {
			m.proxyPool.entries[i].Enabled = false
			m.proxyPool.entries[i].Health = "disabled"
			m.proxyPool.entries[i].EgressIP = "203.0.113.9"
			m.proxyPool.entries[i].LatencyMS = 42
		}
	}
	m.proxyPool.mu.Unlock()

	// 再次同步（订阅内容不变）。
	if err := m.applyClashNodes(clashTestNodes()); err != nil {
		t.Fatalf("二次同步失败: %v", err)
	}

	m.proxyPool.mu.Lock()
	defer m.proxyPool.mu.Unlock()
	for _, e := range m.proxyPool.entries {
		if e.ID != target {
			continue
		}
		if e.Enabled {
			t.Fatal("用户手动停用的节点在刷新后被重新启用")
		}
		if e.EgressIP != "203.0.113.9" || e.LatencyMS != 42 {
			t.Fatalf("刷新后丢失了探测结果: ip=%q latency=%d", e.EgressIP, e.LatencyMS)
		}
		return
	}
	t.Fatalf("节点 %q 在刷新后消失了", target)
}

// TestApplyClashNodesRemovesVanishedNodes 验证订阅里消失的节点会从池中摘除，
// 且其本地监听被关闭。
func TestApplyClashNodesRemovesVanishedNodes(t *testing.T) {
	m := clashTestManager(t)
	if err := m.applyClashNodes(clashTestNodes()); err != nil {
		t.Fatalf("首次同步失败: %v", err)
	}
	if got := len(m.proxyPoolEntries()); got != 2 {
		t.Fatalf("首次同步应有 2 个条目，得到 %d", got)
	}

	// 第二次订阅只剩一个节点。
	remaining := clashTestNodes()[:1]
	if err := m.applyClashNodes(remaining); err != nil {
		t.Fatalf("二次同步失败: %v", err)
	}
	if got := len(m.proxyPoolEntries()); got != 1 {
		t.Fatalf("消失的节点应被移除，期望 1 个条目，得到 %d", got)
	}

	m.clashSub.mu.Lock()
	proxies := len(m.clashSub.proxies)
	m.clashSub.mu.Unlock()
	if proxies != 1 {
		t.Fatalf("消失节点的本地监听应被关闭，期望 1 个存活，得到 %d", proxies)
	}
}

// TestApplyClashNodesKeepsManualEntries 验证订阅节点不会挤掉用户手工添加的条目。
func TestApplyClashNodesKeepsManualEntries(t *testing.T) {
	m := clashTestManager(t)
	m.proxyPool.entries = []proxyPoolEntry{{
		ProxyPoolEntry: ProxyPoolEntry{ID: "manual-1", URL: "http://127.0.0.1:1080", Enabled: true, Health: "healthy"},
		RawURL:         "http://127.0.0.1:1080",
	}}
	if err := m.applyClashNodes(clashTestNodes()); err != nil {
		t.Fatalf("同步失败: %v", err)
	}
	entries := m.proxyPoolEntries()
	if len(entries) != 3 {
		t.Fatalf("应保留手工条目并新增 2 个订阅节点，得到 %d", len(entries))
	}
	found := false
	for _, e := range entries {
		if e.ID == "manual-1" {
			found = true
		}
	}
	if !found {
		t.Fatal("手工添加的条目被订阅同步覆盖了")
	}
}

// TestDropStaleClashEntriesClearsDeadPorts 验证重启后持久化的订阅条目被清掉，
// 不会让流量继续指向已关闭的本地端口。
func TestDropStaleClashEntriesClearsDeadPorts(t *testing.T) {
	m := clashTestManager(t)
	m.proxyPool.entries = []proxyPoolEntry{
		{
			ProxyPoolEntry: ProxyPoolEntry{ID: clashEntryPrefix + "deadbeef", URL: "http://127.0.0.1:45678", Enabled: true, Health: "healthy"},
			RawURL:         "http://127.0.0.1:45678",
		},
		{
			ProxyPoolEntry: ProxyPoolEntry{ID: "manual-1", URL: "http://127.0.0.1:1080", Enabled: true, Health: "healthy"},
			RawURL:         "http://127.0.0.1:1080",
		},
	}
	m.proxyPool.active = clashEntryPrefix + "deadbeef"
	m.globalProxy = "http://127.0.0.1:45678"

	m.dropStaleClashEntries()

	entries := m.proxyPoolEntries()
	if len(entries) != 1 || entries[0].ID != "manual-1" {
		t.Fatalf("应只保留手工条目，得到 %+v", entries)
	}
	// 活动路由是订阅条目时必须被摘掉，否则流量会打向死端口。
	if m.proxyPoolActiveID() != "" {
		t.Fatalf("订阅活动条目应被摘掉，得到 %q", m.proxyPoolActiveID())
	}
	if m.GlobalProxy() != "" {
		t.Fatalf("全局代理应被清空，得到 %q", m.GlobalProxy())
	}
}

// TestRemoveClashPoolEntries 验证关闭订阅后节点与监听全部撤掉。
func TestRemoveClashPoolEntries(t *testing.T) {
	m := clashTestManager(t)
	if err := m.applyClashNodes(clashTestNodes()); err != nil {
		t.Fatalf("同步失败: %v", err)
	}
	if err := m.removeClashPoolEntries(); err != nil {
		t.Fatalf("移除失败: %v", err)
	}
	if got := len(m.proxyPoolEntries()); got != 0 {
		t.Fatalf("订阅条目应全部移除，得到 %d", got)
	}
	m.clashSub.mu.Lock()
	proxies := len(m.clashSub.proxies)
	nodes := len(m.clashSub.nodes)
	m.clashSub.mu.Unlock()
	if proxies != 0 {
		t.Fatalf("本地监听应全部关闭，得到 %d", proxies)
	}
	if nodes != 0 {
		t.Fatalf("节点快照应清空，得到 %d", nodes)
	}
}
