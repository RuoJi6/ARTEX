package clash

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// maxSubscriptionBytes 限制订阅响应体大小。机场订阅通常几十 KB，
// 给到 8MB 足够宽松，同时避免被一个超大响应拖垮内存。
const maxSubscriptionBytes = 8 << 20

// subscriptionTimeout 是拉取订阅的整体超时。订阅服务器在境外时可能较慢，
// 但超过 30 秒基本可以判定不可用。
const subscriptionTimeout = 30 * time.Second

// Fetch 拉取订阅链接并解析出节点列表。
//
// 订阅内容常见三种形态，这里全部兼容：
//  1. Clash YAML 配置（含 proxies: 列表）；
//  2. base64 编码的 YAML；
//  3. base64 或明文的分享链接列表（ss:// vmess:// vless:// trojan://）。
func Fetch(ctx context.Context, rawURL string) ([]Node, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil, errors.New("订阅链接为空")
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("订阅链接不是合法 URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("订阅链接只支持 http / https")
	}
	if u.Host == "" {
		return nil, errors.New("订阅链接缺少主机名")
	}

	ctx, cancel := context.WithTimeout(ctx, subscriptionTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	// 部分订阅服务按 User-Agent 区分 Clash 与通用客户端，返回不同格式。
	req.Header.Set("User-Agent", "Clash.Meta/v1.18.0")
	req.Header.Set("Accept", "*/*")

	// 订阅拉取必须直连：它要走系统出口，不能经过被订阅节点自己（那会成环）。
	client := &http.Client{Timeout: subscriptionTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("拉取订阅失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("订阅服务返回 %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSubscriptionBytes))
	if err != nil {
		return nil, fmt.Errorf("读取订阅内容失败: %w", err)
	}
	return Parse(string(body))
}

// Parse 解析订阅内容。解析失败时返回错误；单个节点格式错误不影响其余节点，
// 坏节点会被标记为 Unsupported 并保留在结果里。
func Parse(body string) ([]Node, error) {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return nil, errors.New("订阅内容为空")
	}

	// 先按 YAML 试。Clash 配置是这里的主路径。
	if nodes, ok := parseYAML(trimmed); ok {
		if len(nodes) == 0 {
			return nil, errors.New("订阅里没有可用节点（proxies 为空）")
		}
		return nodes, nil
	}

	// 再试 base64。订阅服务普遍把分享链接列表 base64 编码后返回。
	decoded, ok := tryBase64(trimmed)
	if !ok {
		decoded = trimmed
	}
	nodes := parseShareLinks(decoded)
	if len(nodes) == 0 {
		return nil, errors.New("无法识别的订阅格式（既不是 Clash YAML，也没有可识别的分享链接）")
	}
	return nodes, nil
}

// clashConfig 只声明我们用得到的字段。yaml.v3 默认忽略未知字段，
// 所以订阅里的 rule-providers / proxy-groups 等都不会导致解析失败。
type clashConfig struct {
	Proxies []map[string]any `yaml:"proxies"`
}

func parseYAML(body string) ([]Node, bool) {
	var cfg clashConfig
	if err := yaml.Unmarshal([]byte(body), &cfg); err != nil {
		return nil, false
	}
	if cfg.Proxies == nil {
		// 可能是 base64 包着的 YAML，解一层再试一次。
		if decoded, ok := tryBase64(body); ok {
			var cfg2 clashConfig
			if err := yaml.Unmarshal([]byte(decoded), &cfg2); err == nil && cfg2.Proxies != nil {
				cfg = cfg2
			} else {
				return nil, false
			}
		} else {
			return nil, false
		}
	}
	nodes := make([]Node, 0, len(cfg.Proxies))
	for _, raw := range cfg.Proxies {
		nodes = append(nodes, nodeFromMap(raw))
	}
	return nodes, true
}

