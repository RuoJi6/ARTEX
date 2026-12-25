package traffic

import "testing"

func TestPrivateIPDestination(t *testing.T) {
	for host, want := range map[string]bool{
		"10.0.0.1": true, "172.18.0.2": true, "172.31.255.255": true, "192.168.52.183": true,
		"172.15.255.255": false, "172.32.0.1": false, "192.169.0.1": false,
		"fd00::1": true, "fdff:ffff::1": true, "fe80::1": true, "febf::1": true,
		"fe7f::1": false, "fec0::1": false, "fc00::1": false,
		"100.64.0.1": true, "100.127.255.255": true, "100.63.255.255": false, "100.128.0.1": false,
		"64:ff9b::1": false, "::1": false, "6400::1": false,
		"::ffff:10.0.0.1": true, "::ffff:100.64.0.1": true, "::ffff:100.128.0.1": false,
		"127.0.0.1": false, "1.1.1.1": false, "example.com": false, "172.18.0.2.nip.io": false, "": false,
	} {
		if got := privateIPDestination(host); got != want {
			t.Errorf("%q: got %v, want %v", host, got, want)
		}
	}
}
