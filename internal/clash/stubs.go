package clash

// stubs.go —— sing-box 运行所需的最小服务桩。
//
// sing-box 的出站在初始化时会从 context 里取 NetworkManager / DNSTransportManager，
// 取不到就 panic。这些接口方法很多，但我们的用法只涉及"默认直连、默认 DNS"，
// 因此这里实现一个不做任何特殊事的最小版本：
//   - 不接管路由、不建 TUN、不监控网卡；
//   - DNS 交给系统解析（节点地址本身就是域名，由 net.Dialer 解析）。

import (
	"context"
	"net"
	"net/netip"

	"github.com/miekg/dns"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/dialer"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-tun"
	"github.com/sagernet/sing/common/control"
	"github.com/sagernet/sing/service"
)

// newSingBoxContext 返回注入了必需服务的 context。
func newSingBoxContext() context.Context {
	ctx := context.Background()
	ctx = service.ContextWithDefaultRegistry(ctx)
	ctx = service.ContextWith[adapter.NetworkManager](ctx, (*stubNetworkManager)(nil))
	ctx = service.ContextWith[adapter.DNSTransportManager](ctx, (*stubDNSTransportManager)(nil))
	ctx = service.ContextWith[adapter.DNSRouter](ctx, (*stubDNSRouter)(nil))
	return ctx
}

// stubDNSRouter 用系统解析器回答域名查询。
//
// sing-box 的拨号器遇到域名目标会调 router.Lookup；不给它就会 panic。
// 我们不建自己的 DNS 栈（那需要完整的 DNS 传输配置），直接用 net.Resolver，
// 语义上等价于"按系统默认方式解析节点域名"。
type stubDNSRouter struct{}

var _ adapter.DNSRouter = (*stubDNSRouter)(nil)

func (*stubDNSRouter) Start(adapter.StartStage, *adapter.Scope) error { return nil }

func (*stubDNSRouter) Exchange(ctx context.Context, message *dns.Msg, _ adapter.DNSQueryOptions) (*dns.Msg, error) {
	// 走 Lookup 路径即可满足拨号需求；裸 Exchange 留给系统解析器兜底。
	resp := new(dns.Msg)
	resp.SetReply(message)
	return resp, nil
}

func (*stubDNSRouter) ExchangeAsync(ctx context.Context, message *dns.Msg, options adapter.DNSQueryOptions, callback func(*dns.Msg, error)) {
	resp, err := (*stubDNSRouter)(nil).Exchange(ctx, message, options)
	callback(resp, err)
}

func (*stubDNSRouter) Lookup(ctx context.Context, domain string, _ adapter.DNSQueryOptions) ([]netip.Addr, error) {
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", domain)
	if err != nil {
		return nil, err
	}
	return addrs, nil
}

// ClearCache 无缓存可清（每次都走系统解析器）。
func (*stubDNSRouter) ClearCache() {}

// LookupReverseMapping 我们不做反向映射，节点出口 IP 探测由上层 HTTP 请求完成。
func (*stubDNSRouter) LookupReverseMapping(netip.Addr) (string, bool) { return "", false }

// LookupECHPublicName 不启用 ECH。
func (*stubDNSRouter) LookupECHPublicName(string) string { return "" }

// ResetNetwork 无状态可重置。
func (*stubDNSRouter) ResetNetwork() {}

// stubNetworkManager 只提供默认值，不做任何网卡/TUN 相关的事。
type stubNetworkManager struct{}

var _ adapter.NetworkManager = (*stubNetworkManager)(nil)

func (*stubNetworkManager) Start(adapter.StartStage, *adapter.Scope) error { return nil }
func (*stubNetworkManager) Initialize([]adapter.RuleSet)                   {}
func (*stubNetworkManager) InterfaceFinder() control.InterfaceFinder       { return nil }
func (*stubNetworkManager) UpdateInterfaces() error                        { return nil }
func (*stubNetworkManager) DefaultNetworkInterface() *adapter.NetworkInterface {
	return nil
}
func (*stubNetworkManager) NetworkInterfaces() []adapter.NetworkInterface { return nil }
func (*stubNetworkManager) NetworkEnvironment() uint64                    { return 0 }
func (*stubNetworkManager) AutoDetectInterface() bool                     { return false }
func (*stubNetworkManager) AutoDetectInterfaceFunc() control.Func         { return nil }
func (*stubNetworkManager) ProtectFunc() control.Func                     { return nil }

// DefaultOptions 返回空选项：不做域名解析策略干预，交给系统解析器。
func (*stubNetworkManager) DefaultOptions() adapter.NetworkOptions {
	return adapter.NetworkOptions{}
}

func (*stubNetworkManager) RegisterAutoRedirectOutputMark(uint32) error { return nil }
func (*stubNetworkManager) AutoRedirectOutputMark() uint32              { return 0 }
func (*stubNetworkManager) AutoRedirectOutputMarkFunc() control.Func    { return nil }
func (*stubNetworkManager) NetworkMonitor() tun.NetworkUpdateMonitor    { return nil }
func (*stubNetworkManager) InterfaceMonitor() tun.DefaultInterfaceMonitor {
	return nil
}
func (*stubNetworkManager) PackageManager() tun.PackageManager { return nil }
func (*stubNetworkManager) NeedWIFIState() bool                { return false }
func (*stubNetworkManager) WIFIState() adapter.WIFIState       { return adapter.WIFIState{} }
func (*stubNetworkManager) UpdateWIFIState(context.Context)    {}
func (*stubNetworkManager) ResetNetwork(context.Context)       {}
func (*stubNetworkManager) FlushSystemDNSCache()               {}

// stubDNSTransportManager 不提供任何 DNS 传输，让拨号走系统解析。
type stubDNSTransportManager struct{}

var _ adapter.DNSTransportManager = (*stubDNSTransportManager)(nil)

func (*stubDNSTransportManager) Start(adapter.StartStage, *adapter.Scope) error { return nil }
func (*stubDNSTransportManager) Transports() []adapter.DNSTransport             { return nil }
func (*stubDNSTransportManager) Transport(string) (adapter.DNSTransport, bool) {
	return nil, false
}
func (*stubDNSTransportManager) Default() adapter.DNSTransport   { return nil }
func (*stubDNSTransportManager) FakeIP() adapter.FakeIPTransport { return nil }
func (*stubDNSTransportManager) Create(context.Context, log.ContextLogger, string, string, any) error {
	return nil
}

// 保留 dialer 引用：sing-box 的拨号器构造路径会用到它，
// 显式导入可避免上游改动后这里出现"未使用"的编译错误被误删。
var _ = dialer.New
