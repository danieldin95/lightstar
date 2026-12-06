package network

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/virsh"
)

type DHCPLease struct {
	Type     int    `json:"type"`
	Mac      string `json:"mac"`
	IPAddr   string `json:"ipAddr"`
	Prefix   uint   `json:"prefix"`
	Hostname string `json:"hostname"`
}

type Network struct {
	Name  string
	UUID  string
	hyper *HyperVisor
}

func NewNetworkFromVir(name, uuid string, hyper *HyperVisor) *Network {
	return &Network{Name: name, UUID: uuid, hyper: hyper}
}

func (n *Network) networkRef() string {
	if n.Name != "" {
		return n.Name
	}
	return n.UUID
}

func (n *Network) run(args ...string) (string, error) {
	return virsh.Run(n.hyper.Name, args...)
}

func (n *Network) Free() error { return nil }

func (n *Network) GetName() (string, error) {
	if n.Name != "" {
		return n.Name, nil
	}
	out, err := n.run("net-name", n.networkRef())
	if err != nil {
		return "", err
	}
	n.Name = strings.TrimSpace(out)
	return n.Name, nil
}

func (n *Network) GetUUIDString() (string, error) {
	if n.UUID != "" {
		return n.UUID, nil
	}
	out, err := n.run("net-uuid", n.networkRef())
	if err != nil {
		return "", err
	}
	n.UUID = strings.TrimSpace(out)
	return n.UUID, nil
}

func (n *Network) GetXMLDesc(_ int) (string, error) {
	out, err := n.run("net-dumpxml", n.networkRef())
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

func (n *Network) GetBridgeName() (string, error) {
	xmlObj := NewNetworkXMLFromNet(n)
	if xmlObj == nil {
		return "", nil
	}
	return xmlObj.Bridge.Name, nil
}

func (n *Network) IsActive() (bool, error) {
	out, err := n.run("net-info", n.networkRef())
	if err != nil {
		return false, err
	}
	state := strings.ToLower(virsh.ParseKV(out)["active"])
	return state == "yes", nil
}

func (n *Network) autostartName() string {
	if n.Name != "" {
		return n.Name
	}
	name, _ := n.GetName()
	return name
}

// IsAutostart reads the LightStar registry, not libvirt: libvirtd is not
// allowed to autostart networks anymore, the daemon does it in order.
func (n *Network) IsAutostart() (bool, error) {
	name := n.autostartName()
	if name == "" {
		return false, nil
	}
	return schema.AUTOSTART.Has(schema.AutostartNetwork, name), nil
}

// HyperAutostart reads the legacy libvirt autostart flag. It is only used to
// seed the LightStar registry on the first start after an upgrade.
func (n *Network) HyperAutostart() (bool, error) {
	out, err := n.run("net-info", n.networkRef())
	if err != nil {
		return false, err
	}
	val := strings.ToLower(virsh.ParseKV(out)["autostart"])
	return val == "yes", nil
}

func (n *Network) Create() error {
	_, err := n.run("net-start", n.networkRef())
	return err
}

func (n *Network) Destroy() error {
	_, err := n.run("net-destroy", n.networkRef())
	return err
}

func (n *Network) Undefine() error {
	_, err := n.run("net-undefine", n.networkRef())
	return err
}

// SetAutostart stores the intent in the LightStar registry and always keeps
// libvirt's own autostart flag off, so libvirtd cannot start the network
// before the host bridges and SR-IOV functions are restored.
func (n *Network) SetAutostart(enable bool) error {
	name := n.autostartName()
	if name == "" {
		return fmt.Errorf("network has no name")
	}
	var err error
	if enable {
		err = schema.AUTOSTART.Add(schema.AutostartNetwork, name)
	} else {
		err = schema.AUTOSTART.Remove(schema.AutostartNetwork, name)
	}
	if err != nil {
		return err
	}
	return n.DisableHyperAutostart()
}

// DisableHyperAutostart clears the legacy libvirt flag.
func (n *Network) DisableHyperAutostart() error {
	_, err := n.run("net-autostart", n.networkRef(), "--disable")
	return err
}

func (n *Network) GetDHCPLeases() ([]DHCPLease, error) {
	out, err := n.run("net-dhcp-leases", n.networkRef())
	if err != nil {
		return nil, err
	}
	return parseDHCPLeases(out), nil
}

// parseDHCPLeases parses the table printed by "virsh net-dhcp-leases".
//
// The Expiry Time column is rendered as two whitespace-separated tokens
// ("2026-12-06 16:58:12") on current libvirt releases, and the client id
// column may be missing, so the columns are located from the MAC address
// rather than from a fixed offset.
func parseDHCPLeases(out string) []DHCPLease {
	ret := make([]DHCPLease, 0, 32)
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "Expiry") || strings.HasPrefix(line, "-") {
			continue
		}
		if lease, ok := parseDHCPLeaseLine(line); ok {
			ret = append(ret, lease)
		}
	}
	return ret
}

func parseDHCPLeaseLine(line string) (DHCPLease, bool) {
	fields := strings.Fields(line)
	macAt := -1
	for i, field := range fields {
		if isMACAddress(field) {
			macAt = i
			break
		}
	}
	// After the MAC address: protocol, ip address and hostname are required.
	if macAt < 0 || len(fields) < macAt+4 {
		return DHCPLease{}, false
	}
	lease := DHCPLease{Mac: strings.ToLower(fields[macAt])}
	if strings.Contains(strings.ToLower(fields[macAt+1]), "ipv6") {
		lease.Type = 1
	}
	ip := fields[macAt+2]
	if idx := strings.LastIndex(ip, "/"); idx >= 0 {
		lease.IPAddr = ip[:idx]
		if p, err := strconv.ParseUint(ip[idx+1:], 10, 32); err == nil {
			lease.Prefix = uint(p)
		}
	} else {
		lease.IPAddr = ip
	}
	if hostname := fields[macAt+3]; hostname != "-" {
		lease.Hostname = hostname
	}
	if net.ParseIP(lease.IPAddr) == nil {
		return DHCPLease{}, false
	}
	return lease, true
}

// isMACAddress reports whether value is an aa:bb:cc:dd:ee:ff style address.
func isMACAddress(value string) bool {
	parts := strings.Split(value, ":")
	if len(parts) != 6 {
		return false
	}
	for _, part := range parts {
		if len(part) != 2 {
			return false
		}
		if _, err := strconv.ParseUint(part, 16, 8); err != nil {
			return false
		}
	}
	return true
}

func ListNetworks() ([]Network, error) {
	hyper, err := GetHyper()
	if err != nil {
		return nil, err
	}
	return hyper.ListAllNetworks()
}

func LookupNetwork(uuid string) (*Network, error) {
	hyper, err := GetHyper()
	if err != nil {
		return nil, err
	}
	return hyper.LookupNetwork(uuid)
}

func ListLeases() (map[string]DHCPLease, error) {
	hyper, err := GetHyper()
	if err != nil {
		return nil, err
	}
	return hyper.GetLeases(), nil
}

func LookupLeases(uuid string) ([]DHCPLease, error) {
	hyper, err := GetHyper()
	if err != nil {
		return nil, err
	}
	return hyper.LookupLeases(uuid)
}
