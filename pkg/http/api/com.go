package api

import (
	"crypto/rand"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/network"
)

func Interface2XML(source, model, seq, typ, drv, que string) *compute.InterfaceXML {
	if br, err := network.BRIDGE.Get(source); err == nil {
		typ = br.Type
	}
	if drv == "" {
		drv = "vhost"
		if que == "" {
			que = "2"
		}
	}
	xmlObj := &compute.InterfaceXML{
		Type: "bridge",
		Source: compute.InterfaceSourceXML{
			Bridge: source,
		},
		Model: &compute.InterfaceModelXML{
			Type: model,
		},
		Address: &compute.AddressXML{
			Type:     "pci",
			Domain:   compute.PciDomain,
			Bus:      compute.PciInterfaceBus,
			Slot:     seq,
			Function: compute.PciFunc,
		},
		Driver: &compute.InterfaceDriverXML{
			Name:   drv,
			Queues: que,
		},
	}
	if typ == "openvswitch" {
		xmlObj.VirtualPort = &compute.InterfaceVirPortXML{
			Type: typ,
		}
	}
	return xmlObj
}

// Interface2HostdevXML builds a libvirt hostdev interface for one VF.
func Interface2HostdevXML(vf network.SRIOVVF, mac string, vlan int) (*compute.InterfaceXML, error) {
	domain, bus, slot, function, err := parsePCIBDF(vf.PCI)
	if err != nil {
		return nil, fmt.Errorf("invalid vf pci address %q: %w", vf.PCI, err)
	}
	if vlan < 0 || vlan > 4094 {
		return nil, fmt.Errorf("invalid vlan id %d", vlan)
	}
	if mac == "" {
		mac = randomMAC()
	} else if _, err := net.ParseMAC(mac); err != nil {
		return nil, fmt.Errorf("invalid mac address %q: %w", mac, err)
	}
	xmlObj := &compute.InterfaceXML{
		Type:    "hostdev",
		Managed: "yes",
		Mac:     compute.InterfaceMacXML{Address: mac},
		Source: compute.InterfaceSourceXML{
			Address: &compute.AddressXML{
				Type:     "pci",
				Domain:   domain,
				Bus:      bus,
				Slot:     slot,
				Function: function,
			},
		},
	}
	if vlan > 0 {
		xmlObj.VLAN = &compute.InterfaceVLANXML{
			Tags: []compute.InterfaceVLANTagXML{{ID: vlan}},
		}
	}
	return xmlObj, nil
}

func parsePCIBDF(value string) (domain, bus, slot, function string, err error) {
	parts := strings.Split(strings.TrimSpace(value), ":")
	if len(parts) != 3 {
		return "", "", "", "", fmt.Errorf("expected domain:bus:slot.function")
	}
	domainValue, err := strconv.ParseUint(parts[0], 16, 32)
	if err != nil {
		return "", "", "", "", err
	}
	busValue, err := strconv.ParseUint(parts[1], 16, 32)
	if err != nil {
		return "", "", "", "", err
	}
	slotFunc := strings.Split(parts[2], ".")
	if len(slotFunc) != 2 {
		return "", "", "", "", fmt.Errorf("expected slot.function")
	}
	slotValue, err := strconv.ParseUint(slotFunc[0], 16, 32)
	if err != nil {
		return "", "", "", "", err
	}
	functionValue, err := strconv.ParseUint(slotFunc[1], 16, 32)
	if err != nil {
		return "", "", "", "", err
	}
	return fmt.Sprintf("0x%04x", domainValue), fmt.Sprintf("0x%02x", busValue),
		fmt.Sprintf("0x%02x", slotValue), fmt.Sprintf("0x%x", functionValue), nil
}

func randomMAC() string {
	buf := make([]byte, 3)
	if _, err := rand.Read(buf); err != nil {
		return "52:54:00:00:00:01"
	}
	return fmt.Sprintf("52:54:00:%02x:%02x:%02x", buf[0], buf[1], buf[2])
}
