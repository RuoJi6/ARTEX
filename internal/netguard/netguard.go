// Package netguard applies the recording proxy's SSRF policy to connections the
// ARTEX control plane dials DIRECTLY on an agent's behalf (WebFetch's no-proxy
// path and its direct fallback, custom HTTP tools without a proxy).
//
// Those requests originate inside the control-plane container, which sits on
// artex-internal next to postgres, docker-socket-proxy and its own :8787 API;
// without this guard an agent could reach them by URL even though the sandbox
// and the recording proxy are locked down.
package netguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync/atomic"
	"time"
)

// CheckFunc returns a non-empty denial reason when host:port must not be dialed.
type CheckFunc func(hostport string) string

var current atomic.Pointer[CheckFunc]

// SetCheck installs (or clears, with nil) the active destination policy.
func SetCheck(fn CheckFunc) {
	if fn == nil {
		current.Store(nil)
		return
	}
	current.Store(&fn)
}

func active() CheckFunc {
	if p := current.Load(); p != nil {
		return *p
	}
	return nil
}

// ErrBlocked wraps every policy denial.
var ErrBlocked = errors.New("destination blocked by ARTEX egress policy")

// lookupIPAddr is swappable for tests.
var lookupIPAddr = net.DefaultResolver.LookupIPAddr

// DialContext resolves addr, checks every resolved IP against the policy, and
// dials a checked IP literal — so DNS rebinding between check and connect, and
// redirects to internal hosts (each redirect hop dials again), are covered.
func DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	d := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	check := active()
	if check == nil {
		return d.DialContext(ctx, network, addr)
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if reason := check(addr); reason != "" {
		return nil, fmt.Errorf("%w: %s", ErrBlocked, reason)
	}
	var ips []net.IP
	if ip := net.ParseIP(host); ip != nil {
		ips = []net.IP{ip}
	} else {
		addrs, err := lookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		for _, a := range addrs {
			ips = append(ips, a.IP)
		}
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("no addresses for %s", host)
	}
	for _, ip := range ips {
		if reason := check(net.JoinHostPort(ip.String(), port)); reason != "" {
			return nil, fmt.Errorf("%w: %s", ErrBlocked, reason)
		}
	}
	var lastErr error
	for _, ip := range ips {
		c, err := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return c, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

// Transport returns a direct (no proxy) transport whose dials are policy-checked.
func Transport() *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.DialContext = DialContext
	return tr
}
