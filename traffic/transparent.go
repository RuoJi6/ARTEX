package traffic

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/miekg/dns"
)

// UDPPolicy controls how non-DNS UDP packets are handled by the transparent gateway.
const (
	UDPPolicyBlockOnProxy = "block_on_proxy" // OPSEC default: block UDP whenever an upstream proxy is active
	UDPPolicyBlock        = "block"          // always block non-DNS UDP
	UDPPolicyDirect       = "direct"         // allow direct UDP (still subject to SSRF guard & egress blacklist)
)

// NormalizeUDPPolicy validates and normalizes a UDP policy value.
func NormalizeUDPPolicy(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case UDPPolicyBlock:
		return UDPPolicyBlock
	case UDPPolicyDirect:
		return UDPPolicyDirect
	default:
		return UDPPolicyBlockOnProxy
	}
}

// BlockDecision describes why an outbound flow or DNS query was blocked.
type BlockDecision struct {
	Reason   string
	RuleKind string
	RuleID   string
	Pattern  string
	Source   string
}

// TransparentBackend decouples TransparentGateway from the local SQLite store so
// the exact same protocol-sniffing / L4 TCP / DNS / UDP engine runs both inside
// the main ARTEX binary and inside the standalone cmd/artex-gateway container.
type TransparentBackend interface {
	ResolveSource(srcIP string) SourceIdentity
	CheckOutbound(rawHost, scheme string, src SourceIdentity) *BlockDecision
	ResolveUpstream(src SourceIdentity) *url.URL
	IsPassthrough(host string) bool
	LookupDNSReverse(ip string) string
	RememberDNS(ip, domain string)
	RecordNetFlow(rec NetFlowRecord)
	RecordDNSQuery(rec DNSQueryRecord)
	RecordBlockEvent(ev EgressBlockEvent)
	UDPPolicy() string
	DNSUpstream() string
	GatewayToken() string
	// CaptureEnabled reports whether HTTP/TLS flows should be handed to the
	// recording MITM proxy. When false the gateway still relays them at L4 (and
	// records net flows), but nothing is written to the exchange/full-text index.
	CaptureEnabled() bool
}

// TransparentConfig configures the transparent TCP / DNS / UDP listeners.
type TransparentConfig struct {
	TCPAddr       string // e.g. "0.0.0.0:15001"
	DNSAddr       string // e.g. "0.0.0.0:15053"
	UDPAddr       string // e.g. "0.0.0.0:15002"
	MITMProxyAddr string // e.g. "127.0.0.1:8788" (go-mitmproxy for sniffed HTTP/TLS)
	PeekTimeout   time.Duration
	DialTimeout   time.Duration
	// Optional hook for tests to supply the original destination without Linux SO_ORIGINAL_DST.
	OrigDstResolver func(conn net.Conn) (net.IP, int, error)
	// Optional hook for tests to deliver UDP replies without Linux IP_TRANSPARENT.
	UDPReplyFunc func(origDst, clientAddr *net.UDPAddr, payload []byte) error
}

// TransparentGateway intercepts raw TCP, DNS (UDP+TCP), and UDP traffic from
// sandbox containers, sniffs HTTP/TLS to forward to go-mitmproxy, relays non-HTTP
// L4 flows through egress blacklist + SSRF guard + upstream proxies, and records
// net_flows and dns_queries.
type TransparentGateway struct {
	cfg     TransparentConfig
	backend TransparentBackend

	mu      sync.Mutex
	tcpLn   net.Listener
	dnsUDP  *dns.Server
	dnsTCP  *dns.Server
	udpConn *net.UDPConn
	closed  chan struct{}
	wg      sync.WaitGroup

	udpMu       sync.Mutex
	udpSessions map[string]*udpRelaySession
}

// NewTransparentGateway creates a TransparentGateway bound to backend.
func NewTransparentGateway(cfg TransparentConfig, backend TransparentBackend) *TransparentGateway {
	if cfg.PeekTimeout <= 0 {
		cfg.PeekTimeout = 250 * time.Millisecond
	}
	if cfg.DialTimeout <= 0 {
		cfg.DialTimeout = 15 * time.Second
	}
	return &TransparentGateway{
		cfg:         cfg,
		backend:     backend,
		closed:      make(chan struct{}),
		udpSessions: make(map[string]*udpRelaySession),
	}
}

// Start launches all configured listeners (TCP, DNS UDP+TCP, UDP TPROXY).
func (g *TransparentGateway) Start() error {
	if g.cfg.TCPAddr != "" {
		ln, err := net.Listen("tcp", g.cfg.TCPAddr)
		if err != nil {
			_ = g.Close()
			return fmt.Errorf("listen transparent tcp %s: %w", g.cfg.TCPAddr, err)
		}
		g.mu.Lock()
		g.tcpLn = ln
		g.mu.Unlock()
		g.wg.Add(1)
		go func() {
			defer g.wg.Done()
			g.serveTCP(ln)
		}()
	}

	if g.cfg.DNSAddr != "" {
		mux := dns.NewServeMux()
		mux.HandleFunc(".", g.handleDNSRequest)
		udpSrv := &dns.Server{Addr: g.cfg.DNSAddr, Net: "udp", Handler: mux}
		tcpSrv := &dns.Server{Addr: g.cfg.DNSAddr, Net: "tcp", Handler: mux}

		udpReady := make(chan error, 1)
		udpSrv.NotifyStartedFunc = func() { udpReady <- nil }
		g.wg.Add(1)
		go func() {
			defer g.wg.Done()
			if err := udpSrv.ListenAndServe(); err != nil {
				select {
				case udpReady <- err:
				default:
				}
			}
		}()
		if err := <-udpReady; err != nil {
			_ = g.Close()
			return fmt.Errorf("listen transparent dns udp %s: %w", g.cfg.DNSAddr, err)
		}

		tcpReady := make(chan error, 1)
		tcpSrv.NotifyStartedFunc = func() { tcpReady <- nil }
		g.wg.Add(1)
		go func() {
			defer g.wg.Done()
			if err := tcpSrv.ListenAndServe(); err != nil {
				select {
				case tcpReady <- err:
				default:
				}
			}
		}()
		if err := <-tcpReady; err != nil {
			_ = udpSrv.Shutdown()
			_ = g.Close()
			return fmt.Errorf("listen transparent dns tcp %s: %w", g.cfg.DNSAddr, err)
		}

		g.mu.Lock()
		g.dnsUDP = udpSrv
		g.dnsTCP = tcpSrv
		g.mu.Unlock()
	}

	if g.cfg.UDPAddr != "" {
		uc, err := listenTransparentUDP(g.cfg.UDPAddr)
		if err != nil {
			_ = g.Close()
			return fmt.Errorf("listen transparent udp %s: %w", g.cfg.UDPAddr, err)
		}
		g.mu.Lock()
		g.udpConn = uc
		g.mu.Unlock()
		g.wg.Add(1)
		go func() {
			defer g.wg.Done()
			g.serveUDP(uc)
		}()
	}

	return nil
}