// nodeFromMap 把 Clash 配置里的一个 proxy 条目转成 Node。
// Clash 的字段类型并不严格（端口可能是字符串、布尔可能是 "true"），
// 所以统一走宽松取值函数，取不到就留零值，由 Normalize 判定是否可用。
func nodeFromMap(m map[string]any) Node {
	n := Node{
		Name:        str(m, "name"),
		Type:        str(m, "type"),
		Server:      str(m, "server"),
		Port:        num(m, "port"),
		Cipher:      str(m, "cipher"),
		Password:    str(m, "password"),
		UUID:        str(m, "uuid"),
		AlterID:     num(m, "alterId"),
		Security:    str(m, "cipher"),
		Flow:        str(m, "flow"),
		Username:    str(m, "username"),
		Network:     str(m, "network"),
		TLS:         boolVal(m, "tls"),
		SNI:         firstNonEmpty(str(m, "servername"), str(m, "sni")),
		SkipVerify:  boolVal(m, "skip-cert-verify"),
		Fingerprint: str(m, "client-fingerprint"),
	}
	// vmess 的 cipher 字段在 Clash 里也叫 cipher，但它表示加密方式；
	// ss 的 cipher 是加密算法。两者在 Node 里本来就分属 Security / Cipher，
	// 这里按类型归位即可。
	if n.Type == "vmess" {
		n.Security = str(m, "cipher")
	}
	if n.Type == "ss" && n.Password == "" {
		n.Password = str(m, "password")
	}
	if alpn, ok := m["alpn"]; ok {
		n.ALPN = strSlice(alpn)
	}
	// ws 的路径与请求头在 ws-opts 下；旧版 Clash 直接放在顶层。
	if opts, ok := m["ws-opts"].(map[string]any); ok {
		n.WSPath = str(opts, "path")
		n.WSHeaders = headerMap(opts["headers"])
	}
	if n.WSPath == "" {
		n.WSPath = str(m, "ws-path")
	}
	if len(n.WSHeaders) == 0 {
		n.WSHeaders = headerMap(m["ws-headers"])
	}
	// reality 传输：需要 public-key / short-id，且必须配 uTLS 指纹。
	if ropts, ok := m["reality-opts"].(map[string]any); ok {
		if pk := str(ropts, "public-key"); pk != "" {
			n.RealityEnabled = true
			n.RealityPublicKey = pk
			n.RealityShortID = str(ropts, "short-id")
			// reality 一定跑在 TLS 上，且 SNI 是伪装目标。
			n.TLS = true
		}
	}
	// grpc 传输的服务名。
	if gopts, ok := m["grpc-opts"].(map[string]any); ok {
		n.GRPCServiceName = firstNonEmpty(str(gopts, "grpc-service-name"), str(gopts, "serviceName"))
	}
	// hysteria2 的端口范围（ports / mport）不影响拨号，取 port 即可。
	n.Normalize()
	return n
}

// parseShareLinks 解析分享链接列表。无法识别的行直接跳过。
func parseShareLinks(body string) []Node {
	var nodes []Node
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		if n, ok := parseShareLink(line); ok {
			nodes = append(nodes, n)
		}
	}
	return nodes
}

func parseShareLink(line string) (Node, bool) {
	u, err := url.Parse(line)
	if err != nil {
		return Node{}, false
	}
	switch strings.ToLower(u.Scheme) {
	case "ss":
		return parseSSLink(u, line)
	case "vmess":
		return parseVMessLink(line)
	case "vless":
		return parseVLESSLink(u)
	case "trojan":
		return parseTrojanLink(u)
	default:
		return Node{}, false
	}
}

