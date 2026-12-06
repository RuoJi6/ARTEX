package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRewriteLoopbackControlAndMITM(t *testing.T) {
	ctrl, mitm, ok := rewriteLoopbackControlAndMITM("http://127.0.0.1:8787", "127.0.0.1:8788", "host.docker.internal")
	if !ok {
		t.Fatal("expected loopback control URL to be rewritten")
	}
	if ctrl != "http://host.docker.internal:8787" {
		t.Fatalf("ctrl=%q, want http://host.docker.internal:8787", ctrl)
	}
	if mitm != "host.docker.internal:8788" {
		t.Fatalf("mitm=%q, want host.docker.internal:8788", mitm)
	}

	// Custom non-loopback control URL must not be rewritten.
	_, _, ok = rewriteLoopbackControlAndMITM("http://10.0.0.5:8787", "10.0.0.5:8788", "host.docker.internal")
	if ok {
		t.Fatal("non-loopback control URL must not be rewritten")
	}

	// Custom non-loopback MITM addr must be preserved even if control URL is loopback.
	_, mitm2, ok := rewriteLoopbackControlAndMITM("http://localhost:8787", "10.0.0.5:8788", "host.docker.internal")
	if !ok || mitm2 != "10.0.0.5:8788" {
		t.Fatalf("expected custom mitm addr preserved, got ok=%v mitm=%q", ok, mitm2)
	}
}

func TestResolveGatewayEndpointsFallback(t *testing.T) {
	const tok = "secret-gw-token"
	altSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Artex-Gateway-Token") != tok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer altSrv.Close()

	_, altPort, err := net.SplitHostPort(altSrv.Listener.Addr().String())
	if err != nil {
		t.Fatalf("split alt addr: %v", err)
	}

	// Pick an unused closed port so primary 127.0.0.1:<deadPort> refuses connections,
	// while custom transport maps fallback.test:<deadPort> -> altSrv.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen temp: %v", err)
	}
	_, deadPort, _ := net.SplitHostPort(ln.Addr().String())
	_ = ln.Close()

	client := &http.Client{
		Timeout: time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				host, _, _ := net.SplitHostPort(addr)
				if host == "fallback.test" {
					return (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort("127.0.0.1", altPort))
				}
				return (&net.Dialer{}).DialContext(ctx, network, addr)
			},
		},
	}
	lookup := func(_ context.Context, host string) ([]string, error) {
		return []string{"127.0.0.1"}, nil
	}

	// 1. Wrong token -> must NOT switch to fallback.
	gotCtrl, gotMITM := resolveGatewayEndpoints(
		context.Background(), client, lookup,
		"http://127.0.0.1:"+deadPort, "127.0.0.1:8788", "gw-test", "wrong-token", "fallback.test", 100*time.Millisecond,
	)
	if gotCtrl != "http://127.0.0.1:"+deadPort || gotMITM != "127.0.0.1:8788" {
		t.Fatalf("unexpected switch on wrong token: ctrl=%q mitm=%q", gotCtrl, gotMITM)
	}

	// 2. Valid token -> switches both controlURL and mitmAddr to fallback.test.
	gotCtrl, gotMITM = resolveGatewayEndpoints(
		context.Background(), client, lookup,
		"http://127.0.0.1:"+deadPort, "127.0.0.1:8788", "gw-test", tok, "fallback.test", time.Second,
	)
	if gotCtrl != "http://fallback.test:"+deadPort {
		t.Fatalf("ctrl=%q, want http://fallback.test:%s", gotCtrl, deadPort)
	}
	if gotMITM != "fallback.test:8788" {
		t.Fatalf("mitm=%q, want fallback.test:8788", gotMITM)
	}

	// 3. When primary loopback IS reachable -> keeps primary loopback without touching fallback.
	gotCtrl, gotMITM = resolveGatewayEndpoints(
		context.Background(), client, lookup,
		"http://127.0.0.1:"+altPort, "127.0.0.1:8788", "gw-test", tok, "fallback.test", time.Second,
	)
	if gotCtrl != "http://127.0.0.1:"+altPort || gotMITM != "127.0.0.1:8788" {
		t.Fatalf("expected primary loopback kept, got ctrl=%q mitm=%q", gotCtrl, gotMITM)
	}
}