// TCPAddr returns the bound transparent TCP listener address (useful when bound to :0 in tests).
func (g *TransparentGateway) TCPAddr() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.tcpLn != nil {
		return g.tcpLn.Addr().String()
	}
	return g.cfg.TCPAddr
}

// Close stops all listeners and waits for active accept loops to exit.
func (g *TransparentGateway) Close() error {
	g.mu.Lock()
	select {
	case <-g.closed:
	default:
		close(g.closed)
	}
	if g.tcpLn != nil {
		_ = g.tcpLn.Close()
		g.tcpLn = nil
	}
	if g.dnsUDP != nil {
		_ = g.dnsUDP.Shutdown()
		g.dnsUDP = nil
	}
	if g.dnsTCP != nil {
		_ = g.dnsTCP.Shutdown()
		g.dnsTCP = nil
	}
	if g.udpConn != nil {
		_ = g.udpConn.Close()
		g.udpConn = nil
	}
	g.mu.Unlock()

	g.udpMu.Lock()
	for k, sess := range g.udpSessions {
		sess.close()
		delete(g.udpSessions, k)
	}
	g.udpMu.Unlock()

	g.wg.Wait()
	return nil
}

func (g *TransparentGateway) serveTCP(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			select {
			case <-g.closed:
				return
			default:
			}
			continue
		}
		go g.HandleTCPConn(conn)
	}
}

// HandleTCPConn processes one transparently redirected TCP connection.
func (g *TransparentGateway) HandleTCPConn(rawConn net.Conn) {
	defer rawConn.Close()
	start := time.Now()

	srcIP, srcPort := splitAddrIPPort(rawConn.RemoteAddr())
	origIP, origPort, err := g.resolveOrigDst(rawConn)
	if err != nil || origIP == nil || origPort <= 0 {
		log.Printf("[gateway] tcp origdst failed from %s: %v", srcIP, err)
		return
	}
	dstIPStr := origIP.String()
	src := g.backend.ResolveSource(srcIP)
	if src.SrcIP == "" {
		src.SrcIP = srcIP
	}

	sniff, conn := SniffProtocol(rawConn, g.cfg.PeekTimeout)

	// Resolve logical destination host: SNI > HTTP Host > reverse DNS cache > raw IP.
	dstHost := strings.TrimSpace(sniff.SNI)
	if dstHost == "" && sniff.Host != "" {
		h, _ := splitHostAndPort(sniff.Host)
		dstHost = strings.TrimSpace(h)
	}
	if dstHost == "" {
		dstHost = g.backend.LookupDNSReverse(dstIPStr)
	}
	if dstHost == "" {
		dstHost = dstIPStr
	}

	scheme := string(sniff.Proto)
	if sniff.Proto == ProtoTLS {
		scheme = "https"
	}

	// Enforce SSRF guard + global/task egress blacklist on both logical host and raw destination IP.
	targetIPPort := net.JoinHostPort(dstIPStr, strconv.Itoa(origPort))
	targetHostPort := net.JoinHostPort(dstHost, strconv.Itoa(origPort))
	var blocked *BlockDecision
	if dstHost != dstIPStr {
		blocked = g.backend.CheckOutbound(targetHostPort, scheme, src)
	}
	if blocked == nil {
		blocked = g.backend.CheckOutbound(targetIPPort, scheme, src)
	}
	if blocked != nil {
		g.backend.RecordBlockEvent(EgressBlockEvent{
			At:       start.UTC(),
			Host:     dstHost,
			Port:     strconv.Itoa(origPort),
			Method:   strings.ToUpper(string(sniff.Proto)),
			URL:      fmt.Sprintf("%s://%s", sniff.Proto, targetHostPort),
			SrcIP:    src.SrcIP,
			Scope:    src.Scope,
			OwnerID:  src.OwnerID,
			Reason:   blocked.Reason,
			RuleKind: blocked.RuleKind,
			RuleID:   blocked.RuleID,
			Pattern:  blocked.Pattern,
			Source:   blocked.Source,
		})
		g.backend.RecordNetFlow(NetFlowRecord{
			TS:             start.Unix(),
			EndedAt:        time.Now().Unix(),
			DurationMS:     time.Since(start).Milliseconds(),
			Protocol:       string(sniff.Proto),
			DstIP:          dstIPStr,
			DstPort:        origPort,
			DstHost:        dstHost,
			SNI:            sniff.SNI,
			Action:         "block",
			BlockReason:    blocked.Reason,
			SandboxScope:   src.Scope,
			SandboxOwnerID: src.OwnerID,
			ContainerID:    src.ContainerID,
			SessionID:      src.SessionID,
			IntentID:       src.IntentID,
			SrcIP:          src.SrcIP,
			SrcPort:        srcPort,
		})
		return
	}

	// Route sniffed HTTP/TLS into go-mitmproxy when available and not downgraded to passthrough.
	// Always pass the real transport destination (dstIPStr:origPort) separately from
	// the logical host (SNI/Host) so go-mitmproxy dials the exact original IP:port
	// without re-resolving Host/SNI via DNS or dropping non-standard ports (#288).
	// Only when capture is enabled: with the capture switch off the flow is relayed
	// at L4 below instead, so nothing reaches the recording index (#270).
	mitmAddr := strings.TrimSpace(g.cfg.MITMProxyAddr)
	if mitmAddr != "" && g.backend.CaptureEnabled() {
		if sniff.Proto == ProtoHTTP {
			g.forwardHTTPToMITM(conn, mitmAddr, dstIPStr, origPort, src)
			return
		}
		if sniff.Proto == ProtoTLS && !g.backend.IsPassthrough(dstHost) && !g.backend.IsPassthrough(dstIPStr) {
			if err := g.forwardTLSToMITM(conn, mitmAddr, dstIPStr, origPort, dstHost, src); err == nil {
				return
			}
			// MITM bridge failed before handshake; fall through to L4 passthrough only if not already consumed.
			return
		}
	}

	// Non-HTTP raw TCP or TLS passthrough: L4 transparent relay with upstream proxy + flow recording.
	action := "allow"
	if sniff.Proto == ProtoTLS {
		action = "passthrough"
	}
	g.relayL4TCP(conn, start, string(sniff.Proto), action, src, srcPort, dstIPStr, dstHost, origPort, sniff.SNI)
}

