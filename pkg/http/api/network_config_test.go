package api

import (
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/network"
	"github.com/danieldin95/lightstar/pkg/schema"
)

func TestNormalizeNetworkConfigAutoRange(t *testing.T) {
	cases := []struct {
		name      string
		conf      schema.Network
		wantRange []schema.Range
		wantErr   string
	}{
		{
			name:      "a /24 keeps the bridge address and hands out the rest",
			conf:      schema.Network{Name: "lab", Mode: "nat", Address: "192.168.100.1", Prefix: "24"},
			wantRange: []schema.Range{{Start: "192.168.100.2", End: "192.168.100.254"}},
		},
		{
			name:      "the prefix defaults to 24",
			conf:      schema.Network{Name: "lab", Address: "10.0.0.1"},
			wantRange: []schema.Range{{Start: "10.0.0.2", End: "10.0.0.254"}},
		},
		{
			name:      "a netmask is accepted instead of a prefix",
			conf:      schema.Network{Name: "lab", Address: "10.0.0.1", Netmask: "255.255.255.0"},
			wantRange: []schema.Range{{Start: "10.0.0.2", End: "10.0.0.254"}},
		},
		{
			name:      "the range starts after a non-default bridge address",
			conf:      schema.Network{Name: "lab", Address: "10.0.0.10", Prefix: "26"},
			wantRange: []schema.Range{{Start: "10.0.0.11", End: "10.0.0.62"}},
		},
		{
			name:      "a /30 still leaves one address",
			conf:      schema.Network{Name: "lab", Address: "10.0.0.1", Prefix: "30"},
			wantRange: []schema.Range{{Start: "10.0.0.2", End: "10.0.0.2"}},
		},
		{
			name:      "an explicit range wins",
			conf:      schema.Network{Name: "lab", Address: "10.0.0.1", Prefix: "24", Range: []schema.Range{{Start: "10.0.0.50", End: "10.0.0.60"}}},
			wantRange: []schema.Range{{Start: "10.0.0.50", End: "10.0.0.60"}},
		},
		{
			name:    "no address leaves no DHCP",
			conf:    schema.Network{Name: "iso"},
			wantErr: "",
		},
		{
			name:    "a /31 has no host range left",
			conf:    schema.Network{Name: "lab", Address: "10.0.0.0", Prefix: "31"},
			wantErr: "leaves no address for DHCP",
		},
		{
			name:    "the last host has no room for DHCP",
			conf:    schema.Network{Name: "lab", Address: "10.0.0.254", Prefix: "24"},
			wantErr: "no DHCP range",
		},
		{
			name:    "a range without an address is rejected",
			conf:    schema.Network{Name: "iso", Range: []schema.Range{{Start: "10.0.0.2", End: "10.0.0.4"}}},
			wantErr: "requires a bridge address",
		},
		{
			name:    "an invalid address is rejected",
			conf:    schema.Network{Name: "lab", Address: "not-an-ip"},
			wantErr: "not an IPv4 address",
		},
		{
			name:    "a range outside the subnet is rejected",
			conf:    schema.Network{Name: "lab", Address: "10.0.0.1", Prefix: "24", Range: []schema.Range{{Start: "10.0.1.2", End: "10.0.1.9"}}},
			wantErr: "outside the network",
		},
		{
			name:    "a range over the broadcast address is rejected",
			conf:    schema.Network{Name: "lab", Address: "10.0.0.1", Prefix: "24", Range: []schema.Range{{Start: "10.0.0.200", End: "10.0.0.255"}}},
			wantErr: "network or broadcast",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := normalizeNetworkConfig(c.conf)
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("normalize = %+v, %v, want error containing %q", got, err, c.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("normalize: %v", err)
			}
			if len(got.Range) != len(c.wantRange) {
				t.Fatalf("range = %+v, want %+v", got.Range, c.wantRange)
			}
			for i := range c.wantRange {
				if got.Range[i] != c.wantRange[i] {
					t.Fatalf("range = %+v, want %+v", got.Range, c.wantRange)
				}
			}
			if got.Address != "" && got.Prefix == "" {
				t.Fatal("a configured address must keep its prefix")
			}
		})
	}
}

