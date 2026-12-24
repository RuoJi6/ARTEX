package clash

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestParseClashYAML(t *testing.T) {
	body := `
port: 7890
proxies:
  - name: "香港 01"
    type: ss
    server: hk.example.com
    port: 8388
    cipher: aes-256-gcm
    password: secret
  - name: "日本 ws"
    type: vmess
    server: jp.example.com
    port: 443
    uuid: 11111111-2222-3333-4444-555555555555
    alterId: 0
    cipher: auto
    tls: true
    servername: jp.example.com
    network: ws
    ws-opts:
      path: /ray
      headers:
        Host: cdn.example.com
  - name: "trojan"
    type: trojan
    server: tj.example.com
    port: 443
    password: tjpass
    sni: tj.example.com
  - name: "unsupported"
    type: hysteria2
    server: hy.example.com
    port: 443
`
	nodes, err := Parse(body)
	if err != nil {
		t.Fatalf("Parse 失败: %v", err)
	}
	if len(nodes) != 4 {
		t.Fatalf("期望 4 个节点，得到 %d", len(nodes))
	}

	ss := nodes[0]
	if !ss.Supported() {
		t.Fatalf("ss 节点应当可用: %s", ss.Unsupported)
	}
	if ss.Type != "ss" || ss.Cipher != "aes-256-gcm" || ss.Password != "secret" || ss.Port != 8388 {
		t.Fatalf("ss 节点解析错误: %+v", ss)
	}

	vm := nodes[1]
	if !vm.Supported() {
		t.Fatalf("vmess 节点应当可用: %s", vm.Unsupported)
	}
	if !vm.TLS || vm.Network != "ws" || vm.WSPath != "/ray" {
		t.Fatalf("vmess 传输层解析错误: %+v", vm)
	}
	if vm.WSHeaders["Host"] != "cdn.example.com" {
		t.Fatalf("ws headers 解析错误: %+v", vm.WSHeaders)
	}
	if vm.Security != "auto" {
		t.Fatalf("vmess security 应为 auto，得到 %q", vm.Security)
	}

	tj := nodes[2]
	if !tj.Supported() || !tj.TLS || tj.SNI != "tj.example.com" {
		t.Fatalf("trojan 节点解析错误: %+v", tj)
	}

	// hysteria2 现已由 sing-box 支持，但这个节点缺密码，必须被判为不可用
	// 并保留在列表里——不能被静默丢弃。
	if nodes[3].Supported() {
		t.Fatal("缺密码的 hysteria2 不应被判为可用")
	}
	if !strings.Contains(nodes[3].Unsupported, "密码") {
		t.Fatalf("不可用原因应点名缺失字段，得到 %q", nodes[3].Unsupported)
	}
}

func TestParseBase64Subscription(t *testing.T) {
	links := strings.Join([]string{
		"ss://" + base64.StdEncoding.EncodeToString([]byte("aes-128-gcm:pw@1.2.3.4:8388")) + "#SS-Node",
		"trojan://tjpass@tj.example.com:443?sni=tj.example.com#Trojan-Node",
	}, "\n")
	body := base64.StdEncoding.EncodeToString([]byte(links))

	nodes, err := Parse(body)
	if err != nil {
		t.Fatalf("Parse 失败: %v", err)
	}
	if len(nodes) != 2 {
		t.Fatalf("期望 2 个节点，得到 %d: %+v", len(nodes), nodes)
	}
	if nodes[0].Type != "ss" || nodes[0].Server != "1.2.3.4" || nodes[0].Port != 8388 {
		t.Fatalf("ss 链接解析错误: %+v", nodes[0])
	}
	if nodes[0].Cipher != "aes-128-gcm" || nodes[0].Password != "pw" {
		t.Fatalf("ss 凭据解析错误: %+v", nodes[0])
	}
	if nodes[0].Name != "SS-Node" {
		t.Fatalf("ss 名称解析错误: %q", nodes[0].Name)
	}
	if nodes[1].Type != "trojan" || !nodes[1].Supported() {
		t.Fatalf("trojan 链接解析错误: %+v", nodes[1])
	}
}

