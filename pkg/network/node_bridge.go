package network

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrBridgeNotFound = errors.New("bridge or interface not found")
	ErrBridgeConflict = errors.New("bridge operation conflicts with current configuration")
	ErrLinkName       = errors.New("invalid link name")
	linkNamePattern   = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14}$`)
	bridgeChanges     sync.Mutex
)

type nodeLink struct {
	Name     string `json:"ifname"`
	Master   string `json:"master"`
	LinkInfo struct {
		Kind string `json:"info_kind"`
	} `json:"linkinfo"`
	Addresses []struct {
		Scope string `json:"scope"`
	} `json:"addr_info"`
}

type BridgeMemberOptions struct {
	Bridge    Bridge   `json:"bridge"`
	Available []string `json:"available"`
}

func runIP(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	data, err := exec.CommandContext(ctx, "ip", args...).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("ip %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(data)))
	}
	return data, nil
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

func (l nodeLink) candidate(bridge string) bool {
	if l.Name == "lo" || l.Name == bridge || l.Master != "" || l.LinkInfo.Kind == "bridge" || l.LinkInfo.Kind == "openvswitch" {
		return false
	}
	for _, addr := range l.Addresses {
		if addr.Scope != "link" {
			return false
		}
	}
	return linkNamePattern.MatchString(l.Name)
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
	result := BridgeMemberOptions{Bridge: localBridge(name, links), Available: []string{}}
	for _, link := range links {
		if link.candidate(name) {
			result.Available = append(result.Available, link.Name)
		}
	}
	sort.Strings(result.Available)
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
