package traffic

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/miekg/dns"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/checksum"
	"gvisor.dev/gvisor/pkg/tcpip/header"
)

// memTunPipe simulates a Linux TUN L3 packet device in memory so NetstackGateway's
// deferred TCP handshake (SYN-ACK on open vs RST on closed/blocked) can be tested
// deterministically on any OS without CAP_NET_ADMIN.
type memTunPipe struct {
	in  chan []byte
	out chan []byte
	end chan struct{}
}

func newMemTunPipe() *memTunPipe {
	return &memTunPipe{
		in:  make(chan []byte, 64),
		out: make(chan []byte, 64),
		end: make(chan struct{}),
	}
}

func (p *memTunPipe) Read(b []byte) (int, error) {
	select {
	case pkt := <-p.in:
		return copy(b, pkt), nil
	case <-p.end:
		return 0, io.EOF
	}
}

func (p *memTunPipe) Write(b []byte) (int, error) {
	cp := append([]byte(nil), b...)
	select {
	case p.out <- cp:
		return len(b), nil
	case <-p.end:
		return 0, io.ErrClosedPipe
	}
}

func (p *memTunPipe) Close() error {
	select {
	case <-p.end:
	default:
		close(p.end)
	}
	return nil
}

func buildIPv4TCPSYN(srcIP, dstIP net.IP, srcPort, dstPort uint16, seq uint32) []byte {
	const ipLen = header.IPv4MinimumSize
	const tcpLen = header.TCPMinimumSize
	pkt := make([]byte, ipLen+tcpLen)

	ip := header.IPv4(pkt[:ipLen])
	ip.Encode(&header.IPv4Fields{
		TotalLength: uint16(len(pkt)),
		ID:          1,
		TTL:         64,
		Protocol:    uint8(header.TCPProtocolNumber),
		SrcAddr:     header.IPv4(pkt).SourceAddress(), // overwritten below
	})
	copy(pkt[12:16], srcIP.To4())
	copy(pkt[16:20], dstIP.To4())
	ip.SetChecksum(0)
	ip.SetChecksum(^ip.CalculateChecksum())

	tcpHdr := header.TCP(pkt[ipLen:])
	binary.BigEndian.PutUint16(tcpHdr[0:2], srcPort)
	binary.BigEndian.PutUint16(tcpHdr[2:4], dstPort)
	binary.BigEndian.PutUint32(tcpHdr[4:8], seq)
	tcpHdr[12] = (tcpLen / 4) << 4
	tcpHdr[13] = uint8(header.TCPFlagSyn)
	binary.BigEndian.PutUint16(tcpHdr[14:16], 65535)

	xsum := header.PseudoHeaderChecksum(header.TCPProtocolNumber, ip.SourceAddress(), ip.DestinationAddress(), uint16(tcpLen))
	xsum = checksum.Checksum(tcpHdr, xsum)
	tcpHdr.SetChecksum(^xsum)
	return pkt
}

func parseTCPFlags(pkt []byte) (header.TCPFlags, bool) {
	if len(pkt) < header.IPv4MinimumSize+header.TCPMinimumSize || header.IPVersion(pkt) != header.IPv4Version {
		return 0, false
	}
	ip := header.IPv4(pkt)
	if ip.TransportProtocol() != header.TCPProtocolNumber {
		return 0, false
	}
	tcpHdr := header.TCP(pkt[ip.HeaderLength():])
	return tcpHdr.Flags(), true
}