func (g *TransparentGateway) resolveOrigDst(conn net.Conn) (net.IP, int, error) {
	if g.cfg.OrigDstResolver != nil {
		return g.cfg.OrigDstResolver(conn)
	}
	return originalDstTCP(conn)
}

func (g *TransparentGateway) mitmProxyAuthHeader(src SourceIdentity, origDst, logicalHost string) string {
	val := FormatTransparentProxyAuthValue(src, origDst, logicalHost, g.backend.GatewayToken())
	if val == "" {
		return ""
	}
	return "Basic " + val
}

func formatHostForURL(host string) string {
	host = strings.TrimSpace(host)
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		return "[" + host + "]"
	}
	return host
}

// forwardTLSToMITM bridges a transparently intercepted TLS stream into
// go-mitmproxy via an HTTP CONNECT tunnel to the original dstIP:dstPort,
// replaying the sniffed ClientHello so upstream TLS handshake and MITM cert
// minting preserve the client's original SNI without re-resolving it via DNS.
func (g *TransparentGateway) forwardTLSToMITM(clientConn net.Conn, mitmAddr, dstIP string, dstPort int, logicalHost string, src SourceIdentity) error {
	dialer := &net.Dialer{Timeout: g.cfg.DialTimeout}
	proxyConn, err := dialer.Dial("tcp", mitmAddr)
	if err != nil {
		log.Printf("[gateway] dial mitmproxy %s failed for TLS %s:%d: %v", mitmAddr, dstIP, dstPort, err)
		return err
	}
	defer proxyConn.Close()

	target := net.JoinHostPort(dstIP, strconv.Itoa(dstPort))
	var req strings.Builder
	req.WriteString("CONNECT ")
	req.WriteString(target)
	req.WriteString(" HTTP/1.1\r\nHost: ")
	req.WriteString(target)
	req.WriteString("\r\n")
	if auth := g.mitmProxyAuthHeader(src, target, logicalHost); auth != "" {
		req.WriteString("Proxy-Authorization: ")
		req.WriteString(auth)
		req.WriteString("\r\n")
	}
	req.WriteString("\r\n")

	_ = proxyConn.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := proxyConn.Write([]byte(req.String())); err != nil {
		return err
	}
	br := bufio.NewReader(proxyConn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	_ = proxyConn.SetDeadline(time.Time{})
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("mitmproxy CONNECT %s returned %s", target, resp.Status)
	}

	// Splice bidirectional TLS stream (PeekConn replays the exact ClientHello).
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(proxyConn, clientConn)
		if cw, ok := proxyConn.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
	}()
	go func() {
		defer wg.Done()
		if br.Buffered() > 0 {
			_, _ = io.CopyN(clientConn, br, int64(br.Buffered()))
		}
		_, _ = io.Copy(clientConn, proxyConn)
		if cw, ok := clientConn.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
	}()
	wg.Wait()
	return nil
}

// forwardHTTPToMITM converts origin-form transparent HTTP/1.x requests into
// proxy-form requests sent through go-mitmproxy so exchanges are captured in full.
// The client's Host header is preserved on the forwarded HTTP request while the
// real transport destination (dstIP:dstPort) is passed via authenticated gateway
// metadata so go-mitmproxy dials dstIP:dstPort directly without DNS re-resolution
// or dropping non-80 ports.
func (g *TransparentGateway) forwardHTTPToMITM(clientConn net.Conn, mitmAddr, dstIP string, dstPort int, src SourceIdentity) {
	dialer := &net.Dialer{Timeout: g.cfg.DialTimeout}
	proxyConn, err := dialer.Dial("tcp", mitmAddr)
	if err != nil {
		log.Printf("[gateway] dial mitmproxy %s failed for HTTP %s:%d: %v", mitmAddr, dstIP, dstPort, err)
		return
	}
	defer proxyConn.Close()

	clientBR := bufio.NewReader(clientConn)
	proxyBR := bufio.NewReader(proxyConn)
	dstAddr := net.JoinHostPort(dstIP, strconv.Itoa(dstPort))

	for {
		req, err := http.ReadRequest(clientBR)
		if err != nil {
			return
		}
		host := strings.TrimSpace(req.Host)
		if host == "" {
			if dstPort == 80 {
				host = formatHostForURL(dstIP)
			} else {
				host = dstAddr
			}
			req.Host = host
		}
		req.URL.Scheme = "http"
		req.URL.Host = host
		req.RequestURI = ""
		// Always overwrite Proxy-Authorization so untrusted clients cannot spoof
		// internal gateway metadata (dst / src attribution).
		if auth := g.mitmProxyAuthHeader(src, dstAddr, hostOnly(host)); auth != "" {
			req.Header.Set("Proxy-Authorization", auth)
		} else {
			req.Header.Del("Proxy-Authorization")
		}
		if err := req.WriteProxy(proxyConn); err != nil {
			_ = req.Body.Close()
			return
		}
		_ = req.Body.Close()

		resp, err := http.ReadResponse(proxyBR, req)
		if err != nil {
			return
		}
		if err := resp.Write(clientConn); err != nil {
			_ = resp.Body.Close()
			return
		}
		closeAfter := resp.Close || req.Close
		_ = resp.Body.Close()
		if closeAfter {
			return
		}
	}
}

// relayL4TCP performs transparent L4 TCP forwarding with upstream proxy support,
// capped TX/RX payload preview capture, and net_flows persistence.
func (g *TransparentGateway) relayL4TCP(
	clientConn net.Conn,
	start time.Time,
	proto, action string,
	src SourceIdentity,
	srcPort int,
	dstIP, dstHost string,
	dstPort int,
	sni string,
) {
	upstream := g.backend.ResolveUpstream(src)
	upstreamLabel := MaskProxyURL(upstream)
	// Always dial the real original destination IP:port so SNI/Host/rDNS never
	// redirect L4 or TLS-passthrough flows to another host.
	target := net.JoinHostPort(dstIP, strconv.Itoa(dstPort))

	ctx, cancel := context.WithTimeout(context.Background(), g.cfg.DialTimeout)
	dstConn, err := dialTCPThroughUpstream(ctx, upstream, target, g.cfg.DialTimeout)
	cancel()
	if err != nil {
		g.backend.RecordNetFlow(NetFlowRecord{
			TS:             start.Unix(),
			EndedAt:        time.Now().Unix(),
			DurationMS:     time.Since(start).Milliseconds(),
			Protocol:       proto,
			DstIP:          dstIP,
			DstPort:        dstPort,
			DstHost:        dstHost,
			SNI:            sni,
			Action:         "error",
			UpstreamProxy:  upstreamLabel,
			SandboxScope:   src.Scope,
			SandboxOwnerID: src.OwnerID,
			ContainerID:    src.ContainerID,
			SessionID:      src.SessionID,
			IntentID:       src.IntentID,
			SrcIP:          src.SrcIP,
			SrcPort:        srcPort,
			Error:          err.Error(),
		})
		return
	}
	g.relayConnectedL4TCP(clientConn, dstConn, start, proto, action, src, srcPort, dstIP, dstHost, dstPort, sni, upstreamLabel)
}

