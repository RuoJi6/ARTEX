//go:build !linux

package main

import (
	"fmt"
	"io"
)

const tunDeviceName = "artex-tun0"

func openTUN(_ string) (io.ReadWriteCloser, error) {
	return nil, fmt.Errorf("TUN interface is only supported on Linux")
}

func applyTunRouting(_ iptablesConfig) error {
	return fmt.Errorf("TUN policy routing is only supported on Linux")
}
func reconcileTunRouting(_ *iptablesConfig) bool { return false }
func cleanupTunRouting(_ iptablesConfig) {}
