package traffic

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
)

func loadProxyCACertPool(t *testing.T, tr *Traffic) *x509.CertPool {
	t.Helper()
	pemBytes, err := os.ReadFile(tr.CACertPath())
	if err != nil {
		t.Fatalf("read MITM CA cert %s: %v", tr.CACertPath(), err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pemBytes) {
		t.Fatalf("failed to parse MITM CA cert")
	}
	return pool
}

func startTestConnectProxy(t *testing.T) (proxyURL string, targets func() []string) {
	return startTestConnectProxyWithRewrite(t, nil)
}

func startTestConnectProxyWithRewrite(t *testing.T, rewrite func(target string) string) (proxyURL string, targets func() []string) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen upstream connect proxy: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	var mu sync.Mutex
	var seen []string

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(client net.Conn) {
				defer client.Close()
				br := bufio.NewReader(client)
				req, err := http.ReadRequest(br)
				if err != nil {
					return
				}
				if req.Method != http.MethodConnect {
					_, _ = io.WriteString(client, "HTTP/1.1 405 Method Not Allowed\r\n\r\n")
					return
				}
				target := req.Host
				mu.Lock()
				seen = append(seen, target)
				mu.Unlock()

				dialTarget := target
				if rewrite != nil {
					dialTarget = rewrite(target)
				}
				up, err := net.DialTimeout("tcp", dialTarget, 3*time.Second)
				if err != nil {
					_, _ = io.WriteString(client, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
					return
				}
				defer up.Close()
				_, _ = io.WriteString(client, "HTTP/1.1 200 Connection Established\r\n\r\n")

				var wg sync.WaitGroup
				wg.Add(2)
				go func() {
					defer wg.Done()
					if br.Buffered() > 0 {
						_, _ = io.CopyN(up, br, int64(br.Buffered()))
					}
					_, _ = io.Copy(up, client)
					if cw, ok := up.(interface{ CloseWrite() error }); ok {
						_ = cw.CloseWrite()
					}
				}()
				go func() {
					defer wg.Done()
					_, _ = io.Copy(client, up)
					if cw, ok := client.(interface{ CloseWrite() error }); ok {
						_ = cw.CloseWrite()
					}
				}()
				wg.Wait()
			}(c)
		}
	}()

	return "http://" + ln.Addr().String(), func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), seen...)
	}
}