// relayConnectedL4TCP relays bytes bidirectionally over an already-connected
// upstream TCP socket, capturing capped TX/RX payload previews and recording
// the flow into net_flows. Used by both REDIRECT and gVisor netstack deferred
// handshake modes.
func (g *TransparentGateway) relayConnectedL4TCP(
	clientConn, dstConn net.Conn,
	start time.Time,
	proto, action string,
	src SourceIdentity,
	srcPort int,
	dstIP, dstHost string,
	dstPort int,
	sni, upstreamLabel string,
) {
	defer dstConn.Close()

	txCap := &limitedCapture{max: maxFlowPreviewBytes}
	rxCap := &limitedCapture{max: maxFlowPreviewBytes}
	var bytesTX, bytesRX int64

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		n, err := io.Copy(io.MultiWriter(dstConn, txCap), clientConn)
		bytesTX = n
		if err != nil {
			_ = dstConn.Close()
		} else if cw, ok := dstConn.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
	}()
	go func() {
		defer wg.Done()
		n, err := io.Copy(io.MultiWriter(clientConn, rxCap), dstConn)
		bytesRX = n
		if err != nil {
			_ = clientConn.Close()
		} else if cw, ok := clientConn.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
	}()
	wg.Wait()

	end := time.Now()
	g.backend.RecordNetFlow(NetFlowRecord{
		TS:             start.Unix(),
		EndedAt:        end.Unix(),
		DurationMS:     end.Sub(start).Milliseconds(),
		Protocol:       proto,
		DstIP:          dstIP,
		DstPort:        dstPort,
		DstHost:        dstHost,
		SNI:            sni,
		Action:         action,
		UpstreamProxy:  upstreamLabel,
		BytesTX:        bytesTX,
		BytesRX:        bytesRX,
		TXPreview:      txCap.Bytes(),
		RXPreview:      rxCap.Bytes(),
		SandboxScope:   src.Scope,
		SandboxOwnerID: src.OwnerID,
		ContainerID:    src.ContainerID,
		SessionID:      src.SessionID,
		IntentID:       src.IntentID,
		SrcIP:          src.SrcIP,
		SrcPort:        srcPort,
	})
}

// handleDNSRequest intercepts UDP and TCP DNS queries, enforces SSRF guard and
// egress blacklist (pre-query on domain + post-resolution on returned A/AAAA IPs),
// prevents DNS leaks by using DNS-over-TCP via upstream proxy when active, and
// records every query into dns_queries.
func (g *TransparentGateway) handleDNSRequest(w dns.ResponseWriter, r *dns.Msg) {
	srcIP, _ := splitAddrIPPort(w.RemoteAddr())
	viaTCP := w.LocalAddr() != nil && strings.Contains(strings.ToLower(w.LocalAddr().Network()), "tcp")
	resp := g.ProcessDNSQuery(srcIP, r, viaTCP)
	if resp != nil {
		_ = w.WriteMsg(resp)
	}
}

// ProcessDNSQuery evaluates a DNS request from srcIP against SSRF/blacklist
// rules (pre- and post-resolution), forwards upstream (over TCP via upstream
// proxy when active), populates the reverse DNS cache, and records dns_queries.
func (g *TransparentGateway) ProcessDNSQuery(srcIP string, r *dns.Msg, viaTCP bool) *dns.Msg {
	resp, _ := g.processDNSQuery(srcIP, r, viaTCP, "", true)
	return resp
}

// ProcessDNSQueryToTarget evaluates a direct DNS request sent to a specific
// destination IP:port (e.g. `dig @223.5.5.5` or `nmap -sU -p 53 <target>`).
// It always queries targetServer (directly or via upstream proxy when active)
// and never substitutes the host's DNSUpstream(), returning (nil, err) on
// failure instead of synthesizing SERVFAIL to prevent false-positive open
// resolver / `53/udp open` reports on non-DNS hosts.
func (g *TransparentGateway) ProcessDNSQueryToTarget(srcIP string, r *dns.Msg, viaTCP bool, targetServer string) (*dns.Msg, error) {
	return g.processDNSQuery(srcIP, r, viaTCP, strings.TrimSpace(targetServer), false)
}

