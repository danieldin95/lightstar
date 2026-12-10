package network

import (
	"github.com/danieldin95/lightstar/pkg/schema"
)

func NewNetwork(net Network) schema.Network {
	obj := schema.Network{
		Range: make([]schema.Range, 0, 32),
	}
	obj.Name, _ = net.GetName()
	obj.UUID, _ = net.GetUUIDString()
	obj.Bridge, _ = net.GetBridgeName()
	if ok, _ := net.IsActive(); ok {
		obj.State = "active"
	} else {
		obj.State = "inactive"
	}
	obj.Auto, _ = net.IsAutostart()
	applyNetworkXML(&obj, NewNetworkXMLFromNet(&net))
	return obj
}

// applyNetworkXML copies the configurable part of a libvirt network definition
// into the API schema. It is separate from NewNetwork so the mapping can be
// tested without a hypervisor.
func applyNetworkXML(obj *schema.Network, xml *NetworkXML) {
	if obj == nil || xml == nil {
		return
	}
	if xml.Forward != nil {
		obj.Mode = xml.Forward.Mode
	}
	if xml.Domain != nil {
		obj.Domain = xml.Domain.Name
	}
	if xml.DNS != nil {
		obj.DNS = make([]string, 0, len(xml.DNS.Forwarders))
		for _, forwarder := range xml.DNS.Forwarders {
			if forwarder.Addr != "" {
				obj.DNS = append(obj.DNS, forwarder.Addr)
			}
		}
	}
	if xml.IPv4 != nil {
		obj.Address = xml.IPv4.Address
		obj.Netmask = xml.IPv4.Netmask
		obj.Prefix = xml.IPv4.Prefix
		if xml.IPv4.DHCP != nil {
			for _, addr := range xml.IPv4.DHCP.Range {
				obj.Range = append(obj.Range, schema.Range{
					Start: addr.Start,
					End:   addr.End,
				})
			}
		}
	}
}
