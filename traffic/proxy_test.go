package traffic

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	mproxy "github.com/lqqyt2423/go-mitmproxy/proxy"
)

func TestValidateProxyURL(t *testing.T) {
	ok := []string{
		"http://127.0.0.1:8080",
		"https://proxy.example.com:3128",
		"socks5://10.0.0.1:1080",
		"socks5://user:pass@10.0.0.1:1080",
	}
	for _, raw := range ok {
		if _, err := ValidateProxyURL(raw); err != nil {
			t.Errorf("ValidateProxyURL(%q) unexpected error: %v", raw, err)
		}
	}
	bad := []string{
		"127.0.0.1:8080",         // no scheme
		"ftp://host:21",          // unsupported scheme
		"http://",                // no host
		"socks4://10.0.0.1:1080", // unsupported scheme
	}
	for _, raw := range bad {
		if _, err := ValidateProxyURL(raw); err == nil {
			t.Errorf("ValidateProxyURL(%q) expected error, got nil", raw)
		}
	}
}

func TestSetUpstreamProxyStoreClear(t *testing.T) {
	tr := &Traffic{}
	if got := tr.upstream.Load(); got != nil {
		t.Fatalf("initial upstream = %v, want nil", got)
	}
	if err := tr.SetUpstreamProxy("socks5://user:pass@10.0.0.1:1080"); err != nil {
		t.Fatalf("SetUpstreamProxy: %v", err)
	}
	u := tr.upstream.Load()
	if u == nil || u.Scheme != "socks5" || u.Host != "10.0.0.1:1080" {
		t.Fatalf("stored upstream = %v, want socks5://10.0.0.1:1080", u)
	}
	if pw, _ := u.User.Password(); u.User.Username() != "user" || pw != "pass" {
		t.Fatalf("stored upstream lost credentials: %v", u)
	}
	// Empty clears back to direct.
	if err := tr.SetUpstreamProxy("  "); err != nil {
		t.Fatalf("SetUpstreamProxy(clear): %v", err)
	}
	if got := tr.upstream.Load(); got != nil {
		t.Fatalf("after clear upstream = %v, want nil", got)
	}
	// Invalid value is rejected and does not mutate current state.
	if err := tr.SetUpstreamProxy("nope://x"); err == nil {
		t.Fatal("SetUpstreamProxy(invalid) expected error")
	}
	if got := tr.upstream.Load(); got != nil {
		t.Fatalf("invalid set mutated upstream to %v, want nil", got)
	}
}

func TestProxyAddr(t *testing.T) {
	cases := []struct {
		addr string
		want string
	}{
		// Bare :port means "bind all interfaces" — the legacy default. The URL
		// agents consume must still point at loopback so they reach the local proxy.
		{":8788", "http://127.0.0.1:8788"},
		// Explicit loopback — the current default since #129 (open proxy exposure).
		{"127.0.0.1:8788", "http://127.0.0.1:8788"},
		// Explicit all-interface bind is still supported (remote capture via SSH).
		{"0.0.0.0:8788", "http://0.0.0.0:8788"},
	}
	for _, c := range cases {
		got := (&Traffic{addr: c.addr}).ProxyAddr()
		if got != c.want {
			t.Errorf("ProxyAddr(%q) = %q, want %q", c.addr, got, c.want)
		}
	}
}