func TestParseVMessShareLink(t *testing.T) {
	payload := `{"v":"2","ps":"VM","add":"v.example.com","port":"443","id":"11111111-2222-3333-4444-555555555555","aid":"0","scy":"auto","net":"ws","tls":"tls","host":"cdn.example.com","path":"/p"}`
	link := "vmess://" + base64.StdEncoding.EncodeToString([]byte(payload))

	nodes, err := Parse(link)
	if err != nil {
		t.Fatalf("Parse 失败: %v", err)
	}
	if len(nodes) != 1 {
		t.Fatalf("期望 1 个节点，得到 %d", len(nodes))
	}
	n := nodes[0]
	if !n.Supported() {
		t.Fatalf("vmess 节点应当可用: %s", n.Unsupported)
	}
	// 端口在 JSON 里是字符串，必须被宽松解析。
	if n.Port != 443 {
		t.Fatalf("端口应解析为 443，得到 %d", n.Port)
	}
	if n.Network != "ws" || !n.TLS || n.WSPath != "/p" {
		t.Fatalf("vmess 传输层解析错误: %+v", n)
	}
	if n.WSHeaders["Host"] != "cdn.example.com" {
		t.Fatalf("vmess host 头解析错误: %+v", n.WSHeaders)
	}
}

func TestNodeKeyIsStable(t *testing.T) {
	body := `
proxies:
  - name: A
    type: ss
    server: hk.example.com
    port: 8388
    cipher: aes-256-gcm
    password: secret
`
	first, err := Parse(body)
	if err != nil {
		t.Fatalf("Parse 失败: %v", err)
	}
	second, err := Parse(body)
	if err != nil {
		t.Fatalf("Parse 失败: %v", err)
	}
	// 订阅刷新后同一节点的 Key 必须不变，代理池才能保留健康状态。
	if first[0].Key() != second[0].Key() {
		t.Fatalf("同一节点两次解析的 Key 不一致: %s vs %s", first[0].Key(), second[0].Key())
	}

	// 换密码必须得到不同的 Key。
	other := first[0]
	other.Password = "changed"
	if other.Key() == first[0].Key() {
		t.Fatal("换密码后 Key 应当变化")
	}
}

func TestDirectProxyURL(t *testing.T) {
	n := Node{Type: "socks5", Server: "1.2.3.4", Port: 1080, Username: "u", Password: "p"}
	n.Normalize()
	if !n.Supported() {
		t.Fatalf("socks5 节点应当可用: %s", n.Unsupported)
	}
	if got := n.DirectProxyURL(); got != "socks5://u:p@1.2.3.4:1080" {
		t.Fatalf("socks5 直连 URL 错误: %q", got)
	}
	if n.needsLocalProxy() {
		t.Fatal("socks5 节点不需要本地监听")
	}

	ss := Node{Type: "ss", Server: "1.2.3.4", Port: 8388, Cipher: "aes-256-gcm", Password: "x"}
	ss.Normalize()
	if got := ss.DirectProxyURL(); got != "" {
		t.Fatalf("ss 节点不应有直连 URL，得到 %q", got)
	}
	if !ss.needsLocalProxy() {
		t.Fatal("ss 节点必须走本地监听")
	}
}

