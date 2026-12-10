package network

import (
	"testing"

	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
)

// Current libvirt renders the expiry time as two whitespace-separated tokens.
// The parser has to find the MAC address instead of assuming a fixed column.
func TestParseDHCPLeasesTwoTokenExpiry(t *testing.T) {
	out := ` Expiry Time           MAC address         Protocol   IP address           Hostname   Client ID or DUID
------------------------------------------------------------------------------------------------------------------------------------------------
 2026-12-06 16:58:12   52:54:00:E7:2A:9C   ipv4       192.168.240.62/24    lt-v3-vm-1206165800   -
 2026-12-06 17:10:00   52:54:00:48:10:1d   ipv6       2001:db8::5/64       test                  -
 2026-12-07 10:00:00   52:54:00:72:7a:6f   ipv4       192.168.122.161/24   -                     ff:8b:54:73:d1:00:02:00:00:ab:11:05:00:be:a8:df:95:bf:59
`
	leases := parseDHCPLeases(out)
	if len(leases) != 3 {
		t.Fatalf("leases = %d, want 3: %+v", len(leases), leases)
	}
	first := leases[0]
	if first.Mac != "52:54:00:e7:2a:9c" {
		t.Fatalf("mac = %q, want 52:54:00:e7:2a:9c", first.Mac)
	}
	if first.Type != 0 || first.IPAddr != "192.168.240.62" || first.Prefix != 24 {
		t.Fatalf("ipv4 lease = %+v", first)
	}
	if first.Hostname != "lt-v3-vm-1206165800" {
		t.Fatalf("hostname = %q", first.Hostname)
	}
	if second := leases[1]; second.Type != 1 || second.IPAddr != "2001:db8::5" || second.Prefix != 64 {
		t.Fatalf("ipv6 lease = %+v", second)
	}
	if last := leases[2]; last.Hostname != "" || last.IPAddr != "192.168.122.161" {
		t.Fatalf("dash hostname lease = %+v", last)
	}
}

// A MAC address embedded earlier in a client-id column must not be mistaken
// for the lease MAC when the normal columns are present.
func TestParseDHCPLeasesSingleTokenExpiry(t *testing.T) {
	out := ` Expiry Time        MAC address       Protocol   IP address        Hostname   Client ID or DUID
-----------------------------------------------------------------------------------------------------
 2026-12-06T16:58  52:54:00:12:34:56  ipv4       10.0.0.12/24      ci-1       -
`
	leases := parseDHCPLeases(out)
	if len(leases) != 1 {
		t.Fatalf("leases = %d, want 1: %+v", len(leases), leases)
	}
	lease := leases[0]
	if lease.Mac != "52:54:00:12:34:56" || lease.IPAddr != "10.0.0.12" || lease.Prefix != 24 || lease.Hostname != "ci-1" {
		t.Fatalf("lease = %+v", lease)
	}
}

func TestParseDHCPLeasesSkipsMalformedRows(t *testing.T) {
	out := ` Expiry Time           MAC address         Protocol   IP address           Hostname   Client ID or DUID
------------------------------------------------------------------------------------------------------------------------------------------------
 total 0
 2026-12-06 16:58:12   not-a-mac            ipv4       192.168.240.62/24    vm         -
 2026-12-06 16:58:12   52:54:00:01:02:03    ipv4       not-an-ip            vm         -
`
	if leases := parseDHCPLeases(out); len(leases) != 0 {
		t.Fatalf("malformed rows produced leases: %+v", leases)
	}
}

// A NETWORK_XML dumped by libvirt keeps the DNS domain and the forwarders, so
// the schema (and therefore the Dashboard) has to read them back.
func TestApplyNetworkXMLDNS(t *testing.T) {
	desc := `<network>
  <name>lab</name>
  <uuid>11111111-2222-3333-4444-555555555555</uuid>
  <forward mode='nat'/>
  <bridge name='ltbrlab' stp='on' delay='0'/>
  <domain name='lab.local'/>
  <dns><forwarder addr='8.8.8.8'/><forwarder addr='1.1.1.1'/></dns>
  <ip address='10.77.0.1' prefix='24'>
    <dhcp><range start='10.77.0.2' end='10.77.0.254'/></dhcp>
  </ip>
</network>`
	xmlObj := &NetworkXML{}
	if err := libstar.XML.Decode(xmlObj, desc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	obj := schema.Network{Range: make([]schema.Range, 0, 4)}
	applyNetworkXML(&obj, xmlObj)
	if obj.Mode != "nat" {
		t.Fatalf("mode = %q", obj.Mode)
	}
	if obj.Domain != "lab.local" {
		t.Fatalf("domain = %q", obj.Domain)
	}
	if len(obj.DNS) != 2 || obj.DNS[0] != "8.8.8.8" || obj.DNS[1] != "1.1.1.1" {
		t.Fatalf("dns = %+v", obj.DNS)
	}
	if obj.Address != "10.77.0.1" || obj.Prefix != "24" {
		t.Fatalf("address = %q/%q", obj.Address, obj.Prefix)
	}
	if len(obj.Range) != 1 || obj.Range[0].Start != "10.77.0.2" || obj.Range[0].End != "10.77.0.254" {
		t.Fatalf("range = %+v", obj.Range)
	}
}

func TestApplyNetworkXMLIgnoresEmptyDNS(t *testing.T) {
	obj := schema.Network{}
	applyNetworkXML(&obj, &NetworkXML{DNS: &DNSXML{Forwarders: []DNSForwarderXML{{Addr: ""}}}})
	if len(obj.DNS) != 0 {
		t.Fatalf("empty forwarder produced %+v", obj.DNS)
	}
	applyNetworkXML(nil, &NetworkXML{})
	applyNetworkXML(&obj, nil)
}
