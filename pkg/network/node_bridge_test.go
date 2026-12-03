package network

import "testing"

func testNodeLink(name, kind string) nodeLink {
	link := nodeLink{Name: name}
	link.LinkInfo.Kind = kind
	return link
}

func testNodeLinkAddress(link nodeLink, scope string) nodeLink {
	link.Addresses = append(link.Addresses, struct {
		Scope string `json:"scope"`
	}{Scope: scope})
	return link
}

func TestValidVlanID(t *testing.T) {
	for _, id := range []int{0, 1, 2, 100, 4094} {
		if !validVlanID(id) {
			t.Errorf("validVlanID(%d) = false, want true", id)
		}
	}
	for _, id := range []int{-1, 4095, 5000} {
		if validVlanID(id) {
			t.Errorf("validVlanID(%d) = true, want false", id)
		}
	}
}

func TestVlanDeviceName(t *testing.T) {
	name, err := vlanDeviceName("eno1", 100)
	if err != nil {
		t.Fatalf("vlanDeviceName returned error: %v", err)
	}
	if name != "eno1.100" {
		t.Fatalf("vlanDeviceName = %q, want eno1.100", name)
	}
	// 11 characters + ".4094" would exceed the 15-character interface limit.
	if _, err := vlanDeviceName("abcdefghijk", 4094); err == nil {
		t.Fatal("expected an error for an interface name longer than 15 characters")
	}
}

func TestVlanParent(t *testing.T) {
	bridge := "br0"
	tests := []struct {
		name string
		link nodeLink
		want bool
	}{
		{name: "physical", link: testNodeLink("eth0", ""), want: true},
		{name: "bond", link: testNodeLink("bond0", "bond"), want: true},
		{name: "veth", link: testNodeLink("veth0", "veth"), want: true},
		{name: "link-local only", link: testNodeLinkAddress(testNodeLink("eth0", ""), "link"), want: true},
		{name: "bridge", link: testNodeLink("br1", "bridge"), want: false},
		{name: "openvswitch", link: testNodeLink("ovs0", "openvswitch"), want: false},
		{name: "vlan", link: testNodeLink("eth0.10", "vlan"), want: false},
		{name: "tunnel", link: testNodeLink("wg0", "wireguard"), want: false},
		{name: "loopback", link: testNodeLink("lo", ""), want: false},
		{name: "bridge itself", link: testNodeLink(bridge, ""), want: false},
		{name: "global address", link: testNodeLinkAddress(testNodeLink("eth0", ""), "global"), want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.link.vlanParent(bridge); got != tt.want {
				t.Fatalf("vlanParent() = %v, want %v", got, tt.want)
			}
		})
	}
	enslaved := testNodeLink("eth0", "")
	enslaved.Master = bridge
	if enslaved.vlanParent(bridge) {
		t.Fatal("vlanParent() = true for an interface that already has a master")
	}
}

func TestAdminUp(t *testing.T) {
	link := testNodeLink("eth0", "")
	if link.adminUp() {
		t.Fatal("adminUp() = true without the UP flag")
	}
	link.Flags = []string{"BROADCAST", "UP"}
	if !link.adminUp() {
		t.Fatal("adminUp() = false with the UP flag")
	}
}

func TestParseBridgeFDB(t *testing.T) {
	data := []byte(`[
		{"mac":"42:b2:ab:e6:42:23","ifname":"veth1","vlan":1,"flags":[],"state":"permanent"},
		{"mac":"33:33:00:00:00:01","ifname":"br0","flags":["self"],"state":"permanent"},
		{"mac":"","ifname":"ignored","state":"permanent"},
		{"mac":"02:00:00:00:00:01","ifname":"","state":"permanent"}
	]`)
	entries, err := parseBridgeFDB(data)
	if err != nil {
		t.Fatalf("parseBridgeFDB returned error: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("parseBridgeFDB returned %d entries, want 2", len(entries))
	}
	if entries[0].MAC != "42:b2:ab:e6:42:23" || entries[0].VLAN != 1 {
		t.Fatalf("unexpected first entry: %+v", entries[0])
	}
	if entries[1].MAC != "33:33:00:00:00:01" || entries[1].Port != "br0" ||
		entries[1].VLAN != 0 || entries[1].State != "permanent" ||
		len(entries[1].Flags) != 1 || entries[1].Flags[0] != "self" {
		t.Fatalf("unexpected second entry: %+v", entries[1])
	}

	if _, err := parseBridgeFDB([]byte(`{"not":"an array"}`)); err == nil {
		t.Fatal("expected an error for a non-array fdb payload")
	}
}

func TestValidVxlanVNI(t *testing.T) {
	for _, vni := range []int{1, 100, 16777215} {
		if !validVxlanVNI(vni) {
			t.Errorf("validVxlanVNI(%d) = false, want true", vni)
		}
	}
	for _, vni := range []int{0, -1, 16777216} {
		if validVxlanVNI(vni) {
			t.Errorf("validVxlanVNI(%d) = true, want false", vni)
		}
	}
}

func TestVxlanDeviceName(t *testing.T) {
	name, err := vxlanDeviceName("", 100)
	if err != nil || name != "vxlan100" {
		t.Fatalf("vxlanDeviceName(\"\", 100) = %q, %v; want vxlan100, nil", name, err)
	}
	name, err = vxlanDeviceName("vx-100", 100)
	if err != nil || name != "vx-100" {
		t.Fatalf("vxlanDeviceName(\"vx-100\", 100) = %q, %v", name, err)
	}
	if _, err := vxlanDeviceName("vxlan-interface-too-long", 100); err == nil {
		t.Fatal("expected an error for a vxlan name longer than 15 characters")
	}
}

func TestValidVxlanIP(t *testing.T) {
	for _, value := range []string{"192.0.2.1", "2001:db8::1"} {
		if !validVxlanIP(value) {
			t.Errorf("validVxlanIP(%q) = false, want true", value)
		}
	}
	for _, value := range []string{"", "not-an-ip", "0.0.0.0", "::"} {
		if validVxlanIP(value) {
			t.Errorf("validVxlanIP(%q) = true, want false", value)
		}
	}
}

func TestValidVxlanPort(t *testing.T) {
	for _, port := range []int{1, 4789, 65535} {
		if !validVxlanPort(port) {
			t.Errorf("validVxlanPort(%d) = false, want true", port)
		}
	}
	for _, port := range []int{0, -1, 65536} {
		if validVxlanPort(port) {
			t.Errorf("validVxlanPort(%d) = true, want false", port)
		}
	}
}
