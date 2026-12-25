package traffic

import "net"

// privateIPDestination matches local/private literals without resolving DNS names.
func privateIPDestination(host string) bool {
	ip := net.ParseIP(host)
	if ip4 := ip.To4(); ip4 != nil {
		return ip4[0] == 10 || ip4[0] == 172 && ip4[1] >= 16 && ip4[1] <= 31 ||
			ip4[0] == 192 && ip4[1] == 168 || ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127
	}
	if ip != nil {
		return ip[0] == 0xfd || ip[0] == 0xfe && ip[1]&0xc0 == 0x80
	}
	return false
}
