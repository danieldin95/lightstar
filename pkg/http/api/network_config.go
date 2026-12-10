package api

import (
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"

	"github.com/beevik/etree"
	"github.com/danieldin95/lightstar/pkg/network"
	"github.com/danieldin95/lightstar/pkg/schema"
)

// defaultNetworkPrefix is used when a request names an address but no prefix or
// netmask, which is what the Dashboard form submits for a fresh network.
const defaultNetworkPrefix = 24

var networkDomainRE = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$`)

// normalizeNetworkConfig validates and completes the configurable part of a
// network request. The bridge is the one setting the caller does not own: an
// empty name lets libvirt pick one, and the editor never changes it.
//
// The DHCP range is optional. When it is missing the bridge address (the
// network's own IP) is reserved and the range starts after it and ends before
// the broadcast address, so a /24 with 192.168.100.1 hands out .2-.254.
func normalizeNetworkConfig(conf schema.Network) (schema.Network, error) {
	conf.Name = strings.TrimSpace(conf.Name)
	conf.Bridge = strings.TrimSpace(conf.Bridge)
	conf.Address = strings.TrimSpace(conf.Address)
	conf.Prefix = strings.TrimSpace(conf.Prefix)
	conf.Netmask = strings.TrimSpace(conf.Netmask)
	conf.Domain = strings.TrimSpace(conf.Domain)
	conf.DNS = splitNetworkList(conf.DNS)

	if conf.Type == "openvswitch" {
		return conf, fmt.Errorf("Open vSwitch virtual networks are not supported")
	}
	switch conf.Mode {
	case "", "nat", "route":
	case "bridge":
		if conf.Bridge == "" {
			return conf, fmt.Errorf("bridge mode requires a host bridge")
		}
		conf.Address, conf.Prefix, conf.Netmask = "", "", ""
		conf.Range, conf.DNS, conf.Domain = nil, nil, ""
		return conf, nil
	default:
		return conf, fmt.Errorf("unsupported network mode %q", conf.Mode)
	}

	if conf.Address == "" {
		if len(conf.Range) > 0 {
			return conf, fmt.Errorf("a DHCP range requires a bridge address")
		}
		if len(conf.DNS) > 0 {
			return conf, fmt.Errorf("DNS servers require a bridge address")
		}
		if conf.Domain != "" {
			return conf, fmt.Errorf("a DNS domain requires a bridge address")
		}
		return conf, nil
	}

	gateway, err := parseIPv4(conf.Address)
	if err != nil {
		return conf, fmt.Errorf("address: %w", err)
	}
	prefix, err := parseNetworkPrefix(conf.Prefix, conf.Netmask)
	if err != nil {
		return conf, err
	}
	conf.Prefix = strconv.Itoa(prefix)
	// libvirt picks one notation; keep the prefix so the XML never carries both.
	conf.Netmask = ""
	if err := validateNetworkRanges(conf.Range, gateway, prefix); err != nil {
		return conf, err
	}
	if len(conf.Range) == 0 {
		start, end, err := autoDHCPRange(gateway, prefix)
		if err != nil {
			return conf, err
		}
		conf.Range = []schema.Range{{Start: start, End: end}}
	}
	if err := validateNetworkDNS(conf.DNS); err != nil {
		return conf, err
	}
	if conf.Domain != "" && !networkDomainRE.MatchString(conf.Domain) {
		return conf, fmt.Errorf("invalid DNS domain %q", conf.Domain)
	}
	return conf, nil
}

// Network2XML renders a normalized create request. An empty bridge name is
// intentional: libvirt then generates the bridge name itself.
func Network2XML(conf schema.Network) (*network.NetworkXML, error) {
	conf, err := normalizeNetworkConfig(conf)
	if err != nil {
		return nil, err
	}
	xmlObj := &network.NetworkXML{
		Name: conf.Name,
		Bridge: network.BridgeXML{
			Name: conf.Bridge,
		},
	}
	if conf.Mode != "" {
		xmlObj.Forward = &network.ForwardXML{Mode: conf.Mode}
	}
	if conf.Mode == "nat" {
		xmlObj.Bridge.Stp = "on"
		xmlObj.Bridge.Delay = "0"
	}
	if conf.Address != "" {
		xmlObj.IPv4 = &network.IPv4XML{
			Address: conf.Address,
			Prefix:  conf.Prefix,
		}
		xmlObj.IPv4.DHCP = &network.DHCPXML{}
		for _, addr := range conf.Range {
			xmlObj.IPv4.DHCP.Range = append(xmlObj.IPv4.DHCP.Range, network.DHCPRangeXML{
				Start: addr.Start,
				End:   addr.End,
			})
		}
	}
	if conf.Domain != "" {
		xmlObj.Domain = &network.DomainXML{Name: conf.Domain}
	}
	if len(conf.DNS) > 0 {
		xmlObj.DNS = &network.DNSXML{}
		for _, addr := range conf.DNS {
			xmlObj.DNS.Forwarders = append(xmlObj.DNS.Forwarders, network.DNSForwarderXML{
				Addr: addr,
			})
		}
	}
	return xmlObj, nil
}

// updateNetworkXML edits the persistent libvirt definition in place. Only the
// IP, DHCP, DNS and DNS domain parts are replaced; name, UUID, bridge, MAC and
// anything else libvirt owns stay byte for byte, so a save cannot silently
// renumber the bridge.
func updateNetworkXML(desc string, conf schema.Network) (string, error) {
	conf, err := normalizeNetworkConfig(conf)
	if err != nil {
		return "", err
	}
	doc := etree.NewDocument()
	if err := doc.ReadFromString(desc); err != nil {
		return "", fmt.Errorf("read network XML: %w", err)
	}
	root := doc.FindElement("/network")
	if root == nil {
		return "", fmt.Errorf("network XML has no network element")
	}
	applyNetworkIP(root, conf)
	applyNetworkDNS(root, conf)
	applyNetworkDomain(root, conf)
	out, err := doc.WriteToString()
	if err != nil {
		return "", fmt.Errorf("write network XML: %w", err)
	}
	return out, nil
}

func applyNetworkIP(root *etree.Element, conf schema.Network) {
	ipEle := root.FindElement("./ip")
	if conf.Address == "" {
		if ipEle != nil {
			root.RemoveChild(ipEle)
		}
		return
	}
	if ipEle == nil {
		ipEle = root.CreateElement("ip")
	}
	ipEle.RemoveAttr("address")
	ipEle.RemoveAttr("prefix")
	ipEle.RemoveAttr("netmask")
	ipEle.CreateAttr("address", conf.Address)
	ipEle.CreateAttr("prefix", conf.Prefix)
	dhcpEle := ipEle.FindElement("./dhcp")
	if len(conf.Range) == 0 {
		if dhcpEle != nil {
			removeChildElements(dhcpEle, "range")
			if len(dhcpEle.ChildElements()) == 0 {
				ipEle.RemoveChild(dhcpEle)
			}
		}
		return
	}
	if dhcpEle == nil {
		dhcpEle = ipEle.CreateElement("dhcp")
	}
	removeChildElements(dhcpEle, "range")
	for _, addr := range conf.Range {
		rangeEle := dhcpEle.CreateElement("range")
		rangeEle.CreateAttr("start", addr.Start)
		rangeEle.CreateAttr("end", addr.End)
	}
}

func applyNetworkDNS(root *etree.Element, conf schema.Network) {
	dnsEle := root.FindElement("./dns")
	if len(conf.DNS) == 0 {
		if dnsEle != nil {
			removeChildElements(dnsEle, "forwarder")
			if len(dnsEle.ChildElements()) == 0 {
				root.RemoveChild(dnsEle)
			}
		}
		return
	}
	if dnsEle == nil {
		dnsEle = root.CreateElement("dns")
	}
	removeChildElements(dnsEle, "forwarder")
	for _, addr := range conf.DNS {
		forwarderEle := dnsEle.CreateElement("forwarder")
		forwarderEle.CreateAttr("addr", addr)
	}
}

func applyNetworkDomain(root *etree.Element, conf schema.Network) {
	domainEle := root.FindElement("./domain")
	if conf.Domain == "" {
		if domainEle != nil {
			root.RemoveChild(domainEle)
		}
		return
	}
	if domainEle == nil {
		domainEle = root.CreateElement("domain")
	}
	domainEle.RemoveAttr("name")
	domainEle.CreateAttr("name", conf.Domain)
}

func removeChildElements(parent *etree.Element, tag string) {
	for _, child := range parent.SelectElements(tag) {
		parent.RemoveChild(child)
	}
}

func splitNetworkList(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		for _, item := range strings.FieldsFunc(value, func(r rune) bool {
			return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == ';'
		}) {
			if item = strings.TrimSpace(item); item != "" {
				out = append(out, item)
			}
		}
	}
	return out
}

func validateNetworkDNS(values []string) error {
	for _, value := range values {
		if net.ParseIP(value) == nil {
			return fmt.Errorf("invalid DNS server %q", value)
		}
	}
	return nil
}

func parseIPv4(value string) (uint32, error) {
	ip := net.ParseIP(strings.TrimSpace(value)).To4()
	if ip == nil {
		return 0, fmt.Errorf("%q is not an IPv4 address", value)
	}
	return uint32(ip[0])<<24 | uint32(ip[1])<<16 | uint32(ip[2])<<8 | uint32(ip[3]), nil
}

func formatIPv4(value uint32) string {
	return fmt.Sprintf("%d.%d.%d.%d", value>>24&0xff, value>>16&0xff, value>>8&0xff, value&0xff)
}

func networkMask(prefix int) uint32 {
	if prefix <= 0 {
		return 0
	}
	return ^uint32(0) << uint(32-prefix)
}

func parseNetworkPrefix(prefix, netmask string) (int, error) {
	if prefix != "" {
		value, err := strconv.Atoi(prefix)
		if err != nil || value < 0 || value > 32 {
			return 0, fmt.Errorf("invalid prefix %q", prefix)
		}
		return value, nil
	}
	if netmask != "" {
		mask, err := parseIPv4(netmask)
		if err != nil {
			return 0, fmt.Errorf("netmask: %w", err)
		}
		bits := 0
		seenZero := false
		for i := 31; i >= 0; i-- {
			if mask&(1<<uint(i)) != 0 {
				if seenZero {
					return 0, fmt.Errorf("netmask %q is not contiguous", netmask)
				}
				bits++
			} else {
				seenZero = true
			}
		}
		return bits, nil
	}
	return defaultNetworkPrefix, nil
}

// autoDHCPRange keeps the bridge address (the gateway) for the host and hands
// out the rest of the subnet up to the broadcast address.
func autoDHCPRange(gateway uint32, prefix int) (string, string, error) {
	if prefix > 30 {
		return "", "", fmt.Errorf("prefix /%d leaves no address for DHCP", prefix)
	}
	mask := networkMask(prefix)
	networkAddr := gateway & mask
	broadcast := networkAddr | ^mask
	if gateway == networkAddr || gateway == broadcast {
		return "", "", fmt.Errorf("address %s cannot be the bridge address", formatIPv4(gateway))
	}
	start, end := gateway+1, broadcast-1
	if start > end {
		return "", "", fmt.Errorf("no DHCP range left after the bridge address; use a larger prefix")
	}
	return formatIPv4(start), formatIPv4(end), nil
}

func validateNetworkRanges(ranges []schema.Range, gateway uint32, prefix int) error {
	if len(ranges) == 0 {
		return nil
	}
	mask := networkMask(prefix)
	networkAddr := gateway & mask
	broadcast := networkAddr | ^mask
	for _, addr := range ranges {
		start, err := parseIPv4(addr.Start)
		if err != nil {
			return fmt.Errorf("DHCP range start: %w", err)
		}
		end, err := parseIPv4(addr.End)
		if err != nil {
			return fmt.Errorf("DHCP range end: %w", err)
		}
		if start&mask != networkAddr || end&mask != networkAddr {
			return fmt.Errorf("DHCP range %s-%s is outside the network", addr.Start, addr.End)
		}
		if start < networkAddr+1 || end > broadcast-1 {
			return fmt.Errorf("DHCP range %s-%s overlaps the network or broadcast address", addr.Start, addr.End)
		}
		if start > end {
			return fmt.Errorf("DHCP range %s-%s has start after end", addr.Start, addr.End)
		}
	}
	return nil
}