func TestNormalizeNetworkConfigDNS(t *testing.T) {
	conf, err := normalizeNetworkConfig(schema.Network{
		Name:    "lab",
		Mode:    "nat",
		Address: "10.0.0.1",
		Prefix:  "24",
		DNS:     []string{"8.8.8.8, 1.1.1.1", " 9.9.9.9 "},
		Domain:  " lab.local ",
	})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if want := []string{"8.8.8.8", "1.1.1.1", "9.9.9.9"}; strings.Join(conf.DNS, ",") != strings.Join(want, ",") {
		t.Fatalf("dns = %+v, want %+v", conf.DNS, want)
	}
	if conf.Domain != "lab.local" {
		t.Fatalf("domain = %q", conf.Domain)
	}

	if _, err := normalizeNetworkConfig(schema.Network{Name: "lab", Address: "10.0.0.1", DNS: []string{"not-a-dns"}}); err == nil {
		t.Fatal("invalid DNS server accepted")
	}
	if _, err := normalizeNetworkConfig(schema.Network{Name: "lab", Address: "10.0.0.1", Domain: "bad domain"}); err == nil {
		t.Fatal("invalid DNS domain accepted")
	}
	if _, err := normalizeNetworkConfig(schema.Network{Name: "lab", Domain: "lab.local"}); err == nil {
		t.Fatal("DNS domain without an address accepted")
	}
}

func TestNormalizeNetworkConfigBridge(t *testing.T) {
	conf, err := normalizeNetworkConfig(schema.Network{
		Name: "uplink", Mode: "bridge", Bridge: "br0",
		Address: "10.0.0.1", Prefix: "24", DNS: []string{"8.8.8.8"}, Domain: "lab.local",
	})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if conf.Address != "" || conf.Prefix != "" || len(conf.Range) != 0 || len(conf.DNS) != 0 || conf.Domain != "" {
		t.Fatalf("bridge network kept IP settings: %+v", conf)
	}
	if _, err := normalizeNetworkConfig(schema.Network{Name: "uplink", Mode: "bridge"}); err == nil {
		t.Fatal("bridge mode without a host bridge accepted")
	}
}

func TestNetwork2XMLCarriesDNSAndAutoRange(t *testing.T) {
	xmlObj, err := Network2XML(schema.Network{
		Name:    "lab",
		Mode:    "nat",
		Address: "10.77.0.1",
		Prefix:  "24",
		Domain:  "lab.local",
		DNS:     []string{"8.8.8.8", "1.1.1.1"},
	})
	if err != nil {
		t.Fatalf("Network2XML: %v", err)
	}
	if xmlObj.Forward == nil || xmlObj.Forward.Mode != "nat" {
		t.Fatalf("forward = %+v", xmlObj.Forward)
	}
	if xmlObj.Bridge.Stp != "on" || xmlObj.Bridge.Delay != "0" {
		t.Fatalf("nat bridge = %+v", xmlObj.Bridge)
	}
	if xmlObj.IPv4 == nil || xmlObj.IPv4.Address != "10.77.0.1" || xmlObj.IPv4.Prefix != "24" {
		t.Fatalf("ip = %+v", xmlObj.IPv4)
	}
	if xmlObj.IPv4.Netmask != "" {
		t.Fatalf("both prefix and netmask rendered: %q", xmlObj.IPv4.Netmask)
	}
	if xmlObj.IPv4.DHCP == nil || len(xmlObj.IPv4.DHCP.Range) != 1 {
		t.Fatalf("dhcp = %+v", xmlObj.IPv4.DHCP)
	}
	if got := xmlObj.IPv4.DHCP.Range[0]; got.Start != "10.77.0.2" || got.End != "10.77.0.254" {
		t.Fatalf("dhcp range = %+v", got)
	}
	if xmlObj.Domain == nil || xmlObj.Domain.Name != "lab.local" {
		t.Fatalf("domain = %+v", xmlObj.Domain)
	}
	if xmlObj.DNS == nil || len(xmlObj.DNS.Forwarders) != 2 ||
		xmlObj.DNS.Forwarders[0].Addr != "8.8.8.8" || xmlObj.DNS.Forwarders[1].Addr != "1.1.1.1" {
		t.Fatalf("dns = %+v", xmlObj.DNS)
	}
	body := libstar.XML.Encode(xmlObj)
	if !strings.Contains(body, `<forwarder addr="8.8.8.8"`) || !strings.Contains(body, `<domain name="lab.local"`) {
		t.Fatalf("rendered XML misses DNS settings:\n%s", body)
	}
}

