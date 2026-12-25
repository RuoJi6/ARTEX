package traffic

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"
)

// TestTransparentGatewayHonorsCaptureToggle covers #270: with traffic capture
// off, the transparent gateway must relay HTTP at L4 instead of feeding it to
// the recording MITM proxy, so the exchange + full-text index stop growing.
func TestTransparentGatewayHonorsCaptureToggle(t *testing.T) {
	tr, proxyAddr := startProxy(t, false)
	tr.SetSourceResolver(func(srcIP string) (SourceIdentity, bool) {
		return SourceIdentity{Scope: "task", OwnerID: "270", SrcIP: srcIP}, true
	})

	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "relayed-ok")
	}))
	defer targetSrv.Close()
	tu, _ := url.Parse(targetSrv.URL)
	dstIPStr, dstPortStr, _ := net.SplitHostPort(tu.Host)
	dstPort, _ := strconv.Atoi(dstPortStr)

	get := func(gw *TransparentGateway) string {
		t.Helper()
		conn, err := net.DialTimeout("tcp", gw.TCPAddr(), 2*time.Second)
		if err != nil {
			t.Fatalf("dial gateway: %v", err)
		}
		defer conn.Close()
		if _, err := io.WriteString(conn, "GET /capture-toggle HTTP/1.1\r\nHost: toggle.example.invalid\r\nConnection: close\r\n\r\n"); err != nil {
			t.Fatalf("write request: %v", err)
		}
		resp, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodGet})
		if err != nil {
			t.Fatalf("read response: %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return string(body)
	}
	openGW := func() *TransparentGateway {
		gw := NewTransparentGateway(TransparentConfig{
			TCPAddr:       "127.0.0.1:0",
			MITMProxyAddr: proxyAddr,
			PeekTimeout:   200 * time.Millisecond,
			OrigDstResolver: func(_ net.Conn) (net.IP, int, error) {
				return net.ParseIP(dstIPStr), dstPort, nil
			},
		}, LocalTransparentBackend{T: tr})
		if err := gw.Start(); err != nil {
			t.Fatalf("start gateway: %v", err)
		}
		t.Cleanup(func() { _ = gw.Close() })
		return gw
	}

	// Capture ON (default): the request is recorded through the MITM proxy.
	if body := get(openGW()); body != "relayed-ok" {
		t.Fatalf("capture on: body=%q", body)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if ex, _, _ := tr.Page(PageQuery{RespMin: -1, RespMax: -1}, 0, 10); len(ex) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	recorded, _, _ := tr.Page(PageQuery{RespMin: -1, RespMax: -1}, 0, 10)
	if len(recorded) != 1 {
		t.Fatalf("capture on: expected 1 recorded exchange, got %d", len(recorded))
	}

	// Capture OFF: the same request still reaches the target, but is not recorded.
	tr.SetCaptureEnabled(false)
	if tr.CaptureEnabled() {
		t.Fatal("CaptureEnabled still true after SetCaptureEnabled(false)")
	}
	if body := get(openGW()); body != "relayed-ok" {
		t.Fatalf("capture off: request must still be relayed, body=%q", body)
	}
	time.Sleep(300 * time.Millisecond)
	after, _, _ := tr.Page(PageQuery{RespMin: -1, RespMax: -1}, 0, 10)
	if len(after) != len(recorded) {
		t.Fatalf("capture off: index grew from %d to %d exchanges", len(recorded), len(after))
	}
}

// TestRemotePolicyStateCaptureEnabled checks the gateway-side snapshot wiring:
// an absent field stays on the enabled default, an explicit false turns it off.
func TestRemotePolicyStateCaptureEnabled(t *testing.T) {
	rs := NewRemotePolicyState("tok", nil, nil, nil)
	if !rs.CaptureEnabled() {
		t.Fatal("absent capture_enabled must default to enabled")
	}
	on := true
	rs.Apply(GatewayPolicySnapshot{UDPPolicy: UDPPolicyBlockOnProxy, CaptureEnabled: &on})
	if !rs.CaptureEnabled() {
		t.Fatal("capture_enabled=true must stay enabled")
	}
	off := false
	rs.Apply(GatewayPolicySnapshot{UDPPolicy: UDPPolicyBlockOnProxy, CaptureEnabled: &off})
	if rs.CaptureEnabled() {
		t.Fatal("capture_enabled=false must disable capture")
	}
}
