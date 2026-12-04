package traffic

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func freeLoopbackAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	return addr
}

func startProxy(t *testing.T, guard bool) (*Traffic, string) {
	t.Helper()
	addr := freeLoopbackAddr(t)
	tr, err := Open(t.TempDir(), addr)
	if err != nil {
		t.Fatal(err)
	}
	if guard {
		tr.EnableSSRFGuard(SSRFGuardConfig{Enabled: true})
	}
	go func() { _ = tr.Start() }()
	t.Cleanup(func() {
		_ = tr.proxy.Close()
		_ = tr.Close()
	})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err == nil {
			conn.Close()
			return tr, addr
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("proxy did not start listening")
	return nil, ""
}

func TestProxySSRFGuardBlocksLoopbackHTTPAndConnect(t *testing.T) {
	var hits atomic.Int32
	upstream, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer upstream.Close()
	go func() {
		for {
			conn, err := upstream.Accept()
			if err != nil {
				return
			}
			hits.Add(1)
			_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: 11\r\nConnection: close\r\n\r\n{\"ok\":true}")
			conn.Close()
		}
	}()

	_, proxyAddr := startProxy(t, true)
	proxyURL, _ := url.Parse("http://" + proxyAddr)
	client := &http.Client{
		Timeout:   3 * time.Second,
		Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)},
	}
	resp, err := client.Get("http://" + upstream.Addr().String() + "/api/health")
	if err != nil {
		t.Fatalf("guarded http request: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "blocked by ARTEX proxy SSRF guard") {
		t.Fatalf("body=%s", body)
	}
	if hits.Load() != 0 {
		t.Fatalf("proxy dialed loopback %d times", hits.Load())
	}

	conn, err := net.Dial("tcp", proxyAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	target := upstream.Addr().String()
	if _, err := io.WriteString(conn, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	status, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(status, "502") && !strings.Contains(status, "403") {
		t.Fatalf("CONNECT status=%q", status)
	}
	time.Sleep(150 * time.Millisecond)
	if hits.Load() != 0 {
		t.Fatalf("CONNECT dialed loopback %d times", hits.Load())
	}
}

func TestProxyForwardsLoopbackWhenGuardDisabled(t *testing.T) {
	upstream := http.Server{}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	hits := 0
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Write([]byte("ok"))
	})
	upstream.Handler = mux
	go upstream.Serve(ln)
	defer upstream.Close()

	_, proxyAddr := startProxy(t, false)
	proxyURL, _ := url.Parse("http://" + proxyAddr)
	client := &http.Client{
		Timeout:   3 * time.Second,
		Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)},
	}
	resp, err := client.Get("http://" + ln.Addr().String() + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status=%d", resp.StatusCode)
	}
	if hits != 1 {
		t.Fatalf("hits=%d", hits)
	}
}
