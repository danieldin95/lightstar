package network

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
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

type nodeAddress struct {
	Address   string `json:"local"`
	PrefixLen int    `json:"prefixlen"`
	Scope     string `json:"scope"`
}

type nodeLink struct {
	Alias     string   `json:"ifalias"`
	Name      string   `json:"ifname"`
	Master    string   `json:"master"`
	Link      string   `json:"link"`
	Address   string   `json:"address"`
	MTU       int      `json:"mtu"`
	OperState string   `json:"operstate"`
	Flags     []string `json:"flags"`
	LinkInfo  struct {
		Kind     string `json:"info_kind"`
		InfoData struct {
			ID       int    `json:"id"`
			Remote   string `json:"remote"`
			Local    string `json:"local"`
			Port     int    `json:"port"`
			Learning bool   `json:"learning"`
			STPState int    `json:"stp_state"`
		} `json:"info_data"`
	} `json:"linkinfo"`
	Addresses []nodeAddress `json:"addr_info"`
}

type BridgeMemberOptions struct {
	Bridge        Bridge               `json:"bridge"`
	Available     []string             `json:"available"`
	VlanParents   []string             `json:"vlanParents"`
	MemberDetails []BridgeMemberDetail `json:"memberDetails"`
	Fdb           []FDBEntry           `json:"fdb"`
	FdbError      string               `json:"fdbError,omitempty"`
}

// BridgeMemberDetail describes one interface currently enslaved to a bridge.
type BridgeMemberDetail struct {
	Name      string   `json:"name"`
	PortNo    int      `json:"portNo,omitempty"`
	Kind      string   `json:"kind"`
	STPState  string   `json:"stpState,omitempty"`
	State     string   `json:"state"`
	LinkUp    bool     `json:"linkUp"`
	OperState string   `json:"operState,omitempty"`
	MAC       string   `json:"mac,omitempty"`
	MTU       int      `json:"mtu,omitempty"`
	Master    string   `json:"master,omitempty"`
	Parent    string   `json:"parent,omitempty"`
	VLAN      int      `json:"vlan,omitempty"`
	VNI       int      `json:"vni,omitempty"`
	Remote    string   `json:"remote,omitempty"`
	Local     string   `json:"local,omitempty"`
	Port      int      `json:"port,omitempty"`
	Addresses []string `json:"addresses"`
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

// FDBEntry mirrors a brctl showmacs row: bridge port number, MAC address,
// whether the MAC is local, and the remaining ageing time in seconds.
type FDBEntry struct {
	PortNo int     `json:"portNo"`
	Port   string  `json:"port,omitempty"`
	MAC    string  `json:"mac"`
	Local  bool    `json:"local"`
	Ageing float64 `json:"ageing"`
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

func nodeLinks() (map[string]nodeLink, error) {
	data, err := runIP("-j", "-d", "address", "show")
	if err != nil {
		return nil, err
	}
	return decodeNodeLinks(data)
}

func decodeNodeLinks(data []byte) (map[string]nodeLink, error) {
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

func parseBridgeFDB(data []byte) ([]FDBEntry, error) {
	entries := make([]FDBEntry, 0, 32)
	seen := make(map[string]struct{}, 32)
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		portNo, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		mac := fields[1]
		if !strings.Contains(mac, ":") {
			continue
		}
		ageing, err := strconv.ParseFloat(fields[3], 64)
		if err != nil {
			continue
		}
		entry := FDBEntry{
			PortNo: portNo,
			MAC:    mac,
			Local:  strings.EqualFold(fields[2], "yes"),
			Ageing: ageing,
		}
		key := fmt.Sprintf("%d|%s|%t", entry.PortNo, entry.MAC, entry.Local)
		if _, duplicate := seen[key]; duplicate {
			continue
		}
		seen[key] = struct{}{}
		entries = append(entries, entry)
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].PortNo != entries[j].PortNo {
			return entries[i].PortNo < entries[j].PortNo
		}
		if entries[i].MAC != entries[j].MAC {
			return entries[i].MAC < entries[j].MAC
		}
		return entries[i].Ageing < entries[j].Ageing
	})
	return entries, nil
}

func nodeFDB(name string) ([]FDBEntry, error) {
	data, err := runNet("brctl", "showmacs", name)
	if err != nil {
		return nil, err
	}
	return parseBridgeFDB(data)
}

