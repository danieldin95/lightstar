package network

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ErrBridgeNotFound = errors.New("bridge or interface not found")
	ErrBridgeConflict = errors.New("bridge operation conflicts with current configuration")
	ErrLinkName       = errors.New("invalid link name")
	ErrVlanID         = errors.New("invalid vlan id")
	ErrVxlan          = errors.New("invalid vxlan configuration")
	linkNamePattern   = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14}$`)
	bridgeChanges     sync.Mutex
)

type nodeLink struct {
	Name     string   `json:"ifname"`
	Master   string   `json:"master"`
	Link     string   `json:"link"`
	Flags    []string `json:"flags"`
	LinkInfo struct {
		Kind     string `json:"info_kind"`
		InfoData struct {
			ID     int    `json:"id"`
			Remote string `json:"remote"`
			Local  string `json:"local"`
			Port   int    `json:"port"`
		} `json:"info_data"`
	} `json:"linkinfo"`
	Addresses []struct {
		Scope string `json:"scope"`
	} `json:"addr_info"`
}

type BridgeMemberOptions struct {
	Bridge      Bridge     `json:"bridge"`
	Available   []string   `json:"available"`
	VlanParents []string   `json:"vlanParents"`
	Fdb         []FDBEntry `json:"fdb"`
	FdbError    string     `json:"fdbError,omitempty"`
}

// FDBEntry is one bridge forwarding database entry. Port is the interface
// (ifname) that owns the MAC address; VLAN 0 is the untagged domain.
// VxlanConfig describes a VXLAN interface to create and attach to a bridge.
type VxlanConfig struct {
	Name   string `json:"name"`
	VNI    int    `json:"vni"`
	Remote string `json:"remote"`
	Local  string `json:"local"`
	Port   int    `json:"port"`
}

type FDBEntry struct {
	MAC   string   `json:"mac"`
	Port  string   `json:"port"`
	VLAN  int      `json:"vlan,omitempty"`
	State string   `json:"state,omitempty"`
	Flags []string `json:"flags,omitempty"`
}

func runNet(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	data, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(data)))
	}
	return data, nil
}

func runIP(args ...string) ([]byte, error) {
	return runNet("ip", args...)
}

func runBridge(args ...string) ([]byte, error) {
	return runNet("bridge", args...)
}

func nodeLinks() (map[string]nodeLink, error) {
	data, err := runIP("-j", "-d", "address", "show")
	if err != nil {
		return nil, err
	}
	var list []nodeLink
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("decode node interfaces: %w", err)
	}
	links := make(map[string]nodeLink, len(list))
	for _, link := range list {
		links[link.Name] = link
	}
	return links, nil
}

func (l nodeLink) adminUp() bool {
	for _, flag := range l.Flags {
		if flag == "UP" {
			return true
		}
	}
	return false
}

func (l nodeLink) hasAddress() bool {
	for _, addr := range l.Addresses {
		if addr.Scope != "link" {
			return true
		}
	}
	return false
}

func (l nodeLink) candidate(bridge string) bool {
	if l.Name == "lo" || l.Name == bridge || l.Master != "" || l.LinkInfo.Kind == "bridge" || l.LinkInfo.Kind == "openvswitch" {
		return false
	}
	if l.hasAddress() {
		return false
	}
	return linkNamePattern.MatchString(l.Name)
}

// vlanParent reports whether the link can carry a new VLAN subinterface.
// The parent itself must be free of addresses and masters, and it has to be
// a kind of device that supports VLANs (nested VLANs are intentionally out).
func (l nodeLink) vlanParent(bridge string) bool {
	if !l.candidate(bridge) {
		return false
	}
	switch l.LinkInfo.Kind {
	case "", "bond", "team", "veth", "dummy", "macvlan", "ipvlan":
		return true
	default:
		return false
	}
}

func validVlanID(id int) bool {
	return id >= 0 && id <= 4094
}

func vlanDeviceName(parent string, id int) (string, error) {
	name := fmt.Sprintf("%s.%d", parent, id)
	if len(name) > 15 {
		return "", fmt.Errorf("%w: vlan interface name %q is longer than 15 characters", ErrLinkName, name)
	}
	if !linkNamePattern.MatchString(name) {
		return "", ErrLinkName
	}
	return name, nil
}

type bridgeFDBEntry struct {
	MAC    string   `json:"mac"`
	Ifname string   `json:"ifname"`
	VLAN   int      `json:"vlan"`
	State  string   `json:"state"`
	Flags  []string `json:"flags"`
}

func parseBridgeFDB(data []byte) ([]FDBEntry, error) {
	var raw []bridgeFDBEntry
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("decode bridge fdb: %w", err)
	}
	entries := make([]FDBEntry, 0, len(raw))
	for _, entry := range raw {
		if entry.MAC == "" || entry.Ifname == "" {
			continue
		}
		entries = append(entries, FDBEntry{
			MAC:   entry.MAC,
			Port:  entry.Ifname,
			VLAN:  entry.VLAN,
			State: entry.State,
			Flags: entry.Flags,
		})
	}
	isSelf := func(entry FDBEntry) bool {
		for _, flag := range entry.Flags {
			if flag == "self" {
				return true
			}
		}
		return false
	}
	sort.SliceStable(entries, func(i, j int) bool {
		// Learned and static port entries are more useful than the local
		// multicast addresses that every bridge owns, so keep those last.
		if isSelf(entries[i]) != isSelf(entries[j]) {
			return !isSelf(entries[i])
		}
		if entries[i].Port != entries[j].Port {
			return entries[i].Port < entries[j].Port
		}
		if entries[i].VLAN != entries[j].VLAN {
			return entries[i].VLAN < entries[j].VLAN
		}
		if entries[i].MAC != entries[j].MAC {
			return entries[i].MAC < entries[j].MAC
		}
		return entries[i].State < entries[j].State
	})
	return entries, nil
}

func nodeFDB(name string) ([]FDBEntry, error) {
	data, err := runBridge("-j", "fdb", "show", "br", name)
	if err != nil {
		return nil, err
	}
	return parseBridgeFDB(data)
}

func localBridge(name string, links map[string]nodeLink) Bridge {
	bridge := Bridge{Name: name, Type: "bridge", Node: true, Members: []string{}}
	for _, port := range links {
		if port.Master == name {
			bridge.Members = append(bridge.Members, port.Name)
		}
	}
	sort.Strings(bridge.Members)
	return bridge
}

func NodeBridge(name string) (BridgeMemberOptions, error) {
	if !linkNamePattern.MatchString(name) {
		return BridgeMemberOptions{}, ErrLinkName
	}
	links, err := nodeLinks()
	if err != nil {
		return BridgeMemberOptions{}, err
	}
	if links[name].LinkInfo.Kind != "bridge" {
		return BridgeMemberOptions{}, ErrBridgeNotFound
	}
	result := BridgeMemberOptions{
		Bridge:      localBridge(name, links),
		Available:   []string{},
		VlanParents: []string{},
		Fdb:         []FDBEntry{},
	}
	for _, link := range links {
		if link.candidate(name) {
			result.Available = append(result.Available, link.Name)
		}
		if link.vlanParent(name) {
			result.VlanParents = append(result.VlanParents, link.Name)
		}
	}
	sort.Strings(result.Available)
	sort.Strings(result.VlanParents)
	if fdb, err := nodeFDB(name); err != nil {
		result.FdbError = err.Error()
	} else {
		result.Fdb = fdb
	}
	return result, nil
}

func CreateNodeBridge(name string) error {
	if !linkNamePattern.MatchString(name) {
		return ErrLinkName
	}
	bridgeChanges.Lock()
	defer bridgeChanges.Unlock()
	links, err := nodeLinks()
	if err != nil {
		return err
	}
	if _, exists := links[name]; exists {
		return fmt.Errorf("%w: link %q already exists", ErrBridgeConflict, name)
	}
	if _, err := runIP("link", "add", "name", name, "type", "bridge"); err != nil {
		return err
	}
	if _, err := runIP("link", "set", "dev", name, "up"); err != nil {
		_, cleanup := runIP("link", "delete", "dev", name, "type", "bridge")
		if cleanup != nil {
			return fmt.Errorf("%w; cleanup: %v", err, cleanup)
		}
		return err
	}
	return nil
}

// CreateNodeBridgeVlan attaches a parent interface to the bridge. VLAN 0
// attaches the interface itself; 1-4094 creates <parent>.<vlan> and attaches
// that. Addresses are never allowed on either side: this API carries bridged
// L2 traffic, not host IP traffic.
func CreateNodeBridgeVlan(name, parent string, vlan int) error {
	if !linkNamePattern.MatchString(name) || !linkNamePattern.MatchString(parent) {
		return ErrLinkName
	}
	if !validVlanID(vlan) {
		return fmt.Errorf("%w: vlan must be between 0 and 4094", ErrVlanID)
	}
	bridgeChanges.Lock()
	defer bridgeChanges.Unlock()
	links, err := nodeLinks()
	if err != nil {
		return err
	}
	if links[name].LinkInfo.Kind != "bridge" {
		return ErrBridgeNotFound
	}
	port, exists := links[parent]
	if !exists {
		return fmt.Errorf("%w: parent interface %q not found", ErrBridgeNotFound, parent)
	}
	if vlan == 0 {
		if port.hasAddress() {
			return fmt.Errorf("%w: interface %q has an address", ErrBridgeConflict, parent)
		}
		if port.Master == name {
			return nil
		}
		if port.Master != "" {
			return fmt.Errorf("%w: interface %q already belongs to %q", ErrBridgeConflict, parent, port.Master)
		}
		if !port.candidate(name) {
			return fmt.Errorf("%w: interface %q cannot be a bridge member", ErrBridgeConflict, parent)
		}
		_, err = runIP("link", "set", "dev", parent, "master", name)
		return err
	}
	if !port.vlanParent(name) {
		return fmt.Errorf("%w: parent interface %q has an address, a master, or cannot carry a vlan", ErrBridgeConflict, parent)
	}
	childName, err := vlanDeviceName(parent, vlan)
	if err != nil {
		return err
	}
	// Creating and enslaving a VLAN subinterface requires the parent to be
	// administratively up. Bring it up for the user, and restore the previous
	// state if anything after this point fails.
	parentWasDown := !port.adminUp()
	keepParentUp := false
	if parentWasDown {
		if _, err := runIP("link", "set", "dev", parent, "up"); err != nil {
			return fmt.Errorf("%w: failed to bring parent interface %q up: %v", ErrBridgeConflict, parent, err)
		}
		defer func() {
			if !keepParentUp {
				_, _ = runIP("link", "set", "dev", parent, "down")
			}
		}()
	}
	if child, exists := links[childName]; exists {
		if child.LinkInfo.Kind != "vlan" {
			return fmt.Errorf("%w: link %q exists and is not a vlan interface", ErrBridgeConflict, childName)
		}
		if child.Link != "" && child.Link != parent {
			return fmt.Errorf("%w: vlan interface %q belongs to %q", ErrBridgeConflict, childName, child.Link)
		}
		if child.LinkInfo.InfoData.ID != 0 && child.LinkInfo.InfoData.ID != vlan {
			return fmt.Errorf("%w: vlan interface %q already uses vlan id %d", ErrBridgeConflict, childName, child.LinkInfo.InfoData.ID)
		}
		if child.hasAddress() {
			return fmt.Errorf("%w: vlan interface %q has an address", ErrBridgeConflict, childName)
		}
		if child.Master == name {
			keepParentUp = true
			return nil
		}
		if child.Master != "" {
			return fmt.Errorf("%w: vlan interface %q already belongs to %q", ErrBridgeConflict, childName, child.Master)
		}
		if _, err = runIP("link", "set", "dev", childName, "master", name); err != nil {
			return err
		}
		keepParentUp = true
		return nil
	}

	if _, err := runIP("link", "add", "link", parent, "name", childName,
		"type", "vlan", "id", strconv.Itoa(vlan)); err != nil {
		return err
	}
	cleanup := func() {
		_, _ = runIP("link", "delete", "dev", childName, "type", "vlan")
	}
	if _, err := runIP("link", "set", "dev", childName, "up"); err != nil {
		cleanup()
		return err
	}
	if _, err := runIP("link", "set", "dev", childName, "master", name); err != nil {
		cleanup()
		return err
	}
	keepParentUp = true
	return nil
}

func validVxlanVNI(vni int) bool {
	return vni >= 1 && vni <= 16777215
}

func validVxlanPort(port int) bool {
	return port >= 1 && port <= 65535
}

func vxlanDeviceName(name string, vni int) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = fmt.Sprintf("vxlan%d", vni)
	}
	if len(name) > 15 || !linkNamePattern.MatchString(name) {
		return "", ErrLinkName
	}
	return name, nil
}

func validVxlanIP(value string) bool {
	ip := net.ParseIP(value)
	return ip != nil && !ip.IsUnspecified()
}

// CreateNodeBridgeVxlan creates a VXLAN interface and attaches it to a Linux
// bridge. An existing matching VXLAN is reused instead of recreated.
func CreateNodeBridgeVxlan(name string, conf VxlanConfig) error {
	if !linkNamePattern.MatchString(name) {
		return ErrLinkName
	}
	if !validVxlanVNI(conf.VNI) {
		return fmt.Errorf("%w: vni must be between 1 and 16777215", ErrVxlan)
	}
	remote := strings.TrimSpace(conf.Remote)
	local := strings.TrimSpace(conf.Local)
	if !validVxlanIP(remote) {
		return fmt.Errorf("%w: remote address %q is not a valid IP", ErrVxlan, remote)
	}
	if local != "" && !validVxlanIP(local) {
		return fmt.Errorf("%w: local address %q is not a valid IP", ErrVxlan, local)
	}
	port := conf.Port
	if port == 0 {
		port = 4789
	}
	if !validVxlanPort(port) {
		return fmt.Errorf("%w: destination port must be between 1 and 65535", ErrVxlan)
	}
	devName, err := vxlanDeviceName(conf.Name, conf.VNI)
	if err != nil {
		return err
	}

	bridgeChanges.Lock()
	defer bridgeChanges.Unlock()
	links, err := nodeLinks()
	if err != nil {
		return err
	}
	if links[name].LinkInfo.Kind != "bridge" {
		return ErrBridgeNotFound
	}
	if dev, exists := links[devName]; exists {
		if dev.LinkInfo.Kind != "vxlan" {
			return fmt.Errorf("%w: link %q exists and is not a vxlan interface", ErrBridgeConflict, devName)
		}
		info := dev.LinkInfo.InfoData
		if info.ID != 0 && info.ID != conf.VNI {
			return fmt.Errorf("%w: vxlan interface %q already uses vni %d", ErrBridgeConflict, devName, info.ID)
		}
		if info.Remote != "" && info.Remote != remote {
			return fmt.Errorf("%w: vxlan interface %q uses remote %q", ErrBridgeConflict, devName, info.Remote)
		}
		if info.Local != local {
			return fmt.Errorf("%w: vxlan interface %q uses local %q", ErrBridgeConflict, devName, info.Local)
		}
		if info.Port != 0 && info.Port != port {
			return fmt.Errorf("%w: vxlan interface %q uses port %d", ErrBridgeConflict, devName, info.Port)
		}
		if dev.hasAddress() {
			return fmt.Errorf("%w: vxlan interface %q has an address", ErrBridgeConflict, devName)
		}
		if dev.Master == name {
			if !dev.adminUp() {
				if _, err := runIP("link", "set", "dev", devName, "up"); err != nil {
					return err
				}
			}
			return nil
		}
		if dev.Master != "" {
			return fmt.Errorf("%w: vxlan interface %q already belongs to %q", ErrBridgeConflict, devName, dev.Master)
		}
		wasDown := !dev.adminUp()
		if wasDown {
			if _, err := runIP("link", "set", "dev", devName, "up"); err != nil {
				return err
			}
		}
		if _, err := runIP("link", "set", "dev", devName, "master", name); err != nil {
			if wasDown {
				_, _ = runIP("link", "set", "dev", devName, "down")
			}
			return err
		}
		return nil
	}

	args := []string{"link", "add", "name", devName, "type", "vxlan",
		"id", strconv.Itoa(conf.VNI), "remote", remote, "dstport", strconv.Itoa(port)}
	if local != "" {
		args = append(args, "local", local)
	}
	if _, err := runIP(args...); err != nil {
		return err
	}
	cleanup := func() {
		_, _ = runIP("link", "delete", "dev", devName, "type", "vxlan")
	}
	if _, err := runIP("link", "set", "dev", devName, "up"); err != nil {
		cleanup()
		return err
	}
	if _, err := runIP("link", "set", "dev", devName, "master", name); err != nil {
		cleanup()
		return err
	}
	return nil
}

func DeleteNodeBridge(name string, check func(string) error) error {
	if !linkNamePattern.MatchString(name) {
		return ErrLinkName
	}
	bridgeChanges.Lock()
	defer bridgeChanges.Unlock()
	links, err := nodeLinks()
	if err != nil {
		return err
	}
	link := links[name]
	if link.LinkInfo.Kind != "bridge" {
		return ErrBridgeNotFound
	}
	if len(localBridge(name, links).Members) > 0 {
		return fmt.Errorf("%w: remove the bridge members first", ErrBridgeConflict)
	}
	if link.Master != "" {
		return fmt.Errorf("%w: bridge %q belongs to %q", ErrBridgeConflict, name, link.Master)
	}
	for _, addr := range link.Addresses {
		if addr.Scope != "link" {
			return fmt.Errorf("%w: bridge %q has a configured address", ErrBridgeConflict, name)
		}
	}
	if err := check(name); err != nil {
		return err
	}
	_, err = runIP("link", "delete", "dev", name, "type", "bridge")
	return err
}

func SetNodeBridgeMember(name, member string, attach bool) error {
	if !linkNamePattern.MatchString(name) || !linkNamePattern.MatchString(member) {
		return ErrLinkName
	}
	bridgeChanges.Lock()
	defer bridgeChanges.Unlock()
	links, err := nodeLinks()
	if err != nil {
		return err
	}
	port, exists := links[member]
	if links[name].LinkInfo.Kind != "bridge" || !exists {
		return ErrBridgeNotFound
	}
	if attach {
		if port.Master == name {
			return nil
		}
		if !port.candidate(name) {
			return fmt.Errorf("%w: interface %q has an address, already has a master, or cannot be enslaved", ErrBridgeConflict, member)
		}
		_, err = runIP("link", "set", "dev", member, "master", name)
		return err
	}
	if port.Master != name {
		return fmt.Errorf("%w: interface %q is not a member of %q", ErrBridgeConflict, member, name)
	}
	_, err = runIP("link", "set", "dev", member, "nomaster")
	return err
}
