package network

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/libstar"
)

// BridgeMemberState is one VLAN/parent pair attached to a LightStar-managed
// bridge. VLAN 0 means the parent itself is enslaved; 1-4094 means a
// <parent>.<vlan> subinterface is created and enslaved.
type BridgeMemberState struct {
	Parent string `json:"parent"`
	VLAN   int    `json:"vlan"`
}

// BridgeState is the desired state of one Linux bridge created by LightStar.
type BridgeState struct {
	STP     bool                `json:"stp,omitempty"`
	Members []BridgeMemberState `json:"members,omitempty"`
	Links   []string            `json:"links,omitempty"`
	Vxlans  []VxlanConfig       `json:"vxlans,omitempty"`
}

// HostState is the LightStar-owned desired state of host networking that has
// to be restored before autostarting datastores, networks and guests: SR-IOV
// VF counts and the Linux bridges LightStar created.
type HostState struct {
	SRIOV   map[string]int          `json:"sriov,omitempty"`
	Bridges map[string]*BridgeState `json:"bridges,omitempty"`

	mu     sync.Mutex
	path   string
	exists bool
}

var HOST = &HostState{}

func (s *HostState) Load(confDir string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.path = filepath.Join(confDir, "host.json")
	s.exists = false
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		s.SRIOV = nil
		s.Bridges = nil
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, s); err != nil {
		return fmt.Errorf("read host state: %w", err)
	}
	s.exists = true
	return nil
}

// Exists reports whether host.json was present at Load time.
func (s *HostState) Exists() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exists
}

func (s *HostState) saveLocked() error {
	if s.path == "" {
		return errors.New("host state is not loaded")
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(s.path), ".host-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := file.Chmod(0600); err != nil {
		_ = file.Close()
		return err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), s.path); err != nil {
		return err
	}
	s.exists = true
	return nil
}

// SeedSRIOV records the VF counts currently present on the host. It is only
// used on the first start, so a host prepared by sriov-up is reproduced by
// LightStar on later boots.
func (s *HostState) SeedSRIOV() error {
	ports, err := ListSRIOV()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.SRIOV) != 0 {
		return nil
	}
	s.SRIOV = make(map[string]int, len(ports))
	for _, port := range ports {
		if port.NumVFs > 0 {
			s.SRIOV[port.Name] = port.NumVFs
		}
	}
	return s.saveLocked()
}

// SetSRIOV records the desired VF count of one PF.
func (s *HostState) SetSRIOV(name string, count int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.SRIOV == nil {
		s.SRIOV = make(map[string]int)
	}
	s.SRIOV[name] = count
	return s.saveLocked()
}

// Manages reports whether the bridge was created through LightStar and is
// therefore restored on startup. Bridges owned by NetworkManager or libvirt
// are left alone.
func (s *HostState) Manages(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.Bridges[name]
	return ok
}

func (s *HostState) AddBridge(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Bridges == nil {
		s.Bridges = make(map[string]*BridgeState)
	}
	if _, ok := s.Bridges[name]; ok {
		return nil
	}
	s.Bridges[name] = &BridgeState{
		Members: make([]BridgeMemberState, 0, 4),
		Links:   make([]string, 0, 4),
		Vxlans:  make([]VxlanConfig, 0, 2),
	}
	return s.saveLocked()
}

func (s *HostState) RemoveBridge(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.Bridges[name]; !ok {
		return nil
	}
	delete(s.Bridges, name)
	return s.saveLocked()
}

func (s *HostState) SetBridgeSTP(name string, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.Bridges[name]
	if !ok {
		return nil
	}
	st.STP = enabled
	return s.saveLocked()
}

func (s *HostState) AddBridgeMember(name, parent string, vlan int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.Bridges[name]
	if !ok {
		return nil
	}
	for _, member := range st.Members {
		if member.Parent == parent && member.VLAN == vlan {
			return nil
		}
	}
	st.Members = append(st.Members, BridgeMemberState{Parent: parent, VLAN: vlan})
	return s.saveLocked()
}

func (s *HostState) AddBridgeLink(name, link string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.Bridges[name]
	if !ok {
		return nil
	}
	for _, item := range st.Links {
		if item == link {
			return nil
		}
	}
	st.Links = append(st.Links, link)
	return s.saveLocked()
}

func (s *HostState) RemoveBridgeLink(name, link string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.Bridges[name]
	if !ok {
		return nil
	}
	kept := st.Links[:0]
	for _, item := range st.Links {
		if item != link {
			kept = append(kept, item)
		}
	}
	if len(kept) == len(st.Links) {
		return nil
	}
	st.Links = kept
	return s.saveLocked()
}

