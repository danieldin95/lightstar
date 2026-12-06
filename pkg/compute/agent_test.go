package compute

import "testing"

func TestParseAgentIPs(t *testing.T) {
	out := ` Name       MAC address          Protocol     Address
-------------------------------------------------------------------------------
 eth0       52:54:00:aa:bb:cc    ipv4         10.0.0.12/24
 eth1       52:54:00:dd:ee:ff    ipv6         fe80::1/64
 lo         00:00:00:00:00:00    ipv4         127.0.0.1/8
 eth2       52:54:00:11:22:33    ipv4         169.254.1.1/16
`
	ips := ParseAgentIPs(out)
	if len(ips) != 1 || ips[0] != "10.0.0.12" {
		t.Fatalf("ParseAgentIPs = %v", ips)
	}
	if got := ParseAgentIPs(""); len(got) != 0 {
		t.Fatalf("empty output = %v", got)
	}
}
