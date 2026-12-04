//go:build !linux

package traffic

import (
	"errors"
	"net"
)

func originalDstTCP(_ net.Conn) (net.IP, int, error) {
	return nil, 0, errors.New("SO_ORIGINAL_DST is only supported on Linux")
}

func listenTransparentUDP(addr string) (*net.UDPConn, error) {
	udpAddr, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return nil, err
	}
	return net.ListenUDP("udp", udpAddr)
}

func readTransparentUDP(conn *net.UDPConn, buf []byte) (int, *net.UDPAddr, *net.UDPAddr, error) {
	n, src, err := conn.ReadFromUDP(buf)
	if err != nil {
		return 0, nil, nil, err
	}
	return n, src, nil, errors.New("TPROXY IP_ORIGDSTADDR is only supported on Linux")
}

func sendTransparentUDPReply(_, _ *net.UDPAddr, _ []byte) error {
	return errors.New("transparent UDP reply is only supported on Linux")
}
