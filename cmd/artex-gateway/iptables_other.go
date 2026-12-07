//go:build !linux

package main

import (
	"fmt"
	"time"
)

type iptablesConfig struct {
	Subnet     string
	GatewayIP  string
	TCPPort    int
	UDPPort    int
	DNSPort    int
	ProxyPort  int
	AdminPort  int
	BridgeName string
	BlockedCIDRs []string
}

func discoverSandboxBridge(_, _ string, _ time.Duration) (string, error) {
	return "", fmt.Errorf("iptables bridge discovery is only supported on Linux")
}

func applyIPTables(_ iptablesConfig) error {
	return fmt.Errorf("iptables transparent interception is only supported on Linux")
}

func cleanupIPTables(_ iptablesConfig) {}
func ensureFwdBlockedCIDRs(_ iptablesConfig) {}
