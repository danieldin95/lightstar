package api

import (
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/network"
)

func TestParsePCIBDF(t *testing.T) {
	domain, bus, slot, function, err := parsePCIBDF("0000:3b:02.1")
	if err != nil {
		t.Fatal(err)
	}
	if domain != "0x0000" || bus != "0x3b" || slot != "0x02" || function != "0x1" {
		t.Fatalf("unexpected BDF parts: %s %s %s %s", domain, bus, slot, function)
	}
	if _, _, _, _, err := parsePCIBDF("not-a-bdf"); err == nil {
		t.Fatal("expected invalid BDF to fail")
	}
}

func TestInterface2HostdevXML(t *testing.T) {
	vf := network.SRIOVVF{Name: "eth0v1", PCI: "0000:3b:02.1"}
	xmlObj, err := Interface2HostdevXML(vf, "52:54:00:12:34:56", 100)
	if err != nil {
		t.Fatal(err)
	}
	if xmlObj.Type != "hostdev" || xmlObj.Managed != "yes" {
		t.Fatalf("unexpected interface type: %+v", xmlObj)
	}
	if xmlObj.Source.Address == nil || xmlObj.Source.Address.Bus != "0x3b" {
		t.Fatalf("unexpected source address: %+v", xmlObj.Source.Address)
	}
	if xmlObj.Mac.Address != "52:54:00:12:34:56" {
		t.Fatalf("unexpected MAC: %s", xmlObj.Mac.Address)
	}
	if xmlObj.VLAN == nil || len(xmlObj.VLAN.Tags) != 1 || xmlObj.VLAN.Tags[0].ID != 100 {
		t.Fatalf("unexpected VLAN: %+v", xmlObj.VLAN)
	}
	encoded := libstar.XML.Encode(xmlObj)
	if !strings.Contains(encoded, `managed="yes"`) ||
		!strings.Contains(encoded, `<tag id="100"></tag>`) ||
		strings.Contains(encoded, "<model") {
		t.Fatalf("unexpected hostdev XML: %s", encoded)
	}
	if _, err := Interface2HostdevXML(vf, "bad", 100); err == nil {
		t.Fatal("expected invalid MAC to fail")
	}
	if _, err := Interface2HostdevXML(vf, "", 4095); err == nil {
		t.Fatal("expected invalid VLAN to fail")
	}
}

func TestRandomMAC(t *testing.T) {
	mac := randomMAC()
	if len(mac) != 17 || mac[:9] != "52:54:00:" {
		t.Fatalf("unexpected MAC: %s", mac)
	}
}