func (s *HostState) AddBridgeVxlan(name string, conf VxlanConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.Bridges[name]
	if !ok {
		return nil
	}
	for i, item := range st.Vxlans {
		if item.Name == conf.Name || (item.VNI == conf.VNI && item.Remote == conf.Remote) {
			st.Vxlans[i] = conf
			return s.saveLocked()
		}
	}
	st.Vxlans = append(st.Vxlans, conf)
	return s.saveLocked()
}

func (s *HostState) snapshot() (map[string]int, map[string]BridgeState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sriov := make(map[string]int, len(s.SRIOV))
	for name, count := range s.SRIOV {
		sriov[name] = count
	}
	bridges := make(map[string]BridgeState, len(s.Bridges))
	for name, st := range s.Bridges {
		if st == nil {
			continue
		}
		copied := BridgeState{
			STP:     st.STP,
			Members: append([]BridgeMemberState(nil), st.Members...),
			Links:   append([]string(nil), st.Links...),
			Vxlans:  append([]VxlanConfig(nil), st.Vxlans...),
		}
		bridges[name] = copied
	}
	return sriov, bridges
}

// Apply restores SR-IOV functions and LightStar-managed Linux bridges. It runs
// once per start, before the autostart sequence.
func (s *HostState) Apply() {
	sriov, bridges := s.snapshot()
	if len(sriov) > 0 {
		applySRIOV(sriov)
	}
	for name, st := range bridges {
		applyBridge(name, st)
	}
}

func applySRIOV(want map[string]int) {
	ports, err := ListSRIOV()
	if err != nil {
		libstar.Warn("autostart: list sriov: %v", err)
		return
	}
	present := make(map[string]SRIOVPF, len(ports))
	for _, port := range ports {
		present[port.Name] = port
	}
	running := hasRunningGuests()
	for name, count := range want {
		port, ok := present[name]
		if !ok {
			libstar.Warn("autostart: sriov pf %s not found", name)
			continue
		}
		// libvirt refuses to configure a VF while the PF is administratively
		// down, so always restore the link before the count.
		if links, err := nodeLinks(); err == nil {
			if link, ok := links[name]; ok && !link.adminUp() {
				if _, err := runIP("link", "set", "dev", name, "up"); err != nil {
					libstar.Warn("autostart: bring %s up: %v", name, err)
				}
			}
		}
		if port.NumVFs == count {
			continue
		}
		if running {
			libstar.Warn("autostart: skip sriov %s %d->%d, guests are running",
				name, port.NumVFs, count)
			continue
		}
		if err := SetSRIOVNumVFs(name, count); err != nil {
			libstar.Warn("autostart: set sriov %s to %d: %v", name, count, err)
			continue
		}
		libstar.Info("autostart: sriov %s %d->%d", name, port.NumVFs, count)
	}
}

func hasRunningGuests() bool {
	domains, err := compute.ListDomains()
	if err != nil {
		return false
	}
	for i := range domains {
		if running, _ := domains[i].IsActive(); running {
			return true
		}
	}
	return false
}

func applyBridge(name string, st BridgeState) {
	links, err := nodeLinks()
	if err != nil {
		libstar.Warn("autostart: inspect links for %s: %v", name, err)
		return
	}
	if link, ok := links[name]; !ok {
		if err := CreateNodeBridge(name); err != nil {
			libstar.Warn("autostart: create bridge %s: %v", name, err)
			return
		}
		libstar.Info("autostart: created bridge %s", name)
	} else if link.LinkInfo.Kind != "bridge" {
		libstar.Warn("autostart: %s exists and is not a bridge", name)
		return
	}
	if err := SetNodeBridgeSTP(name, st.STP); err != nil {
		libstar.Warn("autostart: stp %s: %v", name, err)
	}
	for _, member := range st.Members {
		if err := CreateNodeBridgeVlan(name, member.Parent, member.VLAN); err != nil {
			libstar.Warn("autostart: %s member %s vlan %d: %v",
				name, member.Parent, member.VLAN, err)
		}
	}
	for _, member := range st.Links {
		if err := SetNodeBridgeMember(name, member, true); err != nil {
			libstar.Warn("autostart: %s member %s: %v", name, member, err)
		}
	}
	for _, conf := range st.Vxlans {
		if err := CreateNodeBridgeVxlan(name, conf); err != nil {
			libstar.Warn("autostart: %s vxlan %s: %v", name, conf.Name, err)
		}
	}
}
