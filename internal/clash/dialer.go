package clash

// dialer.go —— 把归一化节点翻译成 sing-box 出站，由 sing-box 负责协议实现。
//
// 协议细节（vmess/vless 握手、reality 密钥交换、uTLS 指纹伪装、hysteria2 的
// QUIC 传输等）全部交给 sing-box —— 它是这些协议事实上的参考实现。手写一遍
// 既容易出错，也追不上协议演进；实测手写实现连不通订阅里的 reality 节点。
// 这里只负责把订阅字段映射成 sing-box 的 option 结构。

import (
	"context"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-box/protocol/anytls"
	"github.com/sagernet/sing-box/protocol/hysteria2"
	"github.com/sagernet/sing-box/protocol/shadowsocks"
	"github.com/sagernet/sing-box/protocol/trojan"
	"github.com/sagernet/sing-box/protocol/vless"
	"github.com/sagernet/sing-box/protocol/vmess"
	"github.com/sagernet/sing/common/json/badoption"
	M "github.com/sagernet/sing/common/metadata"
	"github.com/sagernet/sing/common/network"
)

// dialTimeout 是与节点服务器建立连接的超时。
const dialTimeout = 15 * time.Second

// Dialer 把"拨到目标地址"这件事抽象出来，本地代理监听只需要拿到它。
type Dialer interface {
	// DialContext 建立一条到 target（host:port）的 TCP 连接。
	DialContext(ctx context.Context, network, target string) (net.Conn, error)
}

// singBoxDialer 包装 sing-box 出站。
type singBoxDialer struct {
	outbound adapter.Outbound
	scope    *adapter.Scope
}

// Close 释放出站持有的资源（连接池、QUIC 会话等）。
func (d *singBoxDialer) Close() error {
	if d == nil || d.scope == nil {
		return nil
	}
	return d.scope.Close()
}

// DialContext 通过 sing-box 出站拨号。
func (d *singBoxDialer) DialContext(ctx context.Context, netName, target string) (net.Conn, error) {
	if netName != "tcp" && netName != "tcp4" && netName != "tcp6" {
		return nil, fmt.Errorf("不支持的网络类型 %q（仅支持 tcp）", netName)
	}
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	return d.outbound.DialContext(ctx, network.NetworkTCP, M.ParseSocksaddr(target))
}

// NewDialer 为节点构造拨号器。节点不可用时返回错误。
func NewDialer(n *Node) (Dialer, error) {
	if !n.Supported() {
		return nil, fmt.Errorf("节点不可用: %s", n.Unsupported)
	}
	ctx := newSingBoxContext()
	logger := log.NewNOPFactory().Logger()
	tag := n.Key()

	var (
		outbound adapter.Outbound
		err      error
	)
	switch n.Type {
	case "ss":
		outbound, err = shadowsocks.NewOutbound(ctx, nil, logger, tag, option.ShadowsocksOutboundOptions{
			DialerOptions: dialerOptions(),
			ServerOptions: serverOptions(n),
			Method:        n.Cipher,
			Password:      n.Password,
		})
	case "vmess":
		outbound, err = vmess.NewOutbound(ctx, nil, logger, tag, option.VMessOutboundOptions{
			DialerOptions: dialerOptions(),
			ServerOptions: serverOptions(n),
			UUID:          n.UUID,
			Security:      n.Security,
			AlterId:       n.AlterID,
			OutboundTLSOptionsContainer: option.OutboundTLSOptionsContainer{
				TLS: tlsOptions(n),
			},
			Transport: transportOptions(n),
		})
	case "vless":
		outbound, err = vless.NewOutbound(ctx, nil, logger, tag, option.VLESSOutboundOptions{
			DialerOptions: dialerOptions(),
			ServerOptions: serverOptions(n),
			UUID:          n.UUID,
			Flow:          n.Flow,
			OutboundTLSOptionsContainer: option.OutboundTLSOptionsContainer{
				TLS: tlsOptions(n),
			},
			Transport: transportOptions(n),
		})
	case "trojan":
		outbound, err = trojan.NewOutbound(ctx, nil, logger, tag, option.TrojanOutboundOptions{
			DialerOptions: dialerOptions(),
			ServerOptions: serverOptions(n),
			Password:      n.Password,
			OutboundTLSOptionsContainer: option.OutboundTLSOptionsContainer{
				TLS: tlsOptions(n),
			},
			Transport: transportOptions(n),
		})
	case "hysteria2":
		outbound, err = hysteria2.NewOutbound(ctx, nil, logger, tag, option.Hysteria2OutboundOptions{
			DialerOptions: dialerOptions(),
			ServerOptions: serverOptions(n),
			Password:      n.Password,
			OutboundTLSOptionsContainer: option.OutboundTLSOptionsContainer{
				TLS: tlsOptions(n),
			},
		})
	case "anytls":
		outbound, err = anytls.NewOutbound(ctx, nil, logger, tag, option.AnyTLSOutboundOptions{
			DialerOptions: dialerOptions(),
			ServerOptions: serverOptions(n),
			Password:      n.Password,
			OutboundTLSOptionsContainer: option.OutboundTLSOptionsContainer{
				TLS: tlsOptions(n),
			},
		})
	default:
		return nil, fmt.Errorf("协议 %q 不需要本地拨号器", n.Type)
	}
	if err != nil {
		return nil, fmt.Errorf("%s 出站初始化失败: %w", n.Type, err)
	}

	// sing-box 出站必须走完生命周期才可用：anytls 在 Start 里才创建会话客户端，
	// 跳过就会在首次拨号时空指针 panic。四个阶段都要走。
	//
	// adapter.Outbound 接口本身不含 Start，需断言为 Lifecycle。
	lifecycle, ok := outbound.(adapter.Lifecycle)
	if !ok {
		return nil, fmt.Errorf("%s 出站未实现生命周期接口", n.Type)
	}
	scope := adapter.NewScope(ctx, logger)
	for _, stage := range adapter.ListStartStages {
		if err := lifecycle.Start(stage, scope); err != nil {
			_ = scope.Close()
			return nil, fmt.Errorf("%s 出站启动失败(%s): %w", n.Type, stage, err)
		}
	}
	return &singBoxDialer{outbound: outbound, scope: scope}, nil
}