func TestReportUpstreamFailureRespectsPerSourceRoute(t *testing.T) {
	tr := &Traffic{}
	if err := tr.SetUpstreamProxy("socks5://10.0.0.1:1080"); err != nil {
		t.Fatal(err)
	}
	customProxy, _ := url.Parse("http://10.0.0.99:8080")
	tr.SetUpstreamResolver(func(src SourceIdentity) (*url.URL, bool) {
		switch src.OwnerID {
		case "direct-task":
			return nil, true
		case "custom-task":
			return customProxy, true
		default:
			return nil, false
		}
	})

	var calls atomic.Int64
	gotErr := make(chan error, 4)
	tr.SetUpstreamFailureHandler(func(err error) {
		calls.Add(1)
		gotErr <- err
	})

	s := &sink{t: tr}
	makeFlow := func(ownerID string) *mproxy.Flow {
		f := &mproxy.Flow{
			Id:      uuid.New(),
			Request: &mproxy.Request{Header: http.Header{}},
		}
		tr.flowAttr.Store(f.Id, SourceIdentity{Scope: "task", OwnerID: ownerID})
		return f
	}

	// Direct and custom-proxy flows must NOT fire the global upstream failure callback.
	s.RequestError(makeFlow("direct-task"), errors.New("dial tcp 203.0.113.9:443: connection refused"))
	s.RequestError(makeFlow("custom-task"), errors.New("dial tcp 10.0.0.99:8080: connection refused"))
	s.HTTPConnectError(makeFlow("direct-task"), errors.New("dial tcp 203.0.113.9:443: connection refused"))
	s.HTTPConnectError(makeFlow("custom-task"), errors.New("dial tcp 10.0.0.99:8080: connection refused"))
	time.Sleep(30 * time.Millisecond)
	if got := calls.Load(); got != 0 {
		t.Fatalf("overridden routes fired global upstream callback %d time(s), want 0", got)
	}

	// Inherit flow MUST fire the global upstream failure callback.
	wantErr := errors.New("dial tcp 10.0.0.1:1080: connection refused")
	s.RequestError(makeFlow("inherit-task"), wantErr)
	select {
	case err := <-gotErr:
		if !errors.Is(err, wantErr) {
			t.Fatalf("callback err = %v, want %v", err, wantErr)
		}
	case <-time.After(time.Second):
		t.Fatal("inherit-task flow did not fire global upstream failure callback")
	}

	// HTTPConnectError on inherit flow MUST also fire the global callback.
	s.HTTPConnectError(makeFlow("inherit-task"), wantErr)
	select {
	case err := <-gotErr:
		if !errors.Is(err, wantErr) {
			t.Fatalf("connect callback err = %v, want %v", err, wantErr)
		}
	case <-time.After(time.Second):
		t.Fatal("inherit-task HTTPConnectError did not fire global upstream failure callback")
	}
}

func TestPinnedHTTPUpstreamFailureRespectsPerSourceRoute(t *testing.T) {
	// Bind and immediately close listeners to obtain deterministically refused ports.
	closedAddr := func() string {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := ln.Addr().String()
		_ = ln.Close()
		return addr
	}

	deadGlobal := closedAddr()
	deadCustom := closedAddr()
	deadTarget := closedAddr()

	tr := &Traffic{}
	if err := tr.SetUpstreamProxy("http://" + deadGlobal); err != nil {
		t.Fatal(err)
	}
	customProxy, _ := url.Parse("http://" + deadCustom)
	tr.SetUpstreamResolver(func(src SourceIdentity) (*url.URL, bool) {
		switch src.OwnerID {
		case "direct-task":
			return nil, true
		case "custom-task":
			return customProxy, true
		default:
			return nil, false
		}
	})

	var calls atomic.Int64
	gotErr := make(chan error, 4)
	tr.SetUpstreamFailureHandler(func(err error) {
		calls.Add(1)
		gotErr <- err
	})

	runPinned := func(ownerID string) {
		src := SourceIdentity{Scope: "task", OwnerID: ownerID}
		reqURL, _ := url.Parse("http://example.internal/probe")
		f := &mproxy.Flow{
			Id: uuid.New(),
			Request: &mproxy.Request{
				Method: http.MethodGet,
				URL:    reqURL,
				Header: http.Header{},
			},
		}
		tr.flowAttr.Store(f.Id, src)
		tr.roundTripPinnedHTTP(f, deadTarget, src)
		if f.Response == nil || f.Response.StatusCode != http.StatusBadGateway {
			t.Fatalf("owner %s status = %v, want 502", ownerID, f.Response)
		}
	}

	// Direct and custom-proxy pinned HTTP flows must NOT fire the global callback.
	runPinned("direct-task")
	runPinned("custom-task")
	time.Sleep(30 * time.Millisecond)
	if got := calls.Load(); got != 0 {
		t.Fatalf("overridden pinned HTTP routes fired global upstream callback %d time(s), want 0", got)
	}

	// Inherit pinned HTTP flow MUST fire the global callback.
	runPinned("inherit-task")
	select {
	case err := <-gotErr:
		if err == nil {
			t.Fatal("inherit-task pinned HTTP callback got nil error")
		}
	case <-time.After(time.Second):
		t.Fatal("inherit-task pinned HTTP failure did not fire global upstream failure callback")
	}
}