func TestNormalizeRejectsBadNodes(t *testing.T) {
	cases := []struct {
		name string
		node Node
		want string
	}{
		{"缺服务器", Node{Type: "ss", Port: 1, Cipher: "aes-256-gcm", Password: "p"}, "服务器"},
		{"端口非法", Node{Type: "ss", Server: "a", Port: 70000, Cipher: "aes-256-gcm", Password: "p"}, "端口"},
		{"ss 缺密码", Node{Type: "ss", Server: "a", Port: 1, Cipher: "aes-256-gcm"}, "密码"},
		{"ss 加密不支持", Node{Type: "ss", Server: "a", Port: 1, Cipher: "nope", Password: "p"}, "加密方式"},
		{"vless 缺 uuid", Node{Type: "vless", Server: "a", Port: 1}, "uuid"},
		{"reality 缺公钥", Node{Type: "vless", Server: "a", Port: 1, UUID: "u", RealityEnabled: true}, "public-key"},
		{"传输层不支持", Node{Type: "trojan", Server: "a", Port: 1, Password: "p", Network: "quic"}, "传输层"},
		{"协议不支持", Node{Type: "tuic", Server: "a", Port: 1, Password: "p"}, "协议"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n := tc.node
			n.Normalize()
			if n.Supported() {
				t.Fatalf("应当被判为不可用")
			}
			if !strings.Contains(n.Unsupported, tc.want) {
				t.Fatalf("原因应包含 %q，得到 %q", tc.want, n.Unsupported)
			}
		})
	}
}

// TestNormalizeAcceptsPreviouslyUnsupported 锁定 sing-box 接管后新增的能力：
// vision 流控、reality、grpc、hysteria2 都不再被误判为不可用。
func TestNormalizeAcceptsPreviouslyUnsupported(t *testing.T) {
	cases := []struct {
		name string
		node Node
	}{
		{"vless vision 流控", Node{Type: "vless", Server: "a", Port: 443, UUID: "u", Flow: "xtls-rprx-vision"}},
		{"vless reality", Node{Type: "vless", Server: "a", Port: 443, UUID: "u",
			RealityEnabled: true, RealityPublicKey: "pk", RealityShortID: "sid"}},
		{"grpc 传输", Node{Type: "trojan", Server: "a", Port: 443, Password: "p", Network: "grpc"}},
		{"hysteria2", Node{Type: "hysteria2", Server: "a", Port: 443, Password: "p"}},
		{"anytls", Node{Type: "anytls", Server: "a", Port: 443, Password: "p"}},
		{"httpupgrade 传输", Node{Type: "vmess", Server: "a", Port: 443, UUID: "u", Network: "httpupgrade"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n := tc.node
			n.Normalize()
			if !n.Supported() {
				t.Fatalf("应当可用，却被判为: %s", n.Unsupported)
			}
		})
	}
}

// TestAnyTLSParsedFromYAML 锁定 anytls 的字段映射：
// 它跑在 TLS 之上，且带 client-fingerprint 与 alpn。
func TestAnyTLSParsedFromYAML(t *testing.T) {
	nodes, err := Parse(`
proxies:
  - { name: 'HK Any', type: anytls, server: 1.2.3.4, port: 16000, password: pw, client-fingerprint: chrome, alpn: [h2, http/1.1], sni: appldnld.apple.com, skip-cert-verify: true }
`)
	if err != nil {
		t.Fatalf("Parse 失败: %v", err)
	}
	if len(nodes) != 1 {
		t.Fatalf("期望 1 个节点，得到 %d", len(nodes))
	}
	n := nodes[0]
	if !n.Supported() {
		t.Fatalf("anytls 节点应当可用: %s", n.Unsupported)
	}
	// anytls 依赖 TLS，配置里没写 tls 字段也必须补上。
	if !n.TLS {
		t.Fatal("anytls 应自动启用 TLS")
	}
	if n.Password != "pw" || n.SNI != "appldnld.apple.com" {
		t.Fatalf("anytls 字段解析错误: %+v", n)
	}
	if n.Fingerprint != "chrome" {
		t.Fatalf("client-fingerprint 应解析为 chrome，得到 %q", n.Fingerprint)
	}
	if len(n.ALPN) != 2 || n.ALPN[0] != "h2" {
		t.Fatalf("alpn 解析错误: %+v", n.ALPN)
	}
	if !n.SkipVerify {
		t.Fatal("skip-cert-verify 应解析为 true")
	}
}

func TestParseRejectsGarbage(t *testing.T) {
	if _, err := Parse("   "); err == nil {
		t.Fatal("空内容应当报错")
	}
	if _, err := Parse("这不是订阅也不是链接"); err == nil {
		t.Fatal("无法识别的内容应当报错")
	}
}