func (g *TransparentGateway) processDNSQuery(srcIP string, r *dns.Msg, viaTCP bool, targetServer string, synthServfail bool) (*dns.Msg, error) {
	start := time.Now()
	src := g.backend.ResolveSource(srcIP)
	if src.SrcIP == "" {
		src.SrcIP = srcIP
	}

	qname := ""
	qtype := "A"
	if len(r.Question) > 0 {
		qname = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(r.Question[0].Name)), ".")
		qtype = dns.TypeToString[r.Question[0].Qtype]
		if qtype == "" {
			qtype = strconv.Itoa(int(r.Question[0].Qtype))
		}
	}

	// Pre-resolution domain check against SSRF guard + global/task egress blacklist.
	if qname != "" {
		if blocked := g.backend.CheckOutbound(qname, "dns", src); blocked != nil {
			resp := new(dns.Msg)
			resp.SetRcode(r, dns.RcodeRefused)
			g.backend.RecordBlockEvent(EgressBlockEvent{
				At:       start.UTC(),
				Host:     qname,
				Port:     "53",
				Method:   "DNS/" + qtype,
				URL:      "dns://" + qname,
				SrcIP:    src.SrcIP,
				Scope:    src.Scope,
				OwnerID:  src.OwnerID,
				Reason:   blocked.Reason,
				RuleKind: blocked.RuleKind,
				RuleID:   blocked.RuleID,
				Pattern:  blocked.Pattern,
				Source:   blocked.Source,
			})
			g.backend.RecordDNSQuery(DNSQueryRecord{
				TS:             start.Unix(),
				DurationMS:     time.Since(start).Milliseconds(),
				QName:          qname,
				QType:          qtype,
				RCode:          dns.RcodeToString[dns.RcodeRefused],
				Answers:        []string{},
				Action:         "block",
				BlockReason:    blocked.Reason,
				SandboxScope:   src.Scope,
				SandboxOwnerID: src.OwnerID,
				ContainerID:    src.ContainerID,
				SessionID:      src.SessionID,
				IntentID:       src.IntentID,
				SrcIP:          src.SrcIP,
			})
			return resp, nil
		}
	}

	upstreamProxy := g.backend.ResolveUpstream(src)
	dnsServer := ""
	if targetServer != "" {
		dnsServer = targetServer
	} else {
		dnsServer = strings.TrimSpace(g.backend.DNSUpstream())
		if dnsServer == "" {
			dnsServer = defaultSystemDNSUpstream()
		}
		if upstreamProxy != nil {
			// A remote upstream proxy cannot reach the host's loopback stub (e.g. 127.0.0.53).
			h, _ := splitHostAndPort(dnsServer)
			if ip := net.ParseIP(strings.TrimSpace(h)); ip != nil && ip.IsLoopback() {
				dnsServer = "8.8.8.8:53"
			}
		}
	}
	if _, _, err := net.SplitHostPort(dnsServer); err != nil {
		dnsServer = net.JoinHostPort(dnsServer, "53")
	}
	var (
		reply         *dns.Msg
		err           error
		upstreamLabel string
	)
	if upstreamProxy != nil {
		// Anti-DNS-leak: tunnel DNS-over-TCP through the configured upstream proxy.
		upstreamLabel = "tcp-via:" + MaskProxyURL(upstreamProxy) + "->" + dnsServer
		reply, err = g.exchangeDNSOverProxy(r, upstreamProxy, dnsServer)
	} else {
		upstreamLabel = "direct:" + dnsServer
		netProto := "udp"
		if viaTCP {
			netProto = "tcp"
		}
		timeout := 5 * time.Second
		if targetServer != "" {
			timeout = 3 * time.Second
		}
		client := &dns.Client{Net: netProto, Timeout: timeout}
		reply, _, err = client.Exchange(r, dnsServer)
		if err == nil && reply != nil && reply.Truncated && netProto == "udp" {
			tcpClient := &dns.Client{Net: "tcp", Timeout: 5 * time.Second}
			if tcpReply, _, terr := tcpClient.Exchange(r, dnsServer); terr == nil {
				reply = tcpReply
			}
		}
	}

	if err != nil || reply == nil {
		resp := new(dns.Msg)
		resp.SetRcode(r, dns.RcodeServerFailure)
		errMsg := "dns exchange failed"
		if err != nil {
			errMsg = err.Error()
		}
		g.backend.RecordDNSQuery(DNSQueryRecord{
			TS:             start.Unix(),
			DurationMS:     time.Since(start).Milliseconds(),
			QName:          qname,
			QType:          qtype,
			RCode:          dns.RcodeToString[dns.RcodeServerFailure],
			Answers:        []string{},
			Action:         "error",
			Upstream:       upstreamLabel,
			SandboxScope:   src.Scope,
			SandboxOwnerID: src.OwnerID,
			ContainerID:    src.ContainerID,
			SessionID:      src.SessionID,
			IntentID:       src.IntentID,
			SrcIP:          src.SrcIP,
			Error:          errMsg,
		})
		if !synthServfail {
			return nil, err
		}
		return resp, err
	}

	answers, resolvedIPs := extractDNSAnswers(reply)

	// Post-resolution IP check (blocks DNS rebinding & IP/CIDR blacklist targets).
	for _, ipStr := range resolvedIPs {
		if blocked := g.backend.CheckOutbound(ipStr, "dns", src); blocked != nil {
			resp := new(dns.Msg)
			resp.SetRcode(r, dns.RcodeRefused)
			g.backend.RecordBlockEvent(EgressBlockEvent{
				At:       start.UTC(),
				Host:     qname,
				Port:     "53",
				Method:   "DNS/" + qtype,
				URL:      "dns://" + qname + " -> " + ipStr,
				SrcIP:    src.SrcIP,
				Scope:    src.Scope,
				OwnerID:  src.OwnerID,
				Reason:   blocked.Reason,
				RuleKind: blocked.RuleKind,
				RuleID:   blocked.RuleID,
				Pattern:  blocked.Pattern,
				Source:   blocked.Source,
			})
			g.backend.RecordDNSQuery(DNSQueryRecord{
				TS:             start.Unix(),
				DurationMS:     time.Since(start).Milliseconds(),
				QName:          qname,
				QType:          qtype,
				RCode:          dns.RcodeToString[dns.RcodeRefused],
				Answers:        answers,
				Action:         "block",
				BlockReason:    blocked.Reason,
				Upstream:       upstreamLabel,
				SandboxScope:   src.Scope,
				SandboxOwnerID: src.OwnerID,
				ContainerID:    src.ContainerID,
				SessionID:      src.SessionID,
				IntentID:       src.IntentID,
				SrcIP:          src.SrcIP,
			})
			return resp, nil
		}
	}

	// Cache resolved IPs -> domain for subsequent raw TCP/UDP attribution & filtering.
	if qname != "" {
		for _, ipStr := range resolvedIPs {
			g.backend.RememberDNS(ipStr, qname)
		}
	}

	rcode := dns.RcodeToString[reply.Rcode]
	if rcode == "" {
		rcode = strconv.Itoa(reply.Rcode)
	}
	g.backend.RecordDNSQuery(DNSQueryRecord{
		TS:             start.Unix(),
		DurationMS:     time.Since(start).Milliseconds(),
		QName:          qname,
		QType:          qtype,
		RCode:          rcode,
		Answers:        answers,
		Action:         "allow",
		Upstream:       upstreamLabel,
		SandboxScope:   src.Scope,
		SandboxOwnerID: src.OwnerID,
		ContainerID:    src.ContainerID,
		SessionID:      src.SessionID,
		IntentID:       src.IntentID,
		SrcIP:          src.SrcIP,
	})
	return reply, nil
}

func (g *TransparentGateway) exchangeDNSOverProxy(r *dns.Msg, upstream *url.URL, dnsServer string) (*dns.Msg, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	conn, err := dialTCPThroughUpstream(ctx, upstream, dnsServer, 8*time.Second)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(8 * time.Second))
	dc := &dns.Conn{Conn: conn}
	if err := dc.WriteMsg(r); err != nil {
		return nil, err
	}
	return dc.ReadMsg()
}

