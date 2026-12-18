package schema

import (
	"fmt"
	"strings"
)

const (
	ArchX86 = "x86_64"
	ArchARM = "aarch64"
)

// NormalizeArch accepts common image names and returns libvirt's spelling.
// An empty value lets the caller inherit the image or hypervisor architecture.
func NormalizeArch(value string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "":
		return "", nil
	case "x86", "x86_64", "x86-64", "amd64":
		return ArchX86, nil
	case "arm64", "aarch64":
		return ArchARM, nil
	}
	return "", fmt.Errorf("unsupported architecture %q: expected x86_64 or aarch64", value)
}

// Guest lifecycle. An ephemeral guest is a one-shot machine that the node may
// reclaim once it is idle or expired; a persistent guest is a development
// machine kept across idle periods and woken again on connect.
const (
	LifecycleEphemeral  = "ephemeral"
	LifecyclePersistent = "persistent"
)

// NormalizeLifecycle validates a guest lifecycle request. An empty value means
// the default one-shot guest.
func NormalizeLifecycle(value string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", LifecycleEphemeral:
		return LifecycleEphemeral, nil
	case LifecyclePersistent:
		return LifecyclePersistent, nil
	}
	return "", fmt.Errorf("lifecycle must be %q or %q", LifecycleEphemeral, LifecyclePersistent)
}

type Channel struct {
	Type          string `json:"type"`
	TargetType    string `json:"targetType"`
	TargetName    string `json:"targetName"`
	SourceChannel string `json:"sourceChannel"`
}

type Graphics struct {
	Type     string `json:"type"`
	Password string `json:"password"`
	Listen   string `json:"listen"`
	Port     string `json:"port"`
	AutoPort string `json:"autoport"`
}

type ListGraphics struct {
	List
	Items []Graphics `json:"items"`
}

type Processor struct {
	Cpu  string `json:"cpu"`  // configure
	Mode string `json:"mode"` // configure
	Time uint64 `json:"time"` // MicroSeconds
}

type Memory struct {
	Size string `json:"size"` // configure
	Unit string `json:"unit"` // configure
}

type Instance struct {
	UUID        string       `json:"uuid"`
	Name        string       `json:"name"`
	Title       string       `json:"title"`
	Description string       `json:"description"`
	Family      string       `json:"family,omitempty"` // linux, windows or others
	State       string       `json:"state,omitempty"`
	Auto        bool         `json:"autostart"`
	Arch        string       `json:"arch,omitempty"` // x86_64 or aarch64
	Type        string       `json:"type,omitempty"`
	Boots       string       `json:"boots,omitempty"`
	DataStore   string       `json:"datastore,omitempty"`
	Start       string       `json:"start,omitempty"` // whether booting with created
	CpuMode     string       `json:"cpuMode,omitempty"`
	MaxCpu      uint         `json:"maxCpu,omitempty"`
	MaxMem      uint64       `json:"maxMem,omitempty"`  // KiB
	Memory      uint64       `json:"memory,omitempty"`  // KiB
	CpuTime     uint64       `json:"cpuTime,omitempty"` // micro seconds
	Disks       []Disk       `json:"disks,omitempty"`
	Interfaces  []Interface  `json:"interfaces,omitempty"`
	Controllers []Controller `json:"controllers,omitempty"`
	Graphics    []Graphics   `json:"graphics,omitempty"`
	Channels    []Channel    `json:"channels,omitempty"`

	// Automation metadata stored in instances.json, not in the domain XML.
	Labels    map[string]string `json:"labels,omitempty"`
	Owner     string            `json:"owner,omitempty"`
	Public    bool              `json:"public,omitempty"`
	CreatedAt string            `json:"createdAt,omitempty"`
	// Lifecycle is LifecycleEphemeral (default) or LifecyclePersistent; see
	// NormalizeLifecycle. It is not part of the domain XML.
	Lifecycle string `json:"lifecycle,omitempty"`
	// ExpiresAt is the RFC3339 instant the janitor may reclaim the guest. An
	// empty value never expires; the create request may set it directly or
	// through TTL.
	ExpiresAt string `json:"expiresAt,omitempty"`

	// Creation hints used by the v1 API; they are not desired state.
	Template string `json:"template,omitempty"`
	Image    string `json:"image,omitempty"`
	Clone    string `json:"clone,omitempty"` // linked | full
	// TTL is a creation hint ("30m"); it is resolved into ExpiresAt at create
	// time and only ExpiresAt is persisted.
	TTL string `json:"ttl,omitempty"`
	// CloudInit is consumed at creation time to build the seed ISO.
	CloudInit *CloudInit `json:"cloudInit,omitempty"`
}

