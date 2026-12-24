// Package clash 把 Clash 订阅链接变成可直接使用的本地出口代理。
//
// 订阅里的节点大多是 ss / vmess / vless / trojan，它们不是 HTTP/SOCKS5 代理，
// 不能直接喂给 traffic.SetUpstreamProxy。这里为每个受支持的节点在进程内起一个
// 本地 HTTP CONNECT 代理（127.0.0.1 随机端口），由它把流量按节点协议拨出去，
// 于是现有代理池的健康检查、失败轮换、定时轮换、按任务路由全部原样复用。
//
// socks5 / http 类型的节点不需要本地监听，直接换算成代理 URL 交给代理池。
package clash

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"net"
	"strconv"
	"strings"
)

// Node 是一个归一化后的订阅节点。字段命名沿用 Clash 配置里的写法，
// 这样解析器与 UI 展示都不需要再做一次映射。
type Node struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Server string `json:"server"`
	Port   int    `json:"port"`

	// ss / trojan
	Cipher   string `json:"cipher,omitempty"`
	Password string `json:"password,omitempty"`

	// vmess / vless
	UUID    string `json:"uuid,omitempty"`
	AlterID int    `json:"alter_id,omitempty"`
	// VMess 的加密方式（auto / aes-128-gcm / chacha20-poly1305 / none）。
	Security string `json:"security,omitempty"`
	// VLESS 的流控（xtls-rprx-vision 等）。仅空值受支持。
	Flow string `json:"flow,omitempty"`

	// socks5 / http
	Username string `json:"username,omitempty"`

	// 传输层
	Network    string            `json:"network,omitempty"` // tcp / ws / grpc / httpupgrade
	TLS        bool              `json:"tls,omitempty"`
	SNI        string            `json:"sni,omitempty"`
	SkipVerify bool              `json:"skip_verify,omitempty"`
	ALPN       []string          `json:"alpn,omitempty"`
	WSPath     string            `json:"ws_path,omitempty"`
	WSHeaders  map[string]string `json:"ws_headers,omitempty"`
	// Fingerprint 是 Clash 的 client-fingerprint 字段（chrome / safari / ios /
	// firefox / edge / android / random 等）。服务端常据 TLS 握手指纹判断是否为
	// 真实浏览器，标准库 crypto/tls 的指纹会被直接拒绝（表现为握手后立刻断连）。
	Fingerprint string `json:"fingerprint,omitempty"`

	// reality 传输（vless 常用）。需要 uTLS 指纹配合，由 sing-box 实现。
	RealityEnabled   bool   `json:"reality_enabled,omitempty"`
	RealityPublicKey string `json:"reality_public_key,omitempty"`
	RealityShortID   string `json:"reality_short_id,omitempty"`

	// GRPCServiceName 是 grpc 传输的服务名。
	GRPCServiceName string `json:"grpc_service_name,omitempty"`

	// Unsupported 非空表示这个节点无法使用（协议未实现、缺关键字段等），
	// 原因原样展示给用户，不做静默丢弃。
	Unsupported string `json:"unsupported,omitempty"`
}

// supportedTypes 是本实现能拨出去的节点类型。
// 协议实现全部委托给 sing-box，因此覆盖它的全部主流协议。
var supportedTypes = map[string]bool{
	"ss":        true,
	"vmess":     true,
	"vless":     true,
	"trojan":    true,
	"hysteria2": true,
	"anytls":    true,
	"socks5":    true,
	"http":      true,
}