func dialerOptions() option.DialerOptions {
	return option.DialerOptions{
		AbstractDialerOptions: option.AbstractDialerOptions{
			ConnectTimeout: badoption.Duration(dialTimeout),
		},
	}
}

func serverOptions(n *Node) option.ServerOptions {
	return option.ServerOptions{
		Server:     n.Server,
		ServerPort: uint16(n.Port),
	}
}

// tlsOptions 把节点的 TLS / reality / 指纹配置映射成 sing-box 的结构。
//
// reality 必须与 uTLS 指纹同时启用：服务端靠 ClientHello 指纹识别真实浏览器，
// 标准库 crypto/tls 的指纹会被直接拒绝（表现为握手成功但紧接着断连）。
func tlsOptions(n *Node) *option.OutboundTLSOptions {
	if !n.TLS && !n.RealityEnabled {
		return nil
	}
	out := &option.OutboundTLSOptions{
		Enabled:    true,
		ServerName: n.SNI,
		Insecure:   n.SkipVerify,
	}
	if len(n.ALPN) > 0 {
		out.ALPN = badoption.Listable[string](n.ALPN)
	}
	if fp := strings.ToLower(strings.TrimSpace(n.Fingerprint)); fp != "" {
		out.UTLS = &option.OutboundUTLSOptions{
			Enabled:     true,
			Fingerprint: fp,
		}
	}
	if n.RealityEnabled {
		out.Reality = &option.OutboundRealityOptions{
			Enabled:   true,
			PublicKey: n.RealityPublicKey,
			ShortID:   n.RealityShortID,
		}
		if out.ServerName == "" {
			out.ServerName = n.Server
		}
	}
	return out
}

// transportOptions 把 Clash 的 network 字段映射成 sing-box 的 V2Ray 传输层。
// 返回 nil 表示走裸 TCP。
func transportOptions(n *Node) *option.V2RayTransportOptions {
	switch strings.ToLower(strings.TrimSpace(n.Network)) {
	case "", "tcp":
		return nil
	case "ws":
		ws := option.V2RayWebsocketOptions{Path: n.WSPath}
		if len(n.WSHeaders) > 0 {
			ws.Headers = buildHTTPHeader(n.WSHeaders)
		}
		return &option.V2RayTransportOptions{
			Type:             "ws",
			WebsocketOptions: ws,
		}
	case "grpc":
		return &option.V2RayTransportOptions{
			Type: "grpc",
			GRPCOptions: option.V2RayGRPCOptions{
				ServiceName: n.GRPCServiceName,
			},
		}
	case "httpupgrade":
		return &option.V2RayTransportOptions{
			Type: "httpupgrade",
			HTTPUpgradeOptions: option.V2RayHTTPUpgradeOptions{
				Host: n.WSHeaders["Host"],
				Path: n.WSPath,
			},
		}
	default:
		// Normalize 已经拦掉了不认识的传输层，这里不会走到。
		return nil
	}
}

// buildHTTPHeader 把订阅里的单值 header 映射转成 sing-box 的多值结构。
func buildHTTPHeader(in map[string]string) badoption.HTTPHeader {
	out := make(badoption.HTTPHeader, len(in))
	for k, v := range in {
		out[k] = badoption.Listable[string]{v}
	}
	return out
}

// ssCipherSupported 判断 shadowsocks 加密方式是否被 sing-box 支持。
// 与 sing-box option 里的 method 枚举保持一致，避免复制清单漏项。
func ssCipherSupported(cipher string) bool {
	cipher = strings.ToLower(strings.TrimSpace(cipher))
	for _, name := range []string{
		"none",
		"aes-128-gcm", "aes-192-gcm", "aes-256-gcm",
		"chacha20-ietf-poly1305", "xchacha20-ietf-poly1305",
		"2022-blake3-aes-128-gcm", "2022-blake3-aes-256-gcm", "2022-blake3-chacha20-poly1305",
		"aes-128-ctr", "aes-192-ctr", "aes-256-ctr",
		"aes-128-cfb", "aes-192-cfb", "aes-256-cfb",
		"rc4-md5", "chacha20-ietf", "xchacha20",
	} {
		if name == cipher {
			return true
		}
	}
	return false
}
