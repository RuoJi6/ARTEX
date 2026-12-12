package traffic

import "net"

// privateIPDestination matches RFC1918 literals without resolving DNS names.
func privateIPDestination(host string) bool {
	ip := net.ParseIP(host).To4()
	return ip != nil && (ip[0] == 10 || ip[0] == 172 && ip[1] >= 16 && ip[1] <= 31 || ip[0] == 192 && ip[1] == 168)
}
