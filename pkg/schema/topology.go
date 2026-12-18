package schema

import (
	"fmt"
	"net/netip"
)

const (
	MinEnvironmentVNI = 10000
	MaxEnvironmentVNI = 16383
)

// EnvironmentNetwork is an isolated L2 segment shared by the members. Only
// the manager assigns segment placement, underlay addresses and state.
type EnvironmentNetwork struct {
	Name     string               `json:"name"`
	Owner    string               `json:"owner,omitempty"`
	Public   bool                 `json:"public,omitempty"`
	Provider string               `json:"provider"`
	Prefix   string               `json:"prefix"`
	MTU      int                  `json:"mtu"`
	VNI      int                  `json:"vni"`
	DHCP     bool                 `json:"dhcp,omitempty"`
	Remotes  []string             `json:"remotes,omitempty"`
	Segments []EnvironmentSegment `json:"segments,omitempty"`
}

// Bridge is the node-side bridge name shared by every member of the network.
func (n EnvironmentNetwork) Bridge() string { return fmt.Sprintf("vr-%d", n.VNI) }

type EnvironmentSegment struct {
	Node  string `json:"node"`
	Local string `json:"local,omitempty"`
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

// TopologySegment is sent only over the node federation API. ID identifies
// the allocation, so a delayed delete cannot remove a reused VNI.
type TopologySegment struct {
	ID     string   `json:"id"`
	VNI    int      `json:"vni"`
	Prefix string   `json:"prefix"`
	MTU    int      `json:"mtu"`
	Local  string   `json:"local,omitempty"`
	Peers  []string `json:"peers,omitempty"`
}

// ClusterNetworkRecord is a manager-owned VXLAN network. It persists the VNI,
// IPv4 subnet, explicit remote underlay addresses, per-node segments and the
// static IP allocations handed to environment members.
type ClusterNetworkRecord struct {
	Name         string               `json:"name"`
	Owner        string               `json:"owner,omitempty"`
	Public       bool                 `json:"public,omitempty"`
	ID           string               `json:"id"`
	Provider     string               `json:"provider"`
	DHCP         bool                 `json:"dhcp"`
	VNI          int                  `json:"vni"`
	Prefix       string               `json:"prefix"`
	MTU          int                  `json:"mtu"`
	Remotes      []string             `json:"remotes,omitempty"`
	ExtraRemotes []string             `json:"extraRemotes,omitempty"`
	Segments     []EnvironmentSegment `json:"segments,omitempty"`
	State        string               `json:"state,omitempty"`
	Error        string               `json:"error,omitempty"`
	Allocations  map[string]string    `json:"allocations,omitempty"`
	CreatedAt    string               `json:"createdAt,omitempty"`
	UpdatedAt    string               `json:"updatedAt,omitempty"`
}

func (r ClusterNetworkRecord) Bridge() string { return fmt.Sprintf("vr-%d", r.VNI) }

func (s TopologySegment) Bridge() string { return fmt.Sprintf("vr-%d", s.VNI) }
func (s TopologySegment) Device() string { return fmt.Sprintf("vni%d", s.VNI) }

func ValidEnvironmentVNI(vni int) bool {
	return vni >= MinEnvironmentVNI && vni <= MaxEnvironmentVNI
}

func EnvironmentPrefix(prefix string, mtu int) (netip.Prefix, error) {
	p, err := netip.ParsePrefix(prefix)
	if err != nil || !p.Addr().Is4() || p != p.Masked() || !p.Addr().IsGlobalUnicast() || p.Bits() > 29 {
		return netip.Prefix{}, fmt.Errorf("expected an IPv4 network prefix with at least 8 addresses")
	}
	if mtu < 576 || mtu > 8950 {
		return netip.Prefix{}, fmt.Errorf("environment MTU must be between 576 and 8950")
	}
	return p, nil
}

func UnderlayIPv4(value string) bool {
	addr, err := netip.ParseAddr(value)
	return err == nil && addr.Is4() && addr.IsGlobalUnicast()
}

// EnvironmentAttachment never accepts a host bridge name from a caller.
type EnvironmentAttachment struct {
	ID  string `json:"id"`
	VNI int    `json:"vni"`
	IP  string `json:"ip"`
}

type NodeEnvironmentCreate struct {
	Environment
	Attachment *EnvironmentAttachment `json:"attachment,omitempty"`
	// CatalogAuth carries the manager's catalog-held agent credentials for this
	// bootstrap. It is not persisted in the node's environment record.
	CatalogAuth *CatalogAuthExport `json:"catalogAuth,omitempty"`
}