// TestTransparentRedirectHTTPPreservesOrigIPPortAndHost verifies #288 in REDIRECT mode:
// HTTP to 127.0.0.1:<non-80-port> with Host: some-other.example.invalid (no port)
// dials 127.0.0.1:<non-80-port> (never DNS-resolves Host and never drops port to 80),
// preserves the client's exact Host header, strips internal Proxy-Authorization,
// handles HTTP/1.0 no-Host and keep-alive varying Hosts, and works with an upstream proxy.
func TestTransparentRedirectHTTPPreservesOrigIPPortAndHost(t *testing.T) {
	tr, proxyAddr := startProxy(t, false)
	tr.SetGatewayToken("gw-tok-288-http")
	tr.SetSourceResolver(func(srcIP string) (SourceIdentity, bool) {
		if srcIP == "127.0.0.1" {
			return SourceIdentity{Scope: "task", OwnerID: "288", ContainerID: "c288", SrcIP: "172.30.0.88"}, true
		}
		return SourceIdentity{}, false
	})

	var (
		mu             sync.Mutex
		receivedHosts  []string
		receivedPaths  []string
		receivedBodies []string
		sawProxyAuth   atomic.Bool
	)
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "" {
			sawProxyAuth.Store(true)
		}
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		receivedHosts = append(receivedHosts, r.Host)
		receivedPaths = append(receivedPaths, r.URL.RequestURI())
		receivedBodies = append(receivedBodies, string(b))
		mu.Unlock()
		w.Header().Set("Content-Type", "text/plain")
		_, _ = fmt.Fprintf(w, "hit-host=%s path=%s", r.Host, r.URL.Path)
	}))
	defer targetSrv.Close()

	tu, _ := url.Parse(targetSrv.URL)
	dstIPStr, dstPortStr, _ := net.SplitHostPort(tu.Host)
	dstPort, _ := strconv.Atoi(dstPortStr)
	if dstPort == 80 {
		t.Fatalf("expected non-80 ephemeral port, got %d", dstPort)
	}

	gw := NewTransparentGateway(TransparentConfig{
		TCPAddr:       "127.0.0.1:0",
		MITMProxyAddr: proxyAddr,
		PeekTimeout:   200 * time.Millisecond,
		OrigDstResolver: func(_ net.Conn) (net.IP, int, error) {
			return net.ParseIP(dstIPStr), dstPort, nil
		},
	}, LocalTransparentBackend{T: tr})
	if err := gw.Start(); err != nil {
		t.Fatalf("start transparent gateway: %v", err)
	}
	defer gw.Close()

	// 1. Direct upstream: HTTP/1.1 keep-alive with two different non-existent Host headers (no port).
	conn, err := net.DialTimeout("tcp", gw.TCPAddr(), 2*time.Second)
	if err != nil {
		t.Fatalf("dial gateway: %v", err)
	}
	defer conn.Close()
	br := bufio.NewReader(conn)

	req1 := "GET /first?q=1 HTTP/1.1\r\nHost: some-other.example.invalid\r\n\r\n"
	if _, err := io.WriteString(conn, req1); err != nil {
		t.Fatalf("write req1: %v", err)
	}
	resp1, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet})
	if err != nil {
		t.Fatalf("read resp1: %v", err)
	}
	body1, _ := io.ReadAll(resp1.Body)
	_ = resp1.Body.Close()
	if resp1.StatusCode != 200 || string(body1) != "hit-host=some-other.example.invalid path=/first" {
		t.Fatalf("resp1 status=%d body=%q", resp1.StatusCode, string(body1))
	}

	req2 := "POST /second HTTP/1.1\r\nHost: vhost-two.example.invalid\r\nContent-Length: 7\r\nConnection: close\r\n\r\npayload"
	if _, err := io.WriteString(conn, req2); err != nil {
		t.Fatalf("write req2: %v", err)
	}
	resp2, err := http.ReadResponse(br, &http.Request{Method: http.MethodPost})
	if err != nil {
		t.Fatalf("read resp2: %v", err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if resp2.StatusCode != 200 || string(body2) != "hit-host=vhost-two.example.invalid path=/second" {
		t.Fatalf("resp2 status=%d body=%q", resp2.StatusCode, string(body2))
	}

	// 2. HTTP/1.0 with no Host header -> still reaches 127.0.0.1:<dstPort>.
	conn3, err := net.DialTimeout("tcp", gw.TCPAddr(), 2*time.Second)
	if err != nil {
		t.Fatalf("dial gateway (no-host): %v", err)
	}
	_, _ = io.WriteString(conn3, "GET /no-host HTTP/1.0\r\n\r\n")
	raw3, _ := io.ReadAll(conn3)
	_ = conn3.Close()
	if !strings.Contains(string(raw3), "hit-host="+tu.Host+" path=/no-host") {
		t.Fatalf("unexpected no-host response: %q", string(raw3))
	}

	// 3. Configured upstream HTTP CONNECT proxy -> upstream proxy MUST receive CONNECT 127.0.0.1:<dstPort>,
	// NOT some-other.example.invalid:80, while target still receives Host: via-proxy.example.invalid.
	upProxyURL, upTargets := startTestConnectProxy(t)
	if err := tr.SetUpstreamProxy(upProxyURL); err != nil {
		t.Fatalf("SetUpstreamProxy: %v", err)
	}
	conn4, err := net.DialTimeout("tcp", gw.TCPAddr(), 2*time.Second)
	if err != nil {
		t.Fatalf("dial gateway (upstream proxy): %v", err)
	}
	_, _ = io.WriteString(conn4, "GET /via-proxy HTTP/1.1\r\nHost: via-proxy.example.invalid\r\nConnection: close\r\n\r\n")
	raw4, _ := io.ReadAll(conn4)
	_ = conn4.Close()
	if !strings.Contains(string(raw4), "hit-host=via-proxy.example.invalid path=/via-proxy") {
		t.Fatalf("unexpected upstream-proxy response: %q", string(raw4))
	}
	gotTargets := upTargets()
	if len(gotTargets) != 1 || gotTargets[0] != tu.Host {
		t.Fatalf("upstream proxy CONNECT targets=%v, want [%s]", gotTargets, tu.Host)
	}

	if sawProxyAuth.Load() {
		t.Fatal("upstream target saw leaked Proxy-Authorization header")
	}

	mu.Lock()
	defer mu.Unlock()
	wantHosts := []string{"some-other.example.invalid", "vhost-two.example.invalid", tu.Host, "via-proxy.example.invalid"}
	if len(receivedHosts) != len(wantHosts) {
		t.Fatalf("receivedHosts=%v, want %v", receivedHosts, wantHosts)
	}
	for i, w := range wantHosts {
		if receivedHosts[i] != w {
			t.Fatalf("receivedHosts[%d]=%q, want %q", i, receivedHosts[i], w)
		}
	}
	if receivedBodies[1] != "payload" {
		t.Fatalf("POST body=%q, want %q", receivedBodies[1], "payload")
	}

	// Verify exchanges recorded accurately in SQLite with task attribution.
	deadline := time.Now().Add(2 * time.Second)
	var rows []ExchangeMeta
	for time.Now().Before(deadline) {
		ex, _, _ := tr.Page(PageQuery{OwnerTaskID: "288", RespMin: -1, RespMax: -1}, 0, 20)
		if len(ex) >= 4 {
			rows = ex
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if len(rows) < 4 {
		t.Fatalf("expected >=4 recorded HTTP exchanges for task 288, got %d (%+v)", len(rows), rows)
	}
	var sawLogicalHost bool
	for _, r := range rows {
		if r.Host == "some-other.example.invalid" {
			sawLogicalHost = true
			reqHead, _, err := tr.Get(r.ID)
			if err != nil {
				t.Fatalf("tr.Get(%s): %v", r.ID, err)
			}
			if strings.Contains(reqHead, "Proxy-Authorization") {
				t.Fatalf("recorded request leaked internal Proxy-Authorization:\n%s", reqHead)
			}
			if !strings.Contains(reqHead, "Host: some-other.example.invalid") {
				t.Fatalf("recorded request missing Host header:\n%s", reqHead)
			}
		}
	}
	if !sawLogicalHost {
		t.Fatalf("expected recorded exchange for some-other.example.invalid, got %+v", rows)
	}
}

// TestTransparentRedirectTLSPreservesOrigIPPortAndSNI verifies #288 for HTTPS in REDIRECT mode:
// TLS to 127.0.0.1:<non-443-port> with SNI some-other.example.invalid dials 127.0.0.1:<non-443-port>
// (does NOT DNS-resolve SNI), preserves SNI on the upstream TLS handshake, mints a valid MITM cert
// for the SNI, preserves Host, and works both directly and through an upstream proxy.
func TestTransparentRedirectTLSPreservesOrigIPPortAndSNI(t *testing.T) {
	tr, proxyAddr := startProxy(t, false)
	tr.SetGatewayToken("gw-tok-288-tls")
	tr.SetSourceResolver(func(srcIP string) (SourceIdentity, bool) {
		if srcIP == "127.0.0.1" {
			return SourceIdentity{Scope: "task", OwnerID: "289", ContainerID: "c289", SrcIP: "172.30.0.89"}, true
		}
		return SourceIdentity{}, false
	})

	var (
		mu           sync.Mutex
		receivedSNIs []string
		receivedHost []string
	)
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sni := ""
		if r.TLS != nil {
			sni = r.TLS.ServerName
		}
		mu.Lock()
		receivedSNIs = append(receivedSNIs, sni)
		receivedHost = append(receivedHost, r.Host)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/plain")
		_, _ = fmt.Fprintf(w, "tls-sni=%s host=%s", sni, r.Host)
	}))
	defer tlsSrv.Close()

	tu, _ := url.Parse(tlsSrv.URL)
	dstIPStr, dstPortStr, _ := net.SplitHostPort(tu.Host)
	dstPort, _ := strconv.Atoi(dstPortStr)
	if dstPort == 443 {
		t.Fatalf("expected non-443 ephemeral port, got %d", dstPort)
	}

	gw := NewTransparentGateway(TransparentConfig{
		TCPAddr:       "127.0.0.1:0",
		MITMProxyAddr: proxyAddr,
		PeekTimeout:   200 * time.Millisecond,
		OrigDstResolver: func(_ net.Conn) (net.IP, int, error) {
			return net.ParseIP(dstIPStr), dstPort, nil
		},
	}, LocalTransparentBackend{T: tr})
	if err := gw.Start(); err != nil {
		t.Fatalf("start transparent gateway: %v", err)
	}
	defer gw.Close()

	caPool := loadProxyCACertPool(t, tr)

	doTLSReq := func(sni, hostHeader, path string) string {
		t.Helper()
		rawConn, err := net.DialTimeout("tcp", gw.TCPAddr(), 2*time.Second)
		if err != nil {
			t.Fatalf("dial gateway: %v", err)
		}
		tlsConn := tls.Client(rawConn, &tls.Config{
			ServerName: sni,
			RootCAs:    caPool, // verifies go-mitmproxy minted a cert matching SNI
		})
		defer tlsConn.Close()
		if err := tlsConn.Handshake(); err != nil {
			t.Fatalf("TLS handshake (sni=%s): %v", sni, err)
		}
		_, err = fmt.Fprintf(tlsConn, "GET %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", path, hostHeader)
		if err != nil {
			t.Fatalf("write HTTPS request: %v", err)
		}
		resp, err := http.ReadResponse(bufio.NewReader(tlsConn), &http.Request{Method: http.MethodGet})
		if err != nil {
			t.Fatalf("read HTTPS response: %v", err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 {
			t.Fatalf("HTTPS status=%d body=%q", resp.StatusCode, string(b))
		}
		return string(b)
	}

	// 1. Direct upstream TLS MITM.
	got1 := doTLSReq("some-other.example.invalid", "some-other.example.invalid", "/tls-direct")
	if got1 != "tls-sni=some-other.example.invalid host=some-other.example.invalid" {
		t.Fatalf("unexpected direct TLS response: %q", got1)
	}

	// 2. Upstream proxy TLS MITM: proxy MUST receive CONNECT 127.0.0.1:<dstPort> (not SNI).
	upProxyURL, upTargets := startTestConnectProxy(t)
	if err := tr.SetUpstreamProxy(upProxyURL); err != nil {
		t.Fatalf("SetUpstreamProxy: %v", err)
	}
	got2 := doTLSReq("proxied-sni.example.invalid", "proxied-sni.example.invalid", "/tls-proxied")
	if got2 != "tls-sni=proxied-sni.example.invalid host=proxied-sni.example.invalid" {
		t.Fatalf("unexpected proxied TLS response: %q", got2)
	}
	targets := upTargets()
	if len(targets) != 1 || targets[0] != tu.Host {
		t.Fatalf("upstream proxy CONNECT targets=%v, want [%s]", targets, tu.Host)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(receivedSNIs) != 2 || receivedSNIs[0] != "some-other.example.invalid" || receivedSNIs[1] != "proxied-sni.example.invalid" {
		t.Fatalf("receivedSNIs=%v", receivedSNIs)
	}
	if len(receivedHost) != 2 || receivedHost[0] != "some-other.example.invalid" || receivedHost[1] != "proxied-sni.example.invalid" {
		t.Fatalf("receivedHost=%v", receivedHost)
	}

	// Verify decrypted HTTPS exchanges were recorded in SQLite with task attribution.
	deadline := time.Now().Add(2 * time.Second)
	var rows []ExchangeMeta
	for time.Now().Before(deadline) {
		ex, _, _ := tr.Page(PageQuery{OwnerTaskID: "289", RespMin: -1, RespMax: -1}, 0, 10)
		if len(ex) >= 2 {
			rows = ex
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if len(rows) < 2 {
		t.Fatalf("expected >=2 recorded HTTPS exchanges for task 289, got %d (%+v)", len(rows), rows)
	}
}

// buildClientNetstack creates an in-memory client TCP/IP stack wired to pipe so
// tests can dial real HTTP/TLS connections over L3 packets directly into NetstackGateway.
func buildClientNetstack(t *testing.T, pipe *memTunPipe, clientIP net.IP) (*stack.Stack, func()) {
	t.Helper()
	ep := channel.New(256, 1500, "")
	s := stack.New(stack.Options{
		NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol},
	})
	const nicID tcpip.NICID = 1
	if err := s.CreateNIC(nicID, ep); err != nil {
		t.Fatalf("client stack CreateNIC: %v", err)
	}
	addr := tcpip.ProtocolAddress{
		Protocol:          ipv4.ProtocolNumber,
		AddressWithPrefix: tcpip.AddrFrom4Slice(clientIP.To4()).WithPrefix(),
	}
	if err := s.AddProtocolAddress(nicID, addr, stack.AddressProperties{}); err != nil {
		t.Fatalf("client stack AddProtocolAddress: %v", err)
	}
	s.SetRouteTable([]tcpip.Route{
		{Destination: header.IPv4EmptySubnet, NIC: nicID},
	})

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(2)
	// Client stack outbound -> gateway TUN inbound.
	go func() {
		defer wg.Done()
		for {
			pkt := ep.ReadContext(ctx)
			if pkt == nil {
				return
			}
			v := pkt.ToView()
			raw := append([]byte(nil), v.AsSlice()...)
			v.Release()
			pkt.DecRef()
			select {
			case pipe.in <- raw:
			case <-ctx.Done():
				return
			}
		}
	}()
	// Gateway TUN outbound -> client stack inbound.
	go func() {
		defer wg.Done()
		for {
			select {
			case raw := <-pipe.out:
				pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{
					Payload: buffer.MakeWithData(raw),
				})
				ep.InjectInbound(ipv4.ProtocolNumber, pkt)
				pkt.DecRef()
			case <-ctx.Done():
				return
			}
		}
	}()

	cleanup := func() {
		cancel()
		ep.Close()
		s.Destroy()
		wg.Wait()
	}
	return s, cleanup
}

// TestNetstackTUNHTTPAndTLSPreserveOrigIPPort verifies #288 end-to-end on the TUN/netstack
// path (real gVisor client stack -> NetstackGateway -> go-mitmproxy -> real local HTTP/TLS
// listeners on non-standard ports) with unresolvable Host/SNI domains.
func TestNetstackTUNHTTPAndTLSPreserveOrigIPPort(t *testing.T) {
	tr, proxyAddr := startProxy(t, false)
	tr.SetGatewayToken("gw-tok-288-tun")
	tr.SetSourceResolver(func(srcIP string) (SourceIdentity, bool) {
		if srcIP == "172.30.0.44" {
			return SourceIdentity{Scope: "task", OwnerID: "2880", ContainerID: "tun288", SrcIP: srcIP}, true
		}
		return SourceIdentity{}, false
	})

	// Real local HTTP server on non-80 port.
	var httpGotHost atomic.Value
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpGotHost.Store(r.Host)
		_, _ = fmt.Fprintf(w, "tun-http-ok host=%s", r.Host)
	}))
	defer httpSrv.Close()
	httpURL, _ := url.Parse(httpSrv.URL)
	_, httpPortStr, _ := net.SplitHostPort(httpURL.Host)
	httpPort, _ := strconv.Atoi(httpPortStr)

	// Real local TLS server on non-443 port.
	var tlsGotSNI, tlsGotHost atomic.Value
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS != nil {
			tlsGotSNI.Store(r.TLS.ServerName)
		}
		tlsGotHost.Store(r.Host)
		_, _ = fmt.Fprintf(w, "tun-tls-ok sni=%s host=%s", r.TLS.ServerName, r.Host)
	}))
	defer tlsSrv.Close()
	tlsURL, _ := url.Parse(tlsSrv.URL)
	_, tlsPortStr, _ := net.SplitHostPort(tlsURL.Host)
	tlsPort, _ := strconv.Atoi(tlsPortStr)

	// Use RFC 5737 TEST-NET-3 IP (203.0.113.10) across the virtual TUN interface
	// because gVisor drops 127.0.0.0/8 on non-loopback NICs as Martian packets.
	// The test upstream CONNECT proxy records the exact dial target requested by
	// go-mitmproxy and routes 203.0.113.10:<port> to our local httptest listeners.
	const virtDstIP = "203.0.113.10"
	wantHTTPTgt := net.JoinHostPort(virtDstIP, httpPortStr)
	wantTLSTgt := net.JoinHostPort(virtDstIP, tlsPortStr)

	// Also seed reverse DNS cache for virtDstIP to prove rDNS never overrides origIP!
	tr.RememberDNS(virtDstIP, "rdns-decoy.example.invalid")

	upProxyURL, upTargets := startTestConnectProxyWithRewrite(t, func(target string) string {
		switch target {
		case wantHTTPTgt:
			return httpURL.Host
		case wantTLSTgt:
			return tlsURL.Host
		default:
			return target
		}
	})
	if err := tr.SetUpstreamProxy(upProxyURL); err != nil {
		t.Fatalf("SetUpstreamProxy: %v", err)
	}

	var (
		deferredMu      sync.Mutex
		deferredTargets []string
	)
	pipe := newMemTunPipe()
	ns, err := NewNetstackGateway(pipe, NetstackConfig{
		MITMProxyAddr: proxyAddr,
		DialTimeout:   2 * time.Second,
		PeekTimeout:   200 * time.Millisecond,
		DialFunc: func(ctx context.Context, upstream *url.URL, target string, timeout time.Duration) (net.Conn, error) {
			deferredMu.Lock()
			deferredTargets = append(deferredTargets, target)
			deferredMu.Unlock()
			return dialTCPThroughUpstream(ctx, upstream, target, timeout)
		},
	}, LocalTransparentBackend{T: tr})
	if err != nil {
		t.Fatalf("NewNetstackGateway: %v", err)
	}
	ns.Start()
	defer ns.Close()

	clientStack, stopClient := buildClientNetstack(t, pipe, net.ParseIP("172.30.0.44"))
	defer stopClient()

	// 1. TUN HTTP to 203.0.113.10:<httpPort> with Host: tun-vhost.example.invalid (no port).
	httpConn, err := gonet.DialTCP(clientStack, tcpip.FullAddress{
		NIC:  1,
		Addr: tcpip.AddrFrom4Slice(net.ParseIP(virtDstIP).To4()),
		Port: uint16(httpPort),
	}, ipv4.ProtocolNumber)
	if err != nil {
		t.Fatalf("gonet.DialTCP HTTP: %v", err)
	}
	_, err = io.WriteString(httpConn, "GET /tun-check HTTP/1.1\r\nHost: tun-vhost.example.invalid\r\nConnection: close\r\n\r\n")
	if err != nil {
		t.Fatalf("write TUN HTTP: %v", err)
	}
	httpResp, err := http.ReadResponse(bufio.NewReader(httpConn), &http.Request{Method: http.MethodGet})
	if err != nil {
		t.Fatalf("read TUN HTTP resp: %v", err)
	}
	httpBody, _ := io.ReadAll(httpResp.Body)
	_ = httpResp.Body.Close()
	_ = httpConn.Close()
	if httpResp.StatusCode != 200 || string(httpBody) != "tun-http-ok host=tun-vhost.example.invalid" {
		t.Fatalf("TUN HTTP status=%d body=%q", httpResp.StatusCode, string(httpBody))
	}
	if got, _ := httpGotHost.Load().(string); got != "tun-vhost.example.invalid" {
		t.Fatalf("TUN HTTP upstream Host=%q, want tun-vhost.example.invalid", got)
	}

	// 2. TUN HTTPS to 203.0.113.10:<tlsPort> with SNI: tun-sni.example.invalid.
	caPool := loadProxyCACertPool(t, tr)
	tlsTCP, err := gonet.DialTCP(clientStack, tcpip.FullAddress{
		NIC:  1,
		Addr: tcpip.AddrFrom4Slice(net.ParseIP(virtDstIP).To4()),
		Port: uint16(tlsPort),
	}, ipv4.ProtocolNumber)
	if err != nil {
		t.Fatalf("gonet.DialTCP TLS: %v", err)
	}
	tlsConn := tls.Client(tlsTCP, &tls.Config{
		ServerName: "tun-sni.example.invalid",
		RootCAs:    caPool,
	})
	if err := tlsConn.Handshake(); err != nil {
		t.Fatalf("TUN TLS handshake: %v", err)
	}
	_, err = io.WriteString(tlsConn, "GET /tun-tls HTTP/1.1\r\nHost: tun-sni.example.invalid\r\nConnection: close\r\n\r\n")
	if err != nil {
		t.Fatalf("write TUN HTTPS: %v", err)
	}
	tlsResp, err := http.ReadResponse(bufio.NewReader(tlsConn), &http.Request{Method: http.MethodGet})
	if err != nil {
		t.Fatalf("read TUN HTTPS resp: %v", err)
	}
	tlsBody, _ := io.ReadAll(tlsResp.Body)
	_ = tlsResp.Body.Close()
	_ = tlsConn.Close()
	if tlsResp.StatusCode != 200 || string(tlsBody) != "tun-tls-ok sni=tun-sni.example.invalid host=tun-sni.example.invalid" {
		t.Fatalf("TUN HTTPS status=%d body=%q", tlsResp.StatusCode, string(tlsBody))
	}
	if got, _ := tlsGotSNI.Load().(string); got != "tun-sni.example.invalid" {
		t.Fatalf("TUN HTTPS upstream SNI=%q, want tun-sni.example.invalid", got)
	}
	if got, _ := tlsGotHost.Load().(string); got != "tun-sni.example.invalid" {
		t.Fatalf("TUN HTTPS upstream Host=%q, want tun-sni.example.invalid", got)
	}

	// Verify BOTH deferred handshakes AND go-mitmproxy dials strictly used 203.0.113.10:<origPort>
	// (never rDNS, never Host header, never SNI, never default port 80/443).
	deferredMu.Lock()
	gotDeferred := append([]string(nil), deferredTargets...)
	deferredMu.Unlock()
	if len(gotDeferred) != 2 || gotDeferred[0] != wantHTTPTgt || gotDeferred[1] != wantTLSTgt {
		t.Fatalf("deferred handshake targets=%v, want [%s %s]", gotDeferred, wantHTTPTgt, wantTLSTgt)
	}
	gotUpstream := upTargets()
	// 2 deferred handshake probes + 2 MITM upstream dials = 4 total CONNECTs, all to virtDstIP:<origPort>.
	if len(gotUpstream) != 4 || gotUpstream[0] != wantHTTPTgt || gotUpstream[1] != wantHTTPTgt || gotUpstream[2] != wantTLSTgt || gotUpstream[3] != wantTLSTgt {
		t.Fatalf("upstream CONNECT targets=%v, want [%s %s %s %s]", gotUpstream, wantHTTPTgt, wantHTTPTgt, wantTLSTgt, wantTLSTgt)
	}

	// Verify both HTTP and HTTPS exchanges recorded under task 2880.
	deadline := time.Now().Add(2 * time.Second)
	var rows []ExchangeMeta
	for time.Now().Before(deadline) {
		ex, _, _ := tr.Page(PageQuery{OwnerTaskID: "2880", RespMin: -1, RespMax: -1}, 0, 10)
		if len(ex) >= 2 {
			rows = ex
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if len(rows) < 2 {
		t.Fatalf("expected >=2 recorded TUN exchanges for task 2880, got %d (%+v)", len(rows), rows)
	}
}

// TestClientSpoofedMetadataHeaderCannotOverrideOrigDst verifies that:
// 1. A client behind TransparentGateway sending a forged internal Proxy-Authorization
//    header pointing at a decoy server cannot override the real origIP:dstPort.
// 2. An untrusted client talking directly to go-mitmproxy with a wrong gateway token
//    cannot inject origDst to redirect traffic to a decoy server.
// 3. SSRF guard / egress blacklist still blocks both logical Host and pinned origDst.
func TestClientSpoofedMetadataHeaderCannotOverrideOrigDst(t *testing.T) {
	tr, proxyAddr := startProxy(t, false)
	tr.SetGatewayToken("real-gateway-secret")

	var realHits, decoyHits atomic.Int32
	realSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		realHits.Add(1)
		_, _ = io.WriteString(w, "real-server")
	}))
	defer realSrv.Close()

	decoySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		decoyHits.Add(1)
		_, _ = io.WriteString(w, "decoy-server")
	}))
	defer decoySrv.Close()

	realURL, _ := url.Parse(realSrv.URL)
	realIP, realPortStr, _ := net.SplitHostPort(realURL.Host)
	realPort, _ := strconv.Atoi(realPortStr)
	decoyURL, _ := url.Parse(decoySrv.URL)

	gw := NewTransparentGateway(TransparentConfig{
		TCPAddr:       "127.0.0.1:0",
		MITMProxyAddr: proxyAddr,
		PeekTimeout:   200 * time.Millisecond,
		OrigDstResolver: func(_ net.Conn) (net.IP, int, error) {
			return net.ParseIP(realIP), realPort, nil
		},
	}, LocalTransparentBackend{T: tr})
	if err := gw.Start(); err != nil {
		t.Fatalf("start gateway: %v", err)
	}
	defer gw.Close()

	// 1. Client behind transparent gateway sends forged Proxy-Authorization pointing to decoySrv
	// (even with the real gateway secret!). forwardHTTPToMITM MUST overwrite it with realIP:realPort.
	forgedAuth := FormatTransparentProxyAuthValue(SourceIdentity{Scope: "task", OwnerID: "evil"}, decoyURL.Host, "evil.example", "real-gateway-secret")
	conn, err := net.DialTimeout("tcp", gw.TCPAddr(), 2*time.Second)
	if err != nil {
		t.Fatalf("dial gateway: %v", err)
	}
	_, _ = fmt.Fprintf(conn, "GET /spoof HTTP/1.1\r\nHost: some-other.example.invalid\r\nProxy-Authorization: Basic %s\r\nConnection: close\r\n\r\n", forgedAuth)
	rawResp, _ := io.ReadAll(conn)
	_ = conn.Close()
	if !strings.Contains(string(rawResp), "real-server") {
		t.Fatalf("expected real-server response, got %q", string(rawResp))
	}
	if decoyHits.Load() != 0 || realHits.Load() != 1 {
		t.Fatalf("realHits=%d decoyHits=%d, want 1/0", realHits.Load(), decoyHits.Load())
	}

	// 2. Untrusted client connecting directly to go-mitmproxy with wrong gateway token
	// sends forged dst=decoySrv while requesting realSrv -> MUST hit realSrv, NOT decoySrv.
	wrongTokenAuth := FormatTransparentProxyAuthValue(SourceIdentity{SrcIP: "172.30.0.9"}, decoyURL.Host, "", "wrong-token")
	directConn, err := net.DialTimeout("tcp", proxyAddr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial proxy directly: %v", err)
	}
	_, _ = fmt.Fprintf(directConn, "GET %s/direct HTTP/1.1\r\nHost: %s\r\nProxy-Authorization: Basic %s\r\nConnection: close\r\n\r\n", realSrv.URL, realURL.Host, wrongTokenAuth)
	directResp, _ := io.ReadAll(directConn)
	_ = directConn.Close()
	if !strings.Contains(string(directResp), "real-server") {
		t.Fatalf("expected direct request to reach real-server, got %q", string(directResp))
	}
	if decoyHits.Load() != 0 || realHits.Load() != 2 {
		t.Fatalf("after direct spoof attempt: realHits=%d decoyHits=%d, want 2/0", realHits.Load(), decoyHits.Load())
	}

	// 3. Direct unit checks on resolveConnContextWithMode:
	// - Non-loopback caller without token when gatewayToken is empty MUST NOT be trusted for origDst.
	trNoTok, err := Open(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatalf("open trNoTok: %v", err)
	}
	defer trNoTok.Close()
	spoofHdr := http.Header{"Proxy-Authorization": []string{"Basic " + FormatTransparentProxyAuthValue(SourceIdentity{SrcIP: "172.30.0.2"}, decoyURL.Host, "", "")}}
	ctxNonLoopback := trNoTok.resolveConnContext("172.30.0.2:55555", spoofHdr)
	if ctxNonLoopback.gwTrusted || ctxNonLoopback.origDst != "" {
		t.Fatalf("non-loopback caller must not supply origDst: %+v", ctxNonLoopback)
	}
	if spoofHdr.Get("Proxy-Authorization") != "" {
		t.Fatal("forged Proxy-Authorization header was not stripped")
	}

	// - Inside-TLS client header must not overwrite an authenticated CONNECT entry.
	authHdr := http.Header{"Proxy-Authorization": []string{"Basic " + FormatTransparentProxyAuthValue(SourceIdentity{Scope: "task", OwnerID: "55", SrcIP: "172.30.0.55"}, realURL.Host, "ok.example", "real-gateway-secret")}}
	tr.resolveConnContext("172.19.0.1:44444", authHdr)
	innerSpoof := http.Header{"Proxy-Authorization": []string{"Basic " + FormatTransparentProxyAuthValue(SourceIdentity{Scope: "task", OwnerID: "999", SrcIP: "172.30.0.99"}, decoyURL.Host, "evil.example", "bad")}}
	inside := tr.resolveConnContextWithMode("172.19.0.1:44444", innerSpoof, true)
	if inside.src.OwnerID != "55" || inside.origDst != realURL.Host {
		t.Fatalf("inside-TLS spoof altered authenticated conn context: %+v", inside)
	}
	if innerSpoof.Get("Proxy-Authorization") != "" {
		t.Fatal("inside-TLS artexctx Proxy-Authorization was not stripped")
	}

	// 4. SSRF guard still blocks loopback origDst even when Host header is an external domain!
	tr.EnableSSRFGuard(SSRFGuardConfig{Enabled: true})
	blockedConn, err := net.DialTimeout("tcp", gw.TCPAddr(), 2*time.Second)
	if err != nil {
		t.Fatalf("dial gateway (ssrf): %v", err)
	}
	_, _ = io.WriteString(blockedConn, "GET /ssrf HTTP/1.1\r\nHost: allowed-external.example\r\nConnection: close\r\n\r\n")
	blockedResp, _ := io.ReadAll(blockedConn)
	_ = blockedConn.Close()
	if strings.Contains(string(blockedResp), "real-server") || realHits.Load() != 2 {
		t.Fatalf("SSRF guard failed to block loopback origDst: resp=%q realHits=%d", string(blockedResp), realHits.Load())
	}
}
