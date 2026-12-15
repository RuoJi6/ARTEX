package netguard

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDialContextBlocksResolvedInternalAddress(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("internal")) }))
	defer srv.Close()
	SetCheck(func(hp string) string {
		h, _, _ := net.SplitHostPort(hp)
		if ip := net.ParseIP(h); ip != nil && ip.IsLoopback() {
			return "loopback"
		}
		return ""
	})
	defer SetCheck(nil)
	// Rebinding-style name that resolves to loopback must be refused.
	lookupIPAddr = func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
	}
	defer func() { lookupIPAddr = net.DefaultResolver.LookupIPAddr }()

	c := &http.Client{Transport: Transport()}
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	for _, u := range []string{srv.URL, "http://evil.example:" + port + "/"} {
		_, err := c.Get(u)
		if err == nil || !errors.Is(err, ErrBlocked) {
			t.Fatalf("GET %s: err=%v, want ErrBlocked", u, err)
		}
	}
	SetCheck(nil)
	resp, err := c.Get(srv.URL)
	if err != nil {
		t.Fatalf("without policy direct dial should work: %v", err)
	}
	resp.Body.Close()
}