func extractDNSAnswers(msg *dns.Msg) (answers []string, ips []string) {
	if msg == nil {
		return []string{}, nil
	}
	answers = make([]string, 0, len(msg.Answer))
	for _, rr := range msg.Answer {
		switch v := rr.(type) {
		case *dns.A:
			s := v.A.String()
			answers = append(answers, s)
			ips = append(ips, s)
		case *dns.AAAA:
			s := v.AAAA.String()
			answers = append(answers, s)
			ips = append(ips, s)
		case *dns.CNAME:
			answers = append(answers, "CNAME "+strings.TrimSuffix(v.Target, "."))
		case *dns.TXT:
			answers = append(answers, "TXT "+strings.Join(v.Txt, " "))
		case *dns.MX:
			answers = append(answers, fmt.Sprintf("MX %d %s", v.Preference, strings.TrimSuffix(v.Mx, ".")))
		case *dns.NS:
			answers = append(answers, "NS "+strings.TrimSuffix(v.Ns, "."))
		case *dns.PTR:
			answers = append(answers, "PTR "+strings.TrimSuffix(v.Ptr, "."))
		case *dns.SRV:
			answers = append(answers, fmt.Sprintf("SRV %s:%d", strings.TrimSuffix(v.Target, "."), v.Port))
		default:
			answers = append(answers, rr.String())
		}
	}
	return answers, ips
}

// --- Transparent UDP handling ---

type udpRelaySession struct {
	key       string
	start     time.Time
	src       SourceIdentity
	srcPort   int
	client    *net.UDPAddr
	origDst   *net.UDPAddr
	dstHost   string
	remote    *net.UDPConn
	mu        sync.Mutex
	lastSeen  time.Time
	bytesTX   int64
	bytesRX   int64
	txCap     limitedCapture
	rxCap     limitedCapture
	closeOnce sync.Once
	done      chan struct{}
}

func (s *udpRelaySession) close() {
	s.closeOnce.Do(func() {
		close(s.done)
		if s.remote != nil {
			_ = s.remote.Close()
		}
	})
}

func (g *TransparentGateway) serveUDP(uc *net.UDPConn) {
	buf := make([]byte, 65535)
	for {
		n, srcAddr, origDst, err := readTransparentUDP(uc, buf)
		if err != nil {
			select {
			case <-g.closed:
				return
			default:
			}
			continue
		}
		if srcAddr == nil || origDst == nil {
			continue
		}
		pkt := make([]byte, n)
		copy(pkt, buf[:n])
		g.HandleUDPPacket(srcAddr, origDst, pkt)
	}
}

// HandleUDPPacket processes one transparently intercepted non-DNS UDP datagram.
func (g *TransparentGateway) HandleUDPPacket(srcAddr, origDst *net.UDPAddr, payload []byte) {
	if srcAddr == nil || origDst == nil {
		return
	}
	now := time.Now()
	srcIP := normalizeIP(srcAddr.IP).String()
	dstIP := normalizeIP(origDst.IP).String()
	dstPort := origDst.Port
	src := g.backend.ResolveSource(srcIP)
	if src.SrcIP == "" {
		src.SrcIP = srcIP
	}
	dstHost := g.backend.LookupDNSReverse(dstIP)
	if dstHost == "" {
		dstHost = dstIP
	}

	targetIPPort := net.JoinHostPort(dstIP, strconv.Itoa(dstPort))
	targetHostPort := net.JoinHostPort(dstHost, strconv.Itoa(dstPort))
	var blocked *BlockDecision
	if dstHost != dstIP {
		blocked = g.backend.CheckOutbound(targetHostPort, "udp", src)
	}
	if blocked == nil {
		blocked = g.backend.CheckOutbound(targetIPPort, "udp", src)
	}
	if blocked != nil {
		g.recordBlockedUDP(now, src, srcAddr.Port, dstIP, dstHost, dstPort, payload, blocked)
		return
	}

	policy := NormalizeUDPPolicy(g.backend.UDPPolicy())
	upstream := g.backend.ResolveUpstream(src)
	if policy == UDPPolicyBlock || (policy == UDPPolicyBlockOnProxy && upstream != nil) {
		reason := "UDP 流量已被策略阻断"
		if upstream != nil {
			reason = "已启用出口代理，为防止真实出口 IP 泄露已阻断直连 UDP（OPSEC）"
		}
		g.recordBlockedUDP(now, src, srcAddr.Port, dstIP, dstHost, dstPort, payload, &BlockDecision{
			Reason:   reason,
			RuleKind: "udp_policy",
			Source:   "udp_policy",
		})
		return
	}

	key := fmt.Sprintf("%s:%d->%s:%d", srcIP, srcAddr.Port, dstIP, dstPort)
	g.udpMu.Lock()
	sess, ok := g.udpSessions[key]
	if !ok {
		remote, err := net.DialUDP("udp", nil, origDst)
		if err != nil {
			g.udpMu.Unlock()
			g.backend.RecordNetFlow(NetFlowRecord{
				TS:             now.Unix(),
				EndedAt:        time.Now().Unix(),
				DurationMS:     time.Since(now).Milliseconds(),
				Protocol:       "udp",
				DstIP:          dstIP,
				DstPort:        dstPort,
				DstHost:        dstHost,
				Action:         "error",
				UpstreamProxy:  "direct",
				BytesTX:        int64(len(payload)),
				TXPreview:      clipBytes(payload, maxFlowPreviewBytes),
				SandboxScope:   src.Scope,
				SandboxOwnerID: src.OwnerID,
				ContainerID:    src.ContainerID,
				SessionID:      src.SessionID,
				IntentID:       src.IntentID,
				SrcIP:          src.SrcIP,
				SrcPort:        srcAddr.Port,
				Error:          err.Error(),
			})
			return
		}
		sess = &udpRelaySession{
			key:      key,
			start:    now,
			src:      src,
			srcPort:  srcAddr.Port,
			client:   srcAddr,
			origDst:  origDst,
			dstHost:  dstHost,
			remote:   remote,
			lastSeen: now,
			txCap:    limitedCapture{max: maxFlowPreviewBytes},
			rxCap:    limitedCapture{max: maxFlowPreviewBytes},
			done:     make(chan struct{}),
		}
		g.udpSessions[key] = sess
		g.udpMu.Unlock()
		go g.runUDPSession(sess)
	} else {
		g.udpMu.Unlock()
	}

	sess.mu.Lock()
	sess.lastSeen = now
	sess.bytesTX += int64(len(payload))
	_, _ = sess.txCap.Write(payload)
	sess.mu.Unlock()
	_, _ = sess.remote.Write(payload)
}