// Normalize 补全默认值并判定节点是否可用。解析器对每个节点调用一次，
// 不可用的节点保留在列表里（带 Unsupported 原因），由前端展示。
func (n *Node) Normalize() {
	n.Name = strings.TrimSpace(n.Name)
	n.Type = strings.ToLower(strings.TrimSpace(n.Type))
	n.Server = strings.TrimSpace(n.Server)
	n.Network = strings.ToLower(strings.TrimSpace(n.Network))
	if n.Network == "" {
		n.Network = "tcp"
	}
	if n.SNI == "" {
		n.SNI = n.Server
	}
	if n.Type == "vmess" && n.Security == "" {
		n.Security = "auto"
	}
	// trojan 协议规定跑在 TLS 之上。Clash 配置里通常不写 tls 字段，
	// 所以这里按协议补上，而不是把节点判为不可用。
	// anytls 同理：它的握手同样依赖 TLS。
	if n.Type == "trojan" || n.Type == "anytls" {
		n.TLS = true
	}

	if n.Unsupported != "" {
		return
	}
	if !supportedTypes[n.Type] {
		n.Unsupported = fmt.Sprintf("暂不支持的协议 %q", n.Type)
		return
	}
	if n.Server == "" {
		n.Unsupported = "缺少服务器地址"
		return
	}
	if n.Port <= 0 || n.Port > 65535 {
		n.Unsupported = fmt.Sprintf("端口 %d 非法", n.Port)
		return
	}
	switch n.Network {
	case "tcp", "ws", "grpc", "httpupgrade":
	default:
		n.Unsupported = fmt.Sprintf("暂不支持的传输层 %q（仅支持 tcp / ws / grpc / httpupgrade）", n.Network)
		return
	}
	switch n.Type {
	case "ss":
		if n.Cipher == "" {
			n.Unsupported = "缺少加密方式 cipher"
		} else if !ssCipherSupported(n.Cipher) {
			n.Unsupported = fmt.Sprintf("暂不支持的加密方式 %q", n.Cipher)
		} else if n.Password == "" {
			n.Unsupported = "缺少密码"
		}
	case "vmess":
		if n.UUID == "" {
			n.Unsupported = "缺少 uuid"
		}
	case "vless":
		if n.UUID == "" {
			n.Unsupported = "缺少 uuid"
		} else if n.RealityEnabled && n.RealityPublicKey == "" {
			n.Unsupported = "reality 节点缺少 public-key"
		}
	case "trojan", "hysteria2", "anytls":
		if n.Password == "" {
			n.Unsupported = "缺少密码"
		}
	}
}

// Supported 报告节点能否被本实现拨出去。
func (n *Node) Supported() bool { return n.Unsupported == "" }

// Key 返回节点的稳定标识。同一节点在多次订阅刷新之间必须得到同一个 Key，
// 代理池才能保留它已有的健康状态、延迟与出口 IP，而不是每次刷新都当作新节点。
func (n *Node) Key() string {
	var sb strings.Builder
	sb.WriteString(n.Type)
	sb.WriteByte('|')
	sb.WriteString(strings.ToLower(n.Server))
	sb.WriteByte('|')
	sb.WriteString(strconv.Itoa(n.Port))
	sb.WriteByte('|')
	sb.WriteString(n.Cipher)
	sb.WriteByte('|')
	sb.WriteString(n.UUID)
	sb.WriteByte('|')
	sb.WriteString(n.Username)
	sb.WriteByte('|')
	sb.WriteString(n.Network)
	sb.WriteByte('|')
	sb.WriteString(n.WSPath)
	sb.WriteByte('|')
	sb.WriteString(n.SNI)
	if n.TLS {
		sb.WriteString("|tls")
	}
	// 密码不直接进 Key：同一节点换密码应当被视为新节点，但 Key 本身会随
	// 订阅链接一起持久化，明文密码落库没有必要。
	sum := sha1.Sum([]byte(sb.String() + "|" + n.Password))
	return hex.EncodeToString(sum[:8])
}

// Address 返回节点服务器的 host:port。
func (n *Node) Address() string {
	return net.JoinHostPort(n.Server, strconv.Itoa(n.Port))
}

// DirectProxyURL 返回该节点可以直接作为 HTTP/SOCKS5 上游使用的 URL。
// 只有 socks5 / http 类型的节点有值；其余协议必须走本地监听。
func (n *Node) DirectProxyURL() string {
	if !n.Supported() {
		return ""
	}
	switch n.Type {
	case "socks5", "http":
	default:
		return ""
	}
	scheme := n.Type
	if n.Type == "http" && n.TLS {
		scheme = "https"
	}
	host := n.Address()
	if n.Username != "" {
		user := n.Username
		if n.Password != "" {
			user += ":" + n.Password
		}
		host = user + "@" + host
	}
	return scheme + "://" + host
}

// needsLocalProxy 报告该节点是否必须在进程内起本地代理。
func (n *Node) needsLocalProxy() bool {
	if !n.Supported() {
		return false
	}
	return n.Type != "socks5" && n.Type != "http"
}

// Summary 是给 UI / 日志看的一行描述，不含任何凭据。
func (n *Node) Summary() string {
	name := n.Name
	if name == "" {
		name = n.Address()
	}
	extra := n.Network
	if n.TLS {
		extra += "+tls"
	}
	return fmt.Sprintf("%s [%s %s]", name, n.Type, extra)
}