func localBridge(name string, links map[string]nodeLink) Bridge {
	bridge := Bridge{
		Name:    name,
		Type:    "bridge",
		Node:    true,
		STP:     links[name].LinkInfo.InfoData.STPState == 1,
		Members: []string{},
	}
	for _, port := range links {
		if port.Master == name {
			bridge.Members = append(bridge.Members, port.Name)
		}
	}
	sort.Strings(bridge.Members)
	return bridge
}

func bridgePortNo(bridge, member string) int {
	data, err := os.ReadFile(filepath.Join("/sys/class/net", bridge, "brif", member, "port_no"))
	if err != nil {
		return 0
	}
	value, err := strconv.ParseInt(strings.TrimSpace(string(data)), 0, 64)
	if err != nil || value <= 0 {
		return 0
	}
	return int(value)
}

func stpStateName(value string) string {
	switch strings.TrimSpace(value) {
	case "0":
		return "disabled"
	case "1":
		return "listening"
	case "2":
		return "learning"
	case "3":
		return "forwarding"
	case "4":
		return "blocking"
	default:
		return ""
	}
}

func bridgePortSTPState(bridge, member string) string {
	data, err := os.ReadFile(filepath.Join("/sys/class/net", bridge, "brif", member, "state"))
	if err != nil {
		return ""
	}
	return stpStateName(string(data))
}

func assignFDBPorts(entries []FDBEntry, details []BridgeMemberDetail) {
	names := make(map[int]string, len(details))
	for _, detail := range details {
		if detail.PortNo > 0 {
			names[detail.PortNo] = detail.Name
		}
	}
	for i := range entries {
		if name, ok := names[entries[i].PortNo]; ok {
			entries[i].Port = name
		}
	}
}

func bridgeMemberDetail(bridge string, link nodeLink) BridgeMemberDetail {
	detail := BridgeMemberDetail{
		Name:      link.Name,
		PortNo:    bridgePortNo(bridge, link.Name),
		Kind:      link.LinkInfo.Kind,
		STPState:  bridgePortSTPState(bridge, link.Name),
		OperState: link.OperState,
		MAC:       link.Address,
		MTU:       link.MTU,
		Master:    link.Master,
		Parent:    link.Link,
		Addresses: []string{},
	}
	if link.adminUp() {
		detail.State = "up"
	} else {
		detail.State = "down"
	}
	for _, flag := range link.Flags {
		if flag == "LOWER_UP" {
			detail.LinkUp = true
			break
		}
	}
	switch detail.Kind {
	case "vlan":
		detail.VLAN = link.LinkInfo.InfoData.ID
	case "vxlan":
		detail.VNI = link.LinkInfo.InfoData.ID
		detail.Remote = link.LinkInfo.InfoData.Remote
		detail.Local = link.LinkInfo.InfoData.Local
		detail.Port = link.LinkInfo.InfoData.Port
	}
	for _, addr := range link.Addresses {
		if addr.Address == "" {
			continue
		}
		value := addr.Address
		if addr.PrefixLen > 0 {
			value = fmt.Sprintf("%s/%d", value, addr.PrefixLen)
		}
		detail.Addresses = append(detail.Addresses, value)
	}
	return detail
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
		Bridge:        localBridge(name, links),
		Available:     []string{},
		VlanParents:   []string{},
		MemberDetails: []BridgeMemberDetail{},
		Fdb:           []FDBEntry{},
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
	for _, member := range result.Bridge.Members {
		if link, ok := links[member]; ok {
			result.MemberDetails = append(result.MemberDetails, bridgeMemberDetail(name, link))
		}
	}
	if fdb, err := nodeFDB(name); err != nil {
		result.FdbError = err.Error()
	} else {
		assignFDBPorts(fdb, result.MemberDetails)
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

// SetNodeBridgeSTP enables or disables spanning tree protocol on a bridge.
func SetNodeBridgeSTP(name string, enabled bool) error {
	if !linkNamePattern.MatchString(name) {
		return ErrLinkName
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
	state := "0"
	if enabled {
		state = "1"
	}
	_, err = runIP("link", "set", "dev", name, "type", "bridge", "stp_state", state)
	return err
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