func (g *TransparentGateway) recordBlockedUDP(now time.Time, src SourceIdentity, srcPort int, dstIP, dstHost string, dstPort int, payload []byte, b *BlockDecision) {
	g.backend.RecordBlockEvent(EgressBlockEvent{
		At:       now.UTC(),
		Host:     dstHost,
		Port:     strconv.Itoa(dstPort),
		Method:   "UDP",
		URL:      fmt.Sprintf("udp://%s:%d", dstHost, dstPort),
		SrcIP:    src.SrcIP,
		Scope:    src.Scope,
		OwnerID:  src.OwnerID,
		Reason:   b.Reason,
		RuleKind: b.RuleKind,
		RuleID:   b.RuleID,
		Pattern:  b.Pattern,
		Source:   b.Source,
	})
	g.backend.RecordNetFlow(NetFlowRecord{
		TS:             now.Unix(),
		EndedAt:        time.Now().Unix(),
		DurationMS:     time.Since(now).Milliseconds(),
		Protocol:       "udp",
		DstIP:          dstIP,
		DstPort:        dstPort,
		DstHost:        dstHost,
		Action:         "block",
		BlockReason:    b.Reason,
		BytesTX:        int64(len(payload)),
		TXPreview:      clipBytes(payload, maxFlowPreviewBytes),
		SandboxScope:   src.Scope,
		SandboxOwnerID: src.OwnerID,
		ContainerID:    src.ContainerID,
		SessionID:      src.SessionID,
		IntentID:       src.IntentID,
		SrcIP:          src.SrcIP,
		SrcPort:        srcPort,
	})
}

func (g *TransparentGateway) runUDPSession(sess *udpRelaySession) {
	const idleTimeout = 20 * time.Second
	defer func() {
		sess.close()
		g.udpMu.Lock()
		if cur, ok := g.udpSessions[sess.key]; ok && cur == sess {
			delete(g.udpSessions, sess.key)
		}
		g.udpMu.Unlock()

		sess.mu.Lock()
		end := sess.lastSeen
		bytesTX, bytesRX := sess.bytesTX, sess.bytesRX
		txPrev, rxPrev := sess.txCap.Bytes(), sess.rxCap.Bytes()
		sess.mu.Unlock()
		if end.Before(sess.start) {
			end = time.Now()
		}
		g.backend.RecordNetFlow(NetFlowRecord{
			TS:             sess.start.Unix(),
			EndedAt:        end.Unix(),
			DurationMS:     end.Sub(sess.start).Milliseconds(),
			Protocol:       "udp",
			DstIP:          normalizeIP(sess.origDst.IP).String(),
			DstPort:        sess.origDst.Port,
			DstHost:        sess.dstHost,
			Action:         "allow",
			UpstreamProxy:  "direct",
			BytesTX:        bytesTX,
			BytesRX:        bytesRX,
			TXPreview:      txPrev,
			RXPreview:      rxPrev,
			SandboxScope:   sess.src.Scope,
			SandboxOwnerID: sess.src.OwnerID,
			ContainerID:    sess.src.ContainerID,
			SessionID:      sess.src.SessionID,
			IntentID:       sess.src.IntentID,
			SrcIP:          sess.src.SrcIP,
			SrcPort:        sess.srcPort,
		})
	}()

	replyFn := g.cfg.UDPReplyFunc
	if replyFn == nil {
		replyFn = sendTransparentUDPReply
	}
	buf := make([]byte, 65535)
	for {
		_ = sess.remote.SetReadDeadline(time.Now().Add(idleTimeout))
		n, err := sess.remote.Read(buf)
		if err != nil {
			if os.IsTimeout(err) {
				sess.mu.Lock()
				idle := time.Since(sess.lastSeen) >= idleTimeout
				sess.mu.Unlock()
				if idle {
					return
				}
				continue
			}
			return
		}
		if n > 0 {
			sess.mu.Lock()
			sess.lastSeen = time.Now()
			sess.bytesRX += int64(n)
			_, _ = sess.rxCap.Write(buf[:n])
			sess.mu.Unlock()
			_ = replyFn(sess.origDst, sess.client, buf[:n])
		}
	}
}

// --- Helpers ---

type limitedCapture struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (c *limitedCapture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	rem := c.max - c.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			_, _ = c.buf.Write(p[:rem])
		} else {
			_, _ = c.buf.Write(p)
		}
	}
	return len(p), nil
}

func (c *limitedCapture) Bytes() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.buf.Len() == 0 {
		return nil
	}
	out := make([]byte, c.buf.Len())
	copy(out, c.buf.Bytes())
	return out
}

func splitAddrIPPort(addr net.Addr) (string, int) {
	if addr == nil {
		return "", 0
	}
	switch v := addr.(type) {
	case *net.TCPAddr:
		return normalizeIP(v.IP).String(), v.Port
	case *net.UDPAddr:
		return normalizeIP(v.IP).String(), v.Port
	default:
		h, p := splitHostAndPort(addr.String())
		port, _ := strconv.Atoi(p)
		return normalizeIPString(h), port
	}
}

func defaultSystemDNSUpstream() string {
	// On Ubuntu/Debian with systemd-resolved, /etc/resolv.conf only lists the
	// local stub 127.0.0.53 while real uplink nameservers live in
	// /run/systemd/resolve/resolv.conf. Prefer a real non-loopback resolver when
	// present; otherwise allow 127.0.0.53 (systemd-resolved stub, reachable from
	// host-networked artex-gateway without looping since gateway listens on :15053)
	// before falling back to 8.8.8.8:53.
	var systemdStub string
	for _, path := range []string{"/run/systemd/resolve/resolv.conf", "/etc/resolv.conf"} {
		cfg, err := dns.ClientConfigFromFile(path)
		if err != nil || len(cfg.Servers) == 0 {
			continue
		}
		port := cfg.Port
		if port == "" {
			port = "53"
		}
		for _, s := range cfg.Servers {
			ip := net.ParseIP(strings.TrimSpace(s))
			if ip == nil || ip.IsUnspecified() {
				continue
			}
			if ip.IsLoopback() {
				if ip.String() == "127.0.0.53" && systemdStub == "" {
					systemdStub = net.JoinHostPort(ip.String(), port)
				}
				continue
			}
			return net.JoinHostPort(ip.String(), port)
		}
	}
	if systemdStub != "" {
		return systemdStub
	}
	return "8.8.8.8:53"
}

// FormatProxyContextAuthValue encodes SourceIdentity (plus optional gateway
// token for trusted src_ip/container_id forwarding) into a Basic auth value.
func FormatProxyContextAuthValue(id SourceIdentity, gwToken string) string {
	return FormatTransparentProxyAuthValue(id, "", "", gwToken)
}

