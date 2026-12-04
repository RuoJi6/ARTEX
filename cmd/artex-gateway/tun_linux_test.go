//go:build linux

package main

import "testing"

func TestRawPreroutingTopAcceptsTun(t *testing.T) {
	topOK := `-P PREROUTING ACCEPT
-A PREROUTING -d 172.30.0.0/16 -i artex-tun0 -j ACCEPT
-A PREROUTING -d 172.30.0.2/32 ! -i br-25277657432c -j DROP
`
	if !rawPreroutingTopAcceptsTun(topOK, "artex-tun0", "172.30.0.0/16") {
		t.Fatal("expected top ACCEPT rule to be recognized")
	}

	dropAbove := `# Warning: iptables-legacy tables present
-P PREROUTING ACCEPT
-A PREROUTING -d 172.30.0.3/32 ! -i br-25277657432c -j DROP
-A PREROUTING -d 172.30.0.0/16 -i artex-tun0 -j ACCEPT
`
	if rawPreroutingTopAcceptsTun(dropAbove, "artex-tun0", "172.30.0.0/16") {
		t.Fatal("expected DROP rule above ACCEPT to fail top check")
	}

	missing := `-P PREROUTING ACCEPT
-A PREROUTING -d 172.30.0.2/32 ! -i br-25277657432c -j DROP
`
	if rawPreroutingTopAcceptsTun(missing, "artex-tun0", "172.30.0.0/16") {
		t.Fatal("expected missing rule to fail top check")
	}
}
