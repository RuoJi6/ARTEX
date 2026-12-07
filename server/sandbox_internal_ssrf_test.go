package server

import (
	"net"
	"testing"
)

func TestParseDockerHostFromEnv(t *testing.T) {
	t.Setenv("ARTEX_DOCKER_HOST", "http://docker-socket-proxy:2375")
	t.Setenv("DOCKER_HOST", "")
	if got := parseDockerHostFromEnv(); got != "docker-socket-proxy" {
		t.Fatalf("got %q, want docker-socket-proxy", got)
	}
	t.Setenv("ARTEX_DOCKER_HOST", "unix:///var/run/docker.sock")
	if got := parseDockerHostFromEnv(); got != "" {
		t.Fatalf("unix socket should return empty host, got %q", got)
	}
}

func TestResolveInternalServiceTargetsBlocksInternalCIDRNotHostLAN(t *testing.T) {
	_, sbxNet, _ := net.ParseCIDR("172.30.0.0/16")
	_, intIf, _ := net.ParseCIDR("172.19.0.4/16")
	_, sbxIf, _ := net.ParseCIDR("172.30.0.2/16")
	_, lanIf, _ := net.ParseCIDR("192.168.110.238/24")

	lookup := func(host string) ([]net.IP, error) {
		switch host {
		case "docker-socket-proxy":
			return []net.IP{net.ParseIP("172.19.0.3")}, nil
		case "postgres":
			return []net.IP{net.ParseIP("172.19.0.2")}, nil
		case "artex":
			return []net.IP{net.ParseIP("172.19.0.4"), net.ParseIP("172.30.0.2")}, nil
		}
		return nil, nil
	}

	ips, cidrs := resolveInternalServiceTargets(
		[]string{"artex", "postgres", "docker-socket-proxy"},
		lookup,
		[]*net.IPNet{intIf, sbxIf, lanIf},
		[]*net.IPNet{sbxNet},
		[]net.IP{net.ParseIP("192.168.110.238")},
	)

	ipSet := map[string]bool{}
	for _, ip := range ips {
		ipSet[ip] = true
	}
	for _, want := range []string{"172.19.0.3", "172.19.0.2", "172.19.0.4"} {
		if !ipSet[want] {
			t.Fatalf("expected resolved internal IP %s in %v", want, ips)
		}
	}
	if len(cidrs) != 1 || cidrs[0].String() != "172.19.0.0/16" {
		t.Fatalf("expected only internal CIDR 172.19.0.0/16, got %v", cidrs)
	}
}