const networkUpdateFixture = `<network>
  <name>lab</name>
  <uuid>11111111-2222-3333-4444-555555555555</uuid>
  <forward mode='nat'/>
  <bridge name='ltbrlab' stp='on' delay='0'/>
  <mac address='52:54:00:aa:bb:cc'/>
  <domain name='old.lan'/>
  <dns>
    <forwarder addr='9.9.9.9'/>
    <host ip='10.77.0.5'><hostname>db</hostname></host>
  </dns>
  <ip address='10.77.0.1' prefix='24'>
    <dhcp>
      <range start='10.77.0.10' end='10.77.0.20'/>
      <host mac='52:54:00:11:22:33' name='db' ip='10.77.0.30'/>
    </dhcp>
  </ip>
  <portgroup name='vlan-7'><vlan><tag id='7'/></vlan></portgroup>
</network>`

func TestUpdateNetworkXMLReplacesOnlyTheConfigurablePart(t *testing.T) {
	next, err := updateNetworkXML(networkUpdateFixture, schema.Network{
		Address: "10.88.0.1",
		Prefix:  "24",
		DNS:     []string{"1.1.1.1"},
		Domain:  "new.lan",
	})
	if err != nil {
		t.Fatalf("updateNetworkXML: %v", err)
	}
	obj := &network.NetworkXML{}
	if err := libstar.XML.Decode(obj, next); err != nil {
		t.Fatalf("decode updated XML: %v\n%s", err, next)
	}
	if obj.Name != "lab" || obj.UUID != "11111111-2222-3333-4444-555555555555" {
		t.Fatalf("identity changed: %+v", obj)
	}
	if obj.Bridge.Name != "ltbrlab" {
		t.Fatalf("bridge changed: %+v", obj.Bridge)
	}
	if obj.IPv4 == nil || obj.IPv4.Address != "10.88.0.1" || obj.IPv4.Prefix != "24" {
		t.Fatalf("ip = %+v", obj.IPv4)
	}
	if obj.IPv4.DHCP == nil || len(obj.IPv4.DHCP.Range) != 1 ||
		obj.IPv4.DHCP.Range[0].Start != "10.88.0.2" || obj.IPv4.DHCP.Range[0].End != "10.88.0.254" {
		t.Fatalf("dhcp = %+v", obj.IPv4.DHCP)
	}
	if obj.Domain == nil || obj.Domain.Name != "new.lan" {
		t.Fatalf("domain = %+v", obj.Domain)
	}
	if obj.DNS == nil || len(obj.DNS.Forwarders) != 1 || obj.DNS.Forwarders[0].Addr != "1.1.1.1" {
		t.Fatalf("dns = %+v", obj.DNS)
	}
	// Everything libvirt owns must survive the edit.
	for _, want := range []string{
		`<mac address="52:54:00:aa:bb:cc"`,
		`<host ip="10.77.0.5"`,
		`<hostname>db</hostname>`,
		`<host mac="52:54:00:11:22:33" name="db" ip="10.77.0.30"`,
		`<portgroup name="vlan-7"`,
		`<tag id="7"`,
	} {
		if !strings.Contains(next, want) {
			t.Fatalf("updated XML lost %s:\n%s", want, next)
		}
	}
}

func TestUpdateNetworkXMLClearsDNS(t *testing.T) {
	next, err := updateNetworkXML(networkUpdateFixture, schema.Network{
		Address: "10.77.0.1",
		Prefix:  "24",
	})
	if err != nil {
		t.Fatalf("updateNetworkXML: %v", err)
	}
	obj := &network.NetworkXML{}
	if err := libstar.XML.Decode(obj, next); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if obj.Domain != nil {
		t.Fatalf("domain kept: %+v", obj.Domain)
	}
	if obj.DNS == nil || len(obj.DNS.Forwarders) != 0 {
		t.Fatalf("forwarders kept: %+v", obj.DNS)
	}
	// A static host in the DNS element is not part of the editor; keep it.
	if !strings.Contains(next, `<hostname>db</hostname>`) {
		t.Fatalf("static DNS host lost:\n%s", next)
	}
}

func TestUpdateNetworkXMLRemovesTheIP(t *testing.T) {
	next, err := updateNetworkXML(networkUpdateFixture, schema.Network{})
	if err != nil {
		t.Fatalf("updateNetworkXML: %v", err)
	}
	if strings.Contains(next, "<ip ") || strings.Contains(next, "<dhcp>") {
		t.Fatalf("ip kept:\n%s", next)
	}
	if !strings.Contains(next, `bridge name="ltbrlab"`) || !strings.Contains(next, "<mac ") {
		t.Fatalf("bridge lost:\n%s", next)
	}
}