// parseSSLink 兼容两种 ss 分享格式：
//
//	ss://base64(method:password@host:port)#name        （旧格式，整体 base64）
//	ss://base64(method:password)@host:port#name        （SIP002，userinfo 单独 base64）
//
// 两种格式的 base64 串里都可能不含 "@"，所以不能靠 u.Host 是否为空来区分——
// url.Parse 会把 `ss://YWVz...` 的整段 base64 当成 host。真正的判据是
// URL 里有没有 "@"：SIP002 用它分隔凭据与地址。
func parseSSLink(u *url.URL, raw string) (Node, bool) {
	n := Node{Type: "ss", Name: decodeFragment(u.Fragment)}
	rest := raw
	if i := strings.Index(rest, "://"); i >= 0 {
		rest = rest[i+3:]
	}
	if i := strings.IndexAny(rest, "#?"); i >= 0 {
		rest = rest[:i]
	}

	if strings.Contains(rest, "@") && u.Host != "" {
		// SIP002：host:port 在 URL 里，userinfo 是 base64(method:password)。
		n.Server, n.Port = splitHostPort(u.Host)
		decoded, ok := tryBase64(u.User.Username())
		if !ok {
			// 也可能已经是明文 method:password（URL 编码过）。
			decoded = u.User.Username()
			if pw, has := u.User.Password(); has {
				decoded += ":" + pw
			}
		}
		method, password, ok := strings.Cut(decoded, ":")
		if !ok {
			return Node{}, false
		}
		n.Cipher, n.Password = method, password
		n.Normalize()
		return n, true
	}

	// 旧格式：整段 base64，形如 method:password@host:port。
	decoded, ok := tryBase64(rest)
	if !ok {
		return Node{}, false
	}
	at := strings.LastIndex(decoded, "@")
	if at < 0 {
		return Node{}, false
	}
	cred, hostport := decoded[:at], decoded[at+1:]
	method, password, ok := strings.Cut(cred, ":")
	if !ok {
		return Node{}, false
	}
	n.Cipher, n.Password = method, password
	n.Server, n.Port = splitHostPort(hostport)
	n.Normalize()
	return n, true
}

// vmessShare 是 vmess://base64(json) 的 JSON 结构。
type vmessShare struct {
	V    any    `json:"v"`
	PS   string `json:"ps"`
	Add  string `json:"add"`
	Port any    `json:"port"`
	ID   string `json:"id"`
	Aid  any    `json:"aid"`
	Scy  string `json:"scy"`
	Net  string `json:"net"`
	TLS  string `json:"tls"`
	SNI  string `json:"sni"`
	Host string `json:"host"`
	Path string `json:"path"`
}

func parseVMessLink(raw string) (Node, bool) {
	body := strings.TrimPrefix(raw, "vmess://")
	decoded, ok := tryBase64(body)
	if !ok {
		return Node{}, false
	}
	var v vmessShare
	if json.Unmarshal([]byte(decoded), &v) != nil {
		return Node{}, false
	}
	n := Node{
		Type:     "vmess",
		Name:     v.PS,
		Server:   v.Add,
		Port:     anyToInt(v.Port),
		UUID:     v.ID,
		AlterID:  anyToInt(v.Aid),
		Security: v.Scy,
		Network:  v.Net,
		TLS:      strings.EqualFold(v.TLS, "tls") || strings.EqualFold(v.TLS, "true"),
		SNI:      v.SNI,
		WSPath:   v.Path,
	}
	if v.Host != "" {
		n.WSHeaders = map[string]string{"Host": v.Host}
	}
	n.Normalize()
	return n, true
}

func parseVLESSLink(u *url.URL) (Node, bool) {
	if u.Host == "" || u.User == nil {
		return Node{}, false
	}
	q := u.Query()
	n := Node{
		Type:     "vless",
		Name:     decodeFragment(u.Fragment),
		Server:   u.Hostname(),
		Port:     atoi(u.Port()),
		UUID:     u.User.Username(),
		Flow:     q.Get("flow"),
		Network:  firstNonEmpty(q.Get("type"), "tcp"),
		SNI:      firstNonEmpty(q.Get("sni"), q.Get("host")),
		Security: q.Get("security"),
	}
	n.TLS = n.Security == "tls" || n.Security == "reality"
	if n.Security == "reality" {
		n.RealityEnabled = true
		n.RealityPublicKey = q.Get("pbk")
		n.RealityShortID = q.Get("sid")
		if n.RealityPublicKey == "" {
			n.Unsupported = "reality 节点缺少 public-key"
		}
	}
	n.WSPath = q.Get("path")
	if host := q.Get("host"); host != "" {
		n.WSHeaders = map[string]string{"Host": host}
	}
	n.SkipVerify = q.Get("allowInsecure") == "1" || q.Get("allowInsecure") == "true"
	n.Normalize()
	return n, true
}

