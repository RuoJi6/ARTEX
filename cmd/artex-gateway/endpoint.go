package main

import (
	"context"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]"))
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

// rewriteLoopbackControlAndMITM rewrites loopback controlURL and mitmAddr hosts
// to fallbackHost (e.g. "host.docker.internal" inside Docker Desktop's Linux VM
// where published ports are exposed on the VM host gateway rather than VM 127.0.0.1).
func rewriteLoopbackControlAndMITM(controlURL, mitmAddr, fallbackHost string) (string, string, bool) {
	fallbackHost = strings.TrimSpace(fallbackHost)
	if fallbackHost == "" {
		return controlURL, mitmAddr, false
	}
	u, err := url.Parse(strings.TrimSpace(controlURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !isLoopbackHost(u.Hostname()) {
		return controlURL, mitmAddr, false
	}
	uCopy := *u
	if port := u.Port(); port != "" {
		uCopy.Host = net.JoinHostPort(fallbackHost, port)
	} else {
		uCopy.Host = fallbackHost
	}
	newControl := strings.TrimRight(uCopy.String(), "/")

	newMITM := strings.TrimSpace(mitmAddr)
	if mh, mp, err := net.SplitHostPort(newMITM); err == nil && isLoopbackHost(mh) && mp != "" {
		newMITM = net.JoinHostPort(fallbackHost, mp)
	}
	return newControl, newMITM, true
}

func probeGatewayPolicy(ctx context.Context, client *http.Client, baseURL, gatewayID, token string) (bool, int) {
	pctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, baseURL+"/api/internal/gateway/policy?gateway_id="+url.QueryEscape(gatewayID), nil)
	if err != nil {
		return false, 0
	}
	if token != "" {
		req.Header.Set("X-Artex-Gateway-Token", token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, 0
	}
	_ = resp.Body.Close()
	return true, resp.StatusCode
}

// resolveGatewayEndpoints keeps loopback endpoints when reachable (native Linux,
// OrbStack, Colima), and automatically falls back to fallbackHost (e.g.
// host.docker.internal on Docker Desktop) when loopback fails to dial while the
// token-authenticated fallback endpoint responds HTTP 200.
func resolveGatewayEndpoints(
	ctx context.Context,
	client *http.Client,
	lookupHost func(context.Context, string) ([]string, error),
	controlURL, mitmAddr, gatewayID, token, fallbackHost string,
	maxWait time.Duration,
) (string, string) {
	if token == "" {
		return controlURL, mitmAddr
	}
	altControl, altMITM, ok := rewriteLoopbackControlAndMITM(controlURL, mitmAddr, fallbackHost)
	if !ok {
		return controlURL, mitmAddr
	}
	if lookupHost != nil {
		lctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		addrs, err := lookupHost(lctx, fallbackHost)
		cancel()
		if err != nil || len(addrs) == 0 {
			return controlURL, mitmAddr
		}
	}

	deadline := time.Now().Add(maxWait)
	for {
		if reachable, _ := probeGatewayPolicy(ctx, client, controlURL, gatewayID, token); reachable {
			return controlURL, mitmAddr
		}
		if reachable, code := probeGatewayPolicy(ctx, client, altControl, gatewayID, token); reachable && code == http.StatusOK {
			log.Printf("[gateway] loopback control %s unreachable in VM; using %s (mitm=%s)", controlURL, altControl, altMITM)
			return altControl, altMITM
		}
		if time.Now().After(deadline) {
			return controlURL, mitmAddr
		}
		select {
		case <-ctx.Done():
			return controlURL, mitmAddr
		case <-time.After(400 * time.Millisecond):
		}
	}
}