type ListInstance struct {
	List
	Items []Instance `json:"items"`
}

type Disk struct {
	Domain     Instance `json:"domain"`
	Seq        string   `json:"seq,omitempty"`       // configure
	Name       string   `json:"name,omitempty"`      // disk name
	UUID       string   `json:"uuid,omitempty"`      // disk UUID
	Store      string   `json:"datastore,omitempty"` // disk saved to datastore
	Size       string   `json:"size"`                // configure
	SizeUnit   string   `json:"sizeUnit,omitempty"`  //configure
	Format     string   `json:"format"`
	Source     string   `json:"source"`
	Clone      string   `json:"clone,omitempty"` // linked | full when Source is an image
	Device     string   `json:"device"`
	Kind       string   `json:"kind,omitempty"` // libvirt device kind: disk or cdrom
	Bus        string   `json:"bus"`            //configre
	AddrType   string   `json:"addrType"`       // pci, and drive
	AddrSlot   string   `json:"addrSlot"`
	AddrDomain string   `json:"addrDomain"`
	AddrBus    string   `json:"addrBus"`
	AddrFunc   string   `json:"addrFunc"`
	AddrCtl    string   `json:"addrCtl"`
	AddrTgt    string   `json:"addrTgt"`
	AddrUnit   string   `json:"addrUnit"`
	Volume     Volume   `json:"volume"`
}

type ListDisk struct {
	List
	Items []Disk `json:"items"`
}

type Interface struct {
	Domain     Instance `json:"domain"`
	Seq        string   `json:"seq,omitempty"` //configure
	Name       string   `json:"name,omitempty"`
	UUID       string   `json:"uuid,omitempty"`
	Type       string   `json:"type,omitempty"` //bridge or openvswitch
	IpAddr     string   `json:"ipaddr"`
	Address    string   `json:"address"`
	Vlan       JSONInt  `json:"vlan,omitempty"`
	Network    string   `json:"network"`
	Source     string   `json:"source"`
	HostDev    string   `json:"hostDev"`
	Model      string   `json:"model"` // configure
	Device     string   `json:"device"`
	AddrType   string   `json:"addrType"` // now only pci.
	AddrSlot   string   `json:"addrSlot"`
	AddrDomain string   `json:"addrDomain"`
	AddrBus    string   `json:"addrBus"`
	AddrFunc   string   `json:"addrFunc"`
}

type ListInterface struct {
	List
	Items []Interface `json:"items"`
}

type Controller struct {
	Type    string  `json:"source"`
	Model   string  `json:"model"`
	Index   string  `json:"device"`
	Address Address `json:"address"`
}

type Address struct {
	Type     string `json:"type"`
	Domain   string `json:"domain"`
	Bus      string `json:"bus"`
	Slot     string `json:"slot"`
	Function string `json:"function"`
}

type InstancesStats struct {
	Running      uint   `json:"running"`
	Shutdown     uint   `json:"shutdown"`
	Others       uint   `json:"others"`
	AllocMem     uint64 `json:"allocMem"`
	OccupiedMem  uint64 `json:"occupiedMem"`
	AllocCpu     uint   `json:"allocCpu"`
	OccupiedCpu  uint   `json:"occupiedCpu"`
	AllocStorage uint64 `json:"allocStorage"`
}

type Snapshot struct {
	Name      string `json:"name"`
	Domain    string `json:"domain"`
	Uptime    int64  `json:"uptime"`
	State     string `json:"state"`
	IsCurrent bool   `json:"isCurrent"`
}

type ListSnapshot struct {
	List
	Items []Snapshot `json:"items"`
}

// SSHAddress is a manually recorded SSH endpoint for a guest. It is used when
// cloud-init/guest-agent cannot report the address (images without cloud-init)
// or when the guest is reachable through a different address/port.
type SSHAddress struct {
	Host string `json:"host"`
	Port int    `json:"port,omitempty"`
	User string `json:"user,omitempty"`
}