func parseTrojanLink(u *url.URL) (Node, bool) {
	if u.Host == "" || u.User == nil {
		return Node{}, false
	}
	q := u.Query()
	password, _ := u.User.Password()
	if password == "" {
		password = u.User.Username()
	}
	n := Node{
		Type:       "trojan",
		Name:       decodeFragment(u.Fragment),
		Server:     u.Hostname(),
		Port:       atoi(u.Port()),
		Password:   password,
		Network:    firstNonEmpty(q.Get("type"), "tcp"),
		SNI:        firstNonEmpty(q.Get("sni"), q.Get("peer")),
		TLS:        true, // trojan 协议本身跑在 TLS 上
		SkipVerify: q.Get("allowInsecure") == "1" || q.Get("allowInsecure") == "true",
	}
	n.WSPath = q.Get("path")
	if host := q.Get("host"); host != "" {
		n.WSHeaders = map[string]string{"Host": host}
	}
	n.Normalize()
	return n, true
}

// ---- 宽松取值工具 ----

func str(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case fmt.Stringer:
		return strings.TrimSpace(t.String())
	default:
		return strings.TrimSpace(fmt.Sprint(t))
	}
}

func num(m map[string]any, key string) int {
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	return anyToInt(v)
}

func boolVal(m map[string]any, key string) bool {
	v, ok := m[key]
	if !ok || v == nil {
		return false
	}
	switch t := v.(type) {
	case bool:
		return t
	case string:
		return strings.EqualFold(strings.TrimSpace(t), "true") || strings.TrimSpace(t) == "1"
	default:
		return false
	}
}

func anyToInt(v any) int {
	switch t := v.(type) {
	case int:
		return t
	case int32:
		return int(t)
	case int64:
		return int(t)
	case float64:
		return int(t)
	case float32:
		return int(t)
	case string:
		return atoi(t)
	default:
		return 0
	}
}

func atoi(s string) int {
	s = strings.TrimSpace(s)
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
		if n > 1<<20 {
			return 0
		}
	}
	return n
}

func strSlice(v any) []string {
	switch t := v.(type) {
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			if s := strings.TrimSpace(fmt.Sprint(item)); s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		if s := strings.TrimSpace(t); s != "" {
			return []string{s}
		}
	}
	return nil
}

func headerMap(v any) map[string]string {
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	out := map[string]string{}
	for k, val := range m {
		if s := strings.TrimSpace(fmt.Sprint(val)); s != "" {
			out[k] = s
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func splitHostPort(hostport string) (string, int) {
	hostport = strings.TrimSpace(hostport)
	if i := strings.LastIndex(hostport, ":"); i >= 0 {
		return hostport[:i], atoi(hostport[i+1:])
	}
	return hostport, 0
}

func decodeFragment(frag string) string {
	if frag == "" {
		return ""
	}
	if s, err := url.QueryUnescape(frag); err == nil {
		return s
	}
	return frag
}

// tryBase64 尝试标准与 URL 安全的 base64（带或不带 padding）。
func tryBase64(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", false
	}
	// 去掉可能存在的空白换行，订阅服务常把 base64 折行。
	s = strings.NewReplacer("\n", "", "\r", "", " ", "").Replace(s)
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding, base64.RawStdEncoding,
		base64.URLEncoding, base64.RawURLEncoding,
	} {
		if b, err := enc.DecodeString(s); err == nil {
			if text := string(b); isPrintable(text) {
				return text, true
			}
		}
	}
	return "", false
}

// isPrintable 过滤掉"恰好能解码但其实是二进制"的误判。
func isPrintable(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' {
			continue
		}
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}