// FormatTransparentProxyAuthValue encodes SourceIdentity plus the authoritative
// original transport destination (origDst, literal ip:port) and optional logical
// host (SNI/Host) into an internal Basic Proxy-Authorization value authenticated
// by gwToken.
func FormatTransparentProxyAuthValue(id SourceIdentity, origDst, logicalHost, gwToken string) string {
	q := url.Values{}
	if id.Scope != "" {
		q.Set("sc", id.Scope)
	}
	if id.OwnerID != "" {
		q.Set("ow", id.OwnerID)
	}
	if id.ContainerID != "" {
		q.Set("cid", id.ContainerID)
	}
	if id.SrcIP != "" {
		q.Set("sip", id.SrcIP)
	}
	if id.SessionID != "" {
		q.Set("sid", id.SessionID)
	}
	if id.IntentID > 0 {
		q.Set("iid", strconv.FormatInt(id.IntentID, 10))
	}
	if origDst = parseValidDstIPPort(origDst); origDst != "" {
		q.Set("dst", origDst)
	}
	if logicalHost = strings.TrimSpace(logicalHost); logicalHost != "" && logicalHost != hostOnly(origDst) {
		q.Set("lh", logicalHost)
	}
	if len(q) == 0 {
		return ""
	}
	pwd := "x"
	if gwToken != "" {
		pwd = gwToken
	}
	return base64.StdEncoding.EncodeToString([]byte(proxyContextUserPrefix + q.Encode() + ":" + pwd))
}

// LocalTransparentBackend adapts *Traffic to TransparentBackend for embedded use.
type LocalTransparentBackend struct {
	T *Traffic
}

func (b LocalTransparentBackend) ResolveSource(srcIP string) SourceIdentity {
	return b.T.resolveSource(srcIP, nil)
}

func (b LocalTransparentBackend) CheckOutbound(rawHost, scheme string, src SourceIdentity) *BlockDecision {
	m := b.T.checkOutboundForSource(rawHost, scheme, src)
	if m == nil {
		return nil
	}
	return &BlockDecision{
		Reason:   m.Reason,
		RuleKind: m.RuleKind,
		RuleID:   m.RuleID,
		Pattern:  m.Pattern,
		Source:   m.Source,
	}
}

func (b LocalTransparentBackend) ResolveUpstream(src SourceIdentity) *url.URL {
	return b.T.resolveUpstreamForSource(src)
}

func (b LocalTransparentBackend) IsPassthrough(host string) bool {
	if b.T == nil || host == "" {
		return false
	}
	_, ok := b.T.pass.Load(hostOnly(host))
	return ok
}

func (b LocalTransparentBackend) LookupDNSReverse(ip string) string {
	return b.T.LookupDNSReverse(ip)
}

func (b LocalTransparentBackend) RememberDNS(ip, domain string) {
	b.T.RememberDNS(ip, domain)
}

func (b LocalTransparentBackend) RecordNetFlow(rec NetFlowRecord) {
	_ = b.T.RecordNetFlow(rec)
}

func (b LocalTransparentBackend) RecordDNSQuery(rec DNSQueryRecord) {
	_ = b.T.RecordDNSQuery(rec)
}

func (b LocalTransparentBackend) RecordBlockEvent(ev EgressBlockEvent) {
	if b.T != nil && b.T.blockLog != nil {
		b.T.blockLog.Record(ev)
	}
}

func (b LocalTransparentBackend) UDPPolicy() string {
	if b.T == nil {
		return UDPPolicyBlockOnProxy
	}
	return b.T.UDPPolicy()
}

func (b LocalTransparentBackend) DNSUpstream() string {
	if b.T == nil {
		return ""
	}
	return b.T.DNSUpstream()
}

func (b LocalTransparentBackend) GatewayToken() string {
	if b.T == nil {
		return ""
	}
	return b.T.GatewayToken()
}

func (b LocalTransparentBackend) CaptureEnabled() bool {
	if b.T == nil {
		return true
	}
	return b.T.CaptureEnabled()
}

// Exported helpers on *Traffic for gateway/server policy sync.

func (t *Traffic) SetGatewayToken(token string) {
	if t == nil {
		return
	}
	t.attrMu.Lock()
	t.gatewayToken = strings.TrimSpace(token)
	t.attrMu.Unlock()
}

func (t *Traffic) GatewayToken() string {
	if t == nil {
		return ""
	}
	t.attrMu.RLock()
	defer t.attrMu.RUnlock()
	return t.gatewayToken
}

func (t *Traffic) SetGatewaySettings(udpPolicy, dnsUpstream string) {
	if t == nil {
		return
	}
	t.attrMu.Lock()
	t.udpPolicy = NormalizeUDPPolicy(udpPolicy)
	t.dnsUpstream = strings.TrimSpace(dnsUpstream)
	t.attrMu.Unlock()
}

func (t *Traffic) UDPPolicy() string {
	if t == nil {
		return UDPPolicyBlockOnProxy
	}
	t.attrMu.RLock()
	defer t.attrMu.RUnlock()
	return NormalizeUDPPolicy(t.udpPolicy)
}

func (t *Traffic) DNSUpstream() string {
	if t == nil {
		return ""
	}
	t.attrMu.RLock()
	defer t.attrMu.RUnlock()
	return t.dnsUpstream
}

func (t *Traffic) SetStoreErrorTraffic(enabled bool) {
	if t == nil {
		return
	}
	t.storeErrorTraffic.Store(enabled)
}

func (t *Traffic) StoreErrorTraffic() bool {
	if t == nil {
		return false
	}
	return t.storeErrorTraffic.Load()
}

// SetCaptureEnabled mirrors the traffic_capture switch into the gateway path.
// Never called means enabled, so every existing caller keeps recording.
func (t *Traffic) SetCaptureEnabled(enabled bool) {
	if t == nil {
		return
	}
	t.captureOff.Store(!enabled)
}

// CaptureEnabled reports whether the transparent gateway should still hand
// sniffed HTTP/TLS flows to the recording MITM proxy (#270).
func (t *Traffic) CaptureEnabled() bool {
	if t == nil {
		return true
	}
	return !t.captureOff.Load()
}

// PassthroughHosts returns the list of hostnames currently downgraded to L4 passthrough.
func (t *Traffic) PassthroughHosts() []string {
	if t == nil {
		return nil
	}
	var hosts []string
	t.pass.Range(func(k, _ any) bool {
		if s, ok := k.(string); ok && s != "" {
			hosts = append(hosts, s)
		}
		return true
	})
	return hosts
}

// RecordBlockEvent records an external block event (e.g. ingested from artex-gateway).
func (t *Traffic) RecordBlockEvent(ev EgressBlockEvent) {
	if t == nil || t.blockLog == nil {
		return
	}
	t.blockLog.Record(ev)
}

// SSRFGuardConfigSnapshot returns the active SSRF guard config (if enabled) for gateway sync.
func (t *Traffic) SSRFGuardConfigSnapshot() *SSRFGuardConfig {
	if t == nil {
		return nil
	}
	t.attrMu.RLock()
	defer t.attrMu.RUnlock()
	if t.ssrfCfg == nil {
		return nil
	}
	cp := *t.ssrfCfg
	return &cp
}

// Ensure errors import is used cleanly.
var _ = errors.New