func TestNetstackDeferredTCPHandshakeOpenClosedBlocked(t *testing.T) {
	tr, err := Open(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatalf("open traffic: %v", err)
	}
	defer tr.Close()

	tr.SetSourceResolver(func(srcIP string) (SourceIdentity, bool) {
		if srcIP == "172.30.0.3" {
			return SourceIdentity{Scope: "task", OwnerID: "218", ContainerID: "sbx218", SrcIP: srcIP}, true
		}
		return SourceIdentity{}, false
	})
	tr.SetEgressBlacklist([]EgressBlacklistRule{
		{ID: "blk-1", Enabled: true, Kind: "ip", Pattern: "198.51.100.99"},
	})

	// 1. Start a real open TCP listener on loopback.
	openLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen open: %v", err)
	}
	defer openLn.Close()
	go func() {
		for {
			c, err := openLn.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	openPort := uint16(openLn.Addr().(*net.TCPAddr).Port)

	// 2. Reserve and immediately close a port to guarantee ECONNREFUSED ("closed").
	closedLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen closed probe: %v", err)
	}
	closedPort := uint16(closedLn.Addr().(*net.TCPAddr).Port)
	_ = closedLn.Close()

	pipe := newMemTunPipe()
	ns, err := NewNetstackGateway(pipe, NetstackConfig{
		DialTimeout: 200 * time.Millisecond,
		PeekTimeout: 50 * time.Millisecond,
		DialFunc: func(ctx context.Context, upstream *url.URL, target string, timeout time.Duration) (net.Conn, error) {
			switch target {
			case fmt.Sprintf("203.0.113.10:%d", openPort):
				return dialTCPThroughUpstream(ctx, upstream, fmt.Sprintf("127.0.0.1:%d", openPort), timeout)
			case fmt.Sprintf("203.0.113.10:%d", closedPort):
				return dialTCPThroughUpstream(ctx, upstream, fmt.Sprintf("127.0.0.1:%d", closedPort), timeout)
			case "203.0.113.20:80":
				return nil, context.DeadlineExceeded
			default:
				return dialTCPThroughUpstream(ctx, upstream, target, timeout)
			}
		},
	}, LocalTransparentBackend{T: tr})
	if err != nil {
		t.Fatalf("NewNetstackGateway: %v", err)
	}
	ns.Start()
	defer ns.Close()

	readReplyFlags := func(t *testing.T, label string) header.TCPFlags {
		t.Helper()
		select {
		case pkt := <-pipe.out:
			flags, ok := parseTCPFlags(pkt)
			if !ok {
				t.Fatalf("%s: non-TCP reply packet (%d bytes)", label, len(pkt))
			}
			return flags
		case <-time.After(3 * time.Second):
			t.Fatalf("%s: timed out waiting for reply packet", label)
			return 0
		}
	}

	// Case A: OPEN port => MUST reply SYN+ACK.
	pipe.in <- buildIPv4TCPSYN(net.ParseIP("172.30.0.3"), net.ParseIP("203.0.113.10"), 41001, openPort, 100)
	flagsOpen := readReplyFlags(t, "open port")
	if !flagsOpen.Contains(header.TCPFlagSyn | header.TCPFlagAck) {
		t.Fatalf("open port: expected SYN+ACK, got flags=%v", flagsOpen)
	}

	// Case B: CLOSED port (ECONNREFUSED) => MUST reply RST (NEVER SYN+ACK -> zero nmap false positives!).
	pipe.in <- buildIPv4TCPSYN(net.ParseIP("172.30.0.3"), net.ParseIP("203.0.113.10"), 41002, closedPort, 200)
	flagsClosed := readReplyFlags(t, "closed port")
	if !flagsClosed.Contains(header.TCPFlagRst) || flagsClosed.Contains(header.TCPFlagSyn) {
		t.Fatalf("closed port: expected RST without SYN, got flags=%v", flagsClosed)
	}

	// Case C: FILTERED port (timeout) => MUST drop silently (neither SYN+ACK nor RST!).
	pipe.in <- buildIPv4TCPSYN(net.ParseIP("172.30.0.3"), net.ParseIP("203.0.113.20"), 41004, 80, 250)
	select {
	case pkt := <-pipe.out:
		flags, _ := parseTCPFlags(pkt)
		t.Fatalf("filtered port: expected silent drop, got reply packet with flags=%v", flags)
	case <-time.After(150 * time.Millisecond):
	}

	// Case D: BLACKLISTED IP => MUST reply immediate RST and record net_flows(action=block).
	pipe.in <- buildIPv4TCPSYN(net.ParseIP("172.30.0.3"), net.ParseIP("198.51.100.99"), 41003, 80, 300)
	flagsBlocked := readReplyFlags(t, "blacklisted IP")
	if !flagsBlocked.Contains(header.TCPFlagRst) || flagsBlocked.Contains(header.TCPFlagSyn) {
		t.Fatalf("blacklisted IP: expected RST without SYN, got flags=%v", flagsBlocked)
	}

	deadline := time.Now().Add(2 * time.Second)
	var blocked []NetFlowRecord
	for time.Now().Before(deadline) {
		rows, _, _ := tr.PageNetFlows(NetFlowQuery{OwnerTaskID: "218", Action: "block"}, 0, 10)
		if len(rows) > 0 {
			blocked = rows
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(blocked) != 1 || blocked[0].DstIP != "198.51.100.99" {
		t.Fatalf("expected 1 blocked net_flow for 198.51.100.99, got %+v", blocked)
	}
}

func TestGatewayTokenAttributionAcrossDockerBridge(t *testing.T) {
	tr, err := Open(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatalf("open traffic: %v", err)
	}
	defer tr.Close()

	tr.SetGatewayToken("gw-secret-218")
	tr.SetSourceResolver(func(srcIP string) (SourceIdentity, bool) {
		if srcIP == "172.30.0.3" {
			return SourceIdentity{Scope: "session", OwnerID: "conv-6", ContainerID: "abcdef123456", SrcIP: srcIP}, true
		}
		return SourceIdentity{}, false
	})

	// Simulated docker-proxy source IP (172.19.0.1) carrying valid gateway token must resolve to 172.30.0.3 / session:conv-6.
	authVal := FormatProxyContextAuthValue(SourceIdentity{SrcIP: "172.30.0.3"}, "gw-secret-218")
	h := http.Header{"Proxy-Authorization": []string{"Basic " + authVal}}
	src := tr.resolveSourceForConn("172.19.0.1:51234", h)
	if src.SrcIP != "172.30.0.3" || src.Scope != "session" || src.OwnerID != "conv-6" {
		t.Fatalf("valid gateway token from docker-proxy should preserve attribution, got %+v", src)
	}

	// Wrong token from non-loopback must NOT trust forwarded SrcIP.
	badVal := FormatProxyContextAuthValue(SourceIdentity{SrcIP: "172.30.0.3"}, "wrong-token")
	hBad := http.Header{"Proxy-Authorization": []string{"Basic " + badVal}}
	srcBad := tr.resolveSourceForConn("172.19.0.1:51235", hBad)
	if srcBad.SrcIP != "172.19.0.1" || srcBad.Scope != "" {
		t.Fatalf("invalid gateway token must not spoof attribution, got %+v", srcBad)
	}
}

func TestSSRFGuardHostNetworkModeInfraPorts(t *testing.T) {
	g := newSSRFGuard(SSRFGuardConfig{
		Enabled:         true,
		InfraIPs:        []net.IP{net.ParseIP("192.168.110.238")},
		HostNetworkMode: true,
	})
	if r := g.Check("192.168.110.238:8787"); r == "" {
		t.Fatalf("expected :8787 on host LAN IP to be blocked")
	}
	if r := g.Check("192.168.110.238:8788"); r == "" {
		t.Fatalf("expected :8788 on host LAN IP to be blocked")
	}
	if r := g.Check("192.168.110.238:22"); r != "" {
		t.Fatalf("expected :22 on host LAN IP to remain reachable, got %q", r)
	}
	if r := g.Check("127.0.0.1:80"); r == "" {
		t.Fatalf("expected loopback 127.0.0.1:80 to remain blocked")
	}
}

func buildIPv4ICMPEcho(srcIP, dstIP net.IP, id, seq uint16, payload []byte) []byte {
	totalLen := header.IPv4MinimumSize + header.ICMPv4MinimumSize + len(payload)
	pkt := make([]byte, totalLen)
	ip := header.IPv4(pkt[:header.IPv4MinimumSize])
	ip.Encode(&header.IPv4Fields{
		TotalLength: uint16(totalLen),
		TTL:         64,
		Protocol:    uint8(header.ICMPv4ProtocolNumber),
		SrcAddr:     tcpip.AddrFrom4Slice(srcIP.To4()),
		DstAddr:     tcpip.AddrFrom4Slice(dstIP.To4()),
	})
	ip.SetChecksum(^ip.CalculateChecksum())

	icmp := header.ICMPv4(pkt[header.IPv4MinimumSize:])
	icmp.SetType(header.ICMPv4Echo)
	icmp.SetCode(0)
	icmp.SetIdent(id)
	icmp.SetSequence(seq)
	copy(pkt[header.IPv4MinimumSize+header.ICMPv4MinimumSize:], payload)
	icmp.SetChecksum(0)
	icmp.SetChecksum(header.ICMPv4Checksum(icmp, 0))
	return pkt
}

func TestNetstackAntiSpoofingAndICMPProxy(t *testing.T) {
	tr, err := Open(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatalf("open traffic: %v", err)
	}
	defer tr.Close()
	tr.SetStoreErrorTraffic(true)
	tr.SetEgressBlacklist([]EgressBlacklistRule{{
		ID:      "blk-icmp",
		Kind:    "ip",
		Pattern: "203.0.113.99",
		Enabled: true,
	}})

	pipe := newMemTunPipe()
	ng, err := NewNetstackGateway(pipe, NetstackConfig{
		DialTimeout:    300 * time.Millisecond,
		AllowedSrcCIDR: "172.30.0.0/16",
		DeniedSrcIPs:   []string{"172.30.0.1"},
		ICMPPingFunc: func(_ context.Context, dstIP net.IP, _ uint16, payload []byte) ([]byte, error) {
			if dstIP.String() == "203.0.113.10" {
				return payload, nil
			}
			return nil, context.DeadlineExceeded
		},
	}, LocalTransparentBackend{T: tr})
	if err != nil {
		t.Fatalf("NewNetstackGateway: %v", err)
	}
	ng.Start()
	defer ng.Close()

	// 1. Live host ICMP Echo -> genuine Echo Reply with matching ID/Seq/Payload.
	pipe.in <- buildIPv4ICMPEcho(net.ParseIP("172.30.0.3"), net.ParseIP("203.0.113.10"), 0x1234, 7, []byte("ping-ok"))
	select {
	case resp := <-pipe.out:
		ip4 := header.IPv4(resp)
		if ip4.Protocol() != uint8(header.ICMPv4ProtocolNumber) {
			t.Fatalf("expected ICMPv4 reply, got proto=%d", ip4.Protocol())
		}
		icmp := header.ICMPv4(resp[ip4.HeaderLength():])
		if icmp.Type() != header.ICMPv4EchoReply || icmp.Ident() != 0x1234 || icmp.Sequence() != 7 || string(icmp.Payload()) != "ping-ok" {
			t.Fatalf("unexpected ICMP echo reply: type=%d id=%#x seq=%d payload=%q", icmp.Type(), icmp.Ident(), icmp.Sequence(), string(icmp.Payload()))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ICMP echo reply from live target")
	}

	// 2. Dead host ICMP Echo -> MUST NOT receive a fake local Echo Reply from gVisor.
	pipe.in <- buildIPv4ICMPEcho(net.ParseIP("172.30.0.3"), net.ParseIP("203.0.113.55"), 0x1234, 8, []byte("ping-dead"))
	select {
	case resp := <-pipe.out:
		t.Fatalf("dead host must not receive synthetic reply, got %d bytes", len(resp))
	case <-time.After(250 * time.Millisecond):
	}

	// 3. Blacklisted host ICMP Echo -> no reply + recorded as blocked flow.
	pipe.in <- buildIPv4ICMPEcho(net.ParseIP("172.30.0.3"), net.ParseIP("203.0.113.99"), 0x1234, 9, []byte("ping-blk"))
	select {
	case resp := <-pipe.out:
		t.Fatalf("blacklisted host must not receive reply, got %d bytes", len(resp))
	case <-time.After(200 * time.Millisecond):
	}

	// 4. Spoofed source IP outside AllowedSrcCIDR or equal to gateway IP -> silently dropped.
	pipe.in <- buildIPv4ICMPEcho(net.ParseIP("10.99.0.5"), net.ParseIP("203.0.113.10"), 0x5678, 1, []byte("spoof-ext"))
	pipe.in <- buildIPv4ICMPEcho(net.ParseIP("172.30.0.1"), net.ParseIP("203.0.113.10"), 0x5678, 2, []byte("spoof-gw"))
	select {
	case resp := <-pipe.out:
		t.Fatalf("spoofed source packet must be dropped, got %d bytes", len(resp))
	case <-time.After(200 * time.Millisecond):
	}

	deadline := time.Now().Add(2 * time.Second)
	var flows []NetFlowRecord
	var total int
	for time.Now().Before(deadline) {
		flows, total, err = tr.PageNetFlows(NetFlowQuery{Protocol: "icmp"}, 0, 20)
		if err == nil && total >= 3 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil || total < 3 {
		t.Fatalf("expected >=3 recorded icmp flows (allow/error/block), got total=%d err=%v flows=%+v", total, err, flows)
	}
}

func TestNetstackTCP53DeferredHandshakeNoFalsePositiveAndRealDNS(t *testing.T) {
	tr, err := Open(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatalf("open traffic: %v", err)
	}
	defer tr.Close()
	tr.SetSourceResolver(func(srcIP string) (SourceIdentity, bool) {
		if srcIP == "172.30.0.3" {
			return SourceIdentity{Scope: "task", OwnerID: "53", ContainerID: "sbx53", SrcIP: srcIP}, true
		}
		return SourceIdentity{}, false
	})
	tr.SetEgressBlacklist([]EgressBlacklistRule{
		{ID: "blk-dom", Enabled: true, Kind: "domain", Pattern: "blocked.example"},
	})

	// Start a mock authoritative TCP DNS server returning 198.51.100.77.
	dnsLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mock tcp dns: %v", err)
	}
	defer dnsLn.Close()
	go func() {
		for {
			c, err := dnsLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				for {
					var lb [2]byte
					if _, err := io.ReadFull(conn, lb[:]); err != nil {
						return
					}
					n := int(binary.BigEndian.Uint16(lb[:]))
					buf := make([]byte, n)
					if _, err := io.ReadFull(conn, buf); err != nil {
						return
					}
					req := new(dns.Msg)
					if err := req.Unpack(buf); err != nil {
						return
					}
					resp := new(dns.Msg)
					resp.SetReply(req)
					if len(req.Question) > 0 {
						resp.Answer = append(resp.Answer, &dns.A{
							Hdr: dns.RR_Header{Name: req.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60},
							A:   net.ParseIP("198.51.100.77"),
						})
					}
					packed, err := resp.Pack()
					if err != nil {
						return
					}
					var outLb [2]byte
					binary.BigEndian.PutUint16(outLb[:], uint16(len(packed)))
					_, _ = conn.Write(outLb[:])
					_, _ = conn.Write(packed)
				}
			}(c)
		}
	}()

	pipe := newMemTunPipe()
	ns, err := NewNetstackGateway(pipe, NetstackConfig{
		DialTimeout: 150 * time.Millisecond,
		PeekTimeout: 80 * time.Millisecond,
		DialFunc: func(ctx context.Context, upstream *url.URL, target string, timeout time.Duration) (net.Conn, error) {
			switch target {
			case "203.0.113.74:53":
				return nil, context.DeadlineExceeded
			case "203.0.113.75:53":
				return nil, syscall.ECONNREFUSED
			case "203.0.113.53:53":
				return dialTCPThroughUpstream(ctx, upstream, dnsLn.Addr().String(), timeout)
			default:
				return nil, syscall.ECONNREFUSED
			}
		},
	}, LocalTransparentBackend{T: tr})
	if err != nil {
		t.Fatalf("NewNetstackGateway: %v", err)
	}
	ns.Start()
	defer ns.Close()

	// 1. Filtered external target:53/TCP (repro of 47.116.200.74:53) -> MUST NOT receive SYN-ACK.
	pipe.in <- buildIPv4TCPSYN(net.ParseIP("172.30.0.3"), net.ParseIP("203.0.113.74"), 45001, 53, 1001)
	select {
	case pkt := <-pipe.out:
		flags, ok := parseTCPFlags(pkt)
		t.Fatalf("filtered TCP/53 must drop silently, got tcp=%v flags=%v", ok, flags)
	case <-time.After(300 * time.Millisecond):
	}

	// 2. Closed external target:53/TCP -> MUST receive RST (not SYN-ACK).
	pipe.in <- buildIPv4TCPSYN(net.ParseIP("172.30.0.3"), net.ParseIP("203.0.113.75"), 45002, 53, 1002)
	select {
	case pkt := <-pipe.out:
		flags, ok := parseTCPFlags(pkt)
		if !ok || !flags.Contains(header.TCPFlagRst) || flags.Contains(header.TCPFlagSyn) {
			t.Fatalf("closed TCP/53 expected RST without SYN, got ok=%v flags=%v", ok, flags)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for RST on closed TCP/53")
	}

	// 3. Direct unit check of serveConnectedTCPDNS against real target socket:
	// allowed query gets target's real answer (198.51.100.77) and logs direct-tcp:203.0.113.53:53;
	// blacklisted domain gets REFUSED and logs block without hitting upstream.
	clientSide, gwClient := net.Pipe()
	dstConn, err := net.DialTimeout("tcp4", dnsLn.Addr().String(), time.Second)
	if err != nil {
		t.Fatalf("dial mock dns: %v", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer gwClient.Close()
		sniff, peeked := SniffProtocol(gwClient, 200*time.Millisecond)
		if sniff.Proto != ProtoTCP || !looksLikeTCPDNS(peeked) {
			t.Errorf("expected looksLikeTCPDNS=true, proto=%s", sniff.Proto)
			return
		}
		ns.serveConnectedTCPDNS(peeked, dstConn, SourceIdentity{Scope: "task", OwnerID: "53", SrcIP: "172.30.0.3"}, "203.0.113.53", "direct")
	}()

	sendTCPQuery := func(qname string) *dns.Msg {
		q := new(dns.Msg)
		q.SetQuestion(dns.Fqdn(qname), dns.TypeA)
		packed, err := q.Pack()
		if err != nil {
			t.Fatalf("pack query: %v", err)
		}
		var lb [2]byte
		binary.BigEndian.PutUint16(lb[:], uint16(len(packed)))
		if _, err := clientSide.Write(append(lb[:], packed...)); err != nil {
			t.Fatalf("write query: %v", err)
		}
		var rlb [2]byte
		if _, err := io.ReadFull(clientSide, rlb[:]); err != nil {
			t.Fatalf("read resp len: %v", err)
		}
		rbuf := make([]byte, binary.BigEndian.Uint16(rlb[:]))
		if _, err := io.ReadFull(clientSide, rbuf); err != nil {
			t.Fatalf("read resp: %v", err)
		}
		resp := new(dns.Msg)
		if err := resp.Unpack(rbuf); err != nil {
			t.Fatalf("unpack resp: %v", err)
		}
		return resp
	}

	okResp := sendTCPQuery("ok.example")
	if okResp.Rcode != dns.RcodeSuccess || len(okResp.Answer) != 1 || okResp.Answer[0].(*dns.A).A.String() != "198.51.100.77" {
		t.Fatalf("unexpected real TCP DNS answer: %+v", okResp)
	}
	blkResp := sendTCPQuery("blocked.example")
	if blkResp.Rcode != dns.RcodeRefused {
		t.Fatalf("expected REFUSED for blacklisted domain, got rcode=%d", blkResp.Rcode)
	}
	_ = clientSide.Close()
	<-done

	rows, total, err := tr.PageDNSQueries(DNSQueryFilter{}, 0, 10)
	if err != nil || total != 2 {
		t.Fatalf("expected 2 recorded TCP DNS queries, got total=%d err=%v rows=%+v", total, err, rows)
	}
	var sawOK, sawBlk bool
	for _, r := range rows {
		if r.QName == "ok.example" && r.Action == "allow" && r.Upstream == "direct-tcp:203.0.113.53:53" {
			sawOK = true
		}
		if r.QName == "blocked.example" && r.Action == "block" && r.Upstream == "direct-tcp:203.0.113.53:53" {
			sawBlk = true
		}
	}
	if !sawOK || !sawBlk {
		t.Fatalf("expected both ok (direct-tcp:203.0.113.53:53) and blocked rows, got %+v", rows)
	}
}

func TestProcessDNSQueryToTargetUnderUpstreamProxyNeverSubstitutesHostDNS(t *testing.T) {
	tr, err := Open(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatalf("open traffic: %v", err)
	}
	defer tr.Close()

	// Set a host DNS upstream that MUST NOT be contacted when targetServer is explicit.
	tr.SetGatewaySettings(UDPPolicyBlockOnProxy, "198.51.100.254:53")

	// Mock HTTP CONNECT proxy that records the requested CONNECT target and rejects 47.116.200.74:53.
	proxyLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen proxy: %v", err)
	}
	defer proxyLn.Close()
	var mu sync.Mutex
	var connectTargets []string
	go func() {
		for {
			c, err := proxyLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				br := bufio.NewReader(conn)
				line, err := br.ReadString('\n')
				if err != nil {
					return
				}
				parts := strings.Fields(line)
				if len(parts) >= 2 && parts[0] == "CONNECT" {
					mu.Lock()
					connectTargets = append(connectTargets, parts[1])
					mu.Unlock()
				}
				_, _ = conn.Write([]byte("HTTP/1.1 502 Bad Gateway\r\n\r\n"))
			}(c)
		}
	}()

	proxyURL, _ := url.Parse("http://" + proxyLn.Addr().String())
	tr.SetUpstreamResolver(func(SourceIdentity) (*url.URL, bool) {
		return proxyURL, true
	})

	gw := NewTransparentGateway(TransparentConfig{}, LocalTransparentBackend{T: tr})
	q := new(dns.Msg)
	q.SetQuestion("example.com.", dns.TypeA)
	resp, qerr := gw.ProcessDNSQueryToTarget("172.30.0.3", q, false, "47.116.200.74:53")
	if resp != nil || qerr == nil {
		t.Fatalf("expected (nil, err) when targetServer fails through proxy, got resp=%v err=%v", resp, qerr)
	}

	mu.Lock()
	got := append([]string(nil), connectTargets...)
	mu.Unlock()
	if len(got) != 1 || got[0] != "47.116.200.74:53" {
		t.Fatalf("expected proxy CONNECT to targetServer 47.116.200.74:53 (not host DNSUpstream), got %v", got)
	}
}

func buildIPv4TCPPacket(srcIP, dstIP net.IP, srcPort, dstPort uint16, seq, ack uint32, flags header.TCPFlags) []byte {
	const ipLen = header.IPv4MinimumSize
	const tcpLen = header.TCPMinimumSize
	pkt := make([]byte, ipLen+tcpLen)

	ip := header.IPv4(pkt[:ipLen])
	ip.Encode(&header.IPv4Fields{
		TotalLength: uint16(len(pkt)),
		ID:          2,
		TTL:         64,
		Protocol:    uint8(header.TCPProtocolNumber),
		SrcAddr:     header.IPv4(pkt).SourceAddress(),
	})
	copy(pkt[12:16], srcIP.To4())
	copy(pkt[16:20], dstIP.To4())
	ip.SetChecksum(0)
	ip.SetChecksum(^ip.CalculateChecksum())

	tcpHdr := header.TCP(pkt[ipLen:])
	binary.BigEndian.PutUint16(tcpHdr[0:2], srcPort)
	binary.BigEndian.PutUint16(tcpHdr[2:4], dstPort)
	binary.BigEndian.PutUint32(tcpHdr[4:8], seq)
	binary.BigEndian.PutUint32(tcpHdr[8:12], ack)
	tcpHdr[12] = (tcpLen / 4) << 4
	tcpHdr[13] = uint8(flags)
	binary.BigEndian.PutUint16(tcpHdr[14:16], 65535)

	xsum := header.PseudoHeaderChecksum(header.TCPProtocolNumber, ip.SourceAddress(), ip.DestinationAddress(), uint16(tcpLen))
	xsum = checksum.Checksum(tcpHdr, xsum)
	tcpHdr.SetChecksum(^xsum)
	return pkt
}

func TestNetstackDialSaturationDropsSilentlyAndReleasesSlotAfterDial(t *testing.T) {
	tr, err := Open(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatalf("open traffic: %v", err)
	}
	defer tr.Close()

	// An open listener that holds connections open until test ends.
	openLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen open: %v", err)
	}
	defer openLn.Close()
	go func() {
		for {
			c, err := openLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(io.Discard, conn)
			}(c)
		}
	}()
	openPort := uint16(openLn.Addr().(*net.TCPAddr).Port)

	releaseSlowDial := make(chan struct{})
	defer close(releaseSlowDial)
	slowStarted := make(chan struct{}, 2)

	pipe := newMemTunPipe()
	ns, err := NewNetstackGateway(pipe, NetstackConfig{
		DialTimeout:     2 * time.Second,
		PeekTimeout:     50 * time.Millisecond,
		MaxPendingDials: 1,
		DialFunc: func(ctx context.Context, upstream *url.URL, target string, timeout time.Duration) (net.Conn, error) {
			if target == fmt.Sprintf("203.0.113.10:%d", openPort) {
				return dialTCPThroughUpstream(ctx, upstream, fmt.Sprintf("127.0.0.1:%d", openPort), timeout)
			}
			if target == "203.0.113.20:80" {
				select {
				case slowStarted <- struct{}{}:
				default:
				}
				select {
				case <-releaseSlowDial:
					return nil, context.DeadlineExceeded
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return nil, syscall.ECONNREFUSED
		},
	}, LocalTransparentBackend{T: tr})
	if err != nil {
		t.Fatalf("NewNetstackGateway: %v", err)
	}
	ns.Start()
	defer ns.Close()

	// 1. Occupy the single pending-dial slot with a slow filtered target.
	pipe.in <- buildIPv4TCPSYN(net.ParseIP("172.30.0.3"), net.ParseIP("203.0.113.20"), 46001, 80, 100)
	select {
	case <-slowStarted:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for slow dial to start")
	}

	// 2. While saturated, send another SYN -> MUST drop silently (NO synthetic RST).
	pipe.in <- buildIPv4TCPSYN(net.ParseIP("172.30.0.3"), net.ParseIP("203.0.113.10"), 46002, openPort, 200)
	select {
	case pkt := <-pipe.out:
		flags, ok := parseTCPFlags(pkt)
		t.Fatalf("saturated dialCh must drop silently without synthetic RST, got tcp=%v flags=%v", ok, flags)
	case <-time.After(250 * time.Millisecond):
	}
}

func TestNetstackQuickRSTAfterOpenHandshakeStillRecordsNetFlow(t *testing.T) {
	tr, err := Open(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatalf("open traffic: %v", err)
	}
	defer tr.Close()
	tr.SetSourceResolver(func(srcIP string) (SourceIdentity, bool) {
		if srcIP == "172.30.0.3" {
			return SourceIdentity{Scope: "task", OwnerID: "3", ContainerID: "sbx3", SrcIP: srcIP}, true
		}
		return SourceIdentity{}, false
	})

	// Silent open server (does not close until peer closes, like SSH waiting for client).
	openLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen open: %v", err)
	}
	defer openLn.Close()
	go func() {
		for {
			c, err := openLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(io.Discard, conn)
			}(c)
		}
	}()
	openPort := uint16(openLn.Addr().(*net.TCPAddr).Port)

	pipe := newMemTunPipe()
	ns, err := NewNetstackGateway(pipe, NetstackConfig{
		DialTimeout: 500 * time.Millisecond,
		PeekTimeout: 50 * time.Millisecond,
		DialFunc: func(ctx context.Context, upstream *url.URL, target string, timeout time.Duration) (net.Conn, error) {
			if target == fmt.Sprintf("203.0.113.74:%d", openPort) {
				return dialTCPThroughUpstream(ctx, upstream, fmt.Sprintf("127.0.0.1:%d", openPort), timeout)
			}
			return nil, syscall.ECONNREFUSED
		},
	}, LocalTransparentBackend{T: tr})
	if err != nil {
		t.Fatalf("NewNetstackGateway: %v", err)
	}
	ns.Start()
	defer ns.Close()

	srcIP := net.ParseIP("172.30.0.3")
	dstIP := net.ParseIP("203.0.113.74")
	const clientPort uint16 = 47001
	const clientISN uint32 = 5000

	// Simulate nmap -sT: SYN -> receive SYN-ACK -> immediately send ACK + RST.
	pipe.in <- buildIPv4TCPSYN(srcIP, dstIP, clientPort, openPort, clientISN)
	var srvSeq uint32
	select {
	case pkt := <-pipe.out:
		flags, ok := parseTCPFlags(pkt)
		if !ok || !flags.Contains(header.TCPFlagSyn|header.TCPFlagAck) {
			t.Fatalf("expected SYN-ACK for open port, got ok=%v flags=%v", ok, flags)
		}
		ip := header.IPv4(pkt)
		tcpHdr := header.TCP(pkt[ip.HeaderLength():])
		srvSeq = tcpHdr.SequenceNumber()
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for SYN-ACK")
	}

	pipe.in <- buildIPv4TCPPacket(srcIP, dstIP, clientPort, openPort, clientISN+1, srvSeq+1, header.TCPFlagAck)
	pipe.in <- buildIPv4TCPPacket(srcIP, dstIP, clientPort, openPort, clientISN+1, srvSeq+1, header.TCPFlagRst|header.TCPFlagAck)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		flows, total, err := tr.PageNetFlows(NetFlowQuery{Protocol: "tcp", Action: "allow"}, 0, 10)
		if err == nil && total >= 1 {
			for _, f := range flows {
				if f.DstIP == "203.0.113.74" && f.DstPort == int(openPort) && f.SandboxOwnerID == "3" {
					return
				}
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	flows, total, _ := tr.PageNetFlows(NetFlowQuery{}, 0, 10)
	t.Fatalf("expected allow net_flow for quick-RST nmap -sT hit, got total=%d flows=%+v", total, flows)
}
