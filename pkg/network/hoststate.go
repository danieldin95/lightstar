package network

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/schema"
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
	Segments  map[int]schema.TopologySegment `json:"segments,omitempty"`
	attaching map[int]int
	SRIOV     map[string]int          `json:"sriov,omitempty"`
	Bridges   map[string]*BridgeState `json:"bridges,omitempty"`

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
	s.Segments = nil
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
	previous := s.SRIOV
	s.SRIOV = make(map[string]int, len(ports))
	for _, port := range ports {
		if port.NumVFs > 0 {
			s.SRIOV[port.Name] = port.NumVFs
		}
	}
	if err := s.saveLocked(); err != nil {
		s.SRIOV = previous
		return err
	}
	return nil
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
// before the autostart sequence and again when recovery is retried.
func (s *HostState) Apply() error {
	sriov, bridges := s.snapshot()
	var failures []error
	if len(sriov) > 0 {
		if err := applySRIOV(sriov); err != nil {
			failures = append(failures, err)
		}
	}
	for name, state := range bridges {
		if err := applyBridge(name, state); err != nil {
			failures = append(failures, fmt.Errorf("bridge %s: %w", name, err))
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, segment := range s.Segments {
		if err := applySegment(segment, false); err != nil {
			failures = append(failures, fmt.Errorf("segment %d: %w", segment.VNI, err))
		}
	}
	return errors.Join(failures...)
}

func applySRIOV(want map[string]int) error {
	ports, err := ListSRIOV()
	if err != nil {
		return err
	}
	present := make(map[string]SRIOVPF, len(ports))
	for _, port := range ports {
		present[port.Name] = port
	}
	var failures []error
	for name, count := range want {
		err := restorePF(name, count, present)
		if err != nil {
			failures = append(failures, fmt.Errorf("sriov %s: %w", name, err))
		}
	}
	return errors.Join(failures...)
}

func restorePF(name string, count int, present map[string]SRIOVPF) error {
	port, ok := present[name]
	if !ok {
		return errors.New("PF not found")
	}
	links, err := nodeLinks()
	if err != nil {
		return err
	}
	if link, ok := links[name]; ok && !link.adminUp() {
		if _, err := runIP("link", "set", "dev", name, "up"); err != nil {
			return err
		}
	}
	if port.NumVFs == count {
		return nil
	}
	running, err := hasRunningGuests()
	if err != nil {
		return err
	}
	if running {
		return errors.New("cannot change VF count while guests are running")
	}
	return SetSRIOVNumVFs(name, count)
}

func hasRunningGuests() (bool, error) {
	domains, err := compute.ListDomains()
	if err != nil {
		return false, err
	}
	for i := range domains {
		running, err := domains[i].IsActive()
		if err != nil {
			return false, err
		}
		if running {
			return true, nil
		}
	}
	return false, nil
}

func applyBridge(name string, st BridgeState) error {
	links, err := nodeLinks()
	if err != nil {
		return err
	}
	if link, ok := links[name]; !ok {
		if err := CreateNodeBridge(name); err != nil {
			return err
		}
	} else if link.LinkInfo.Kind != "bridge" {
		return errors.New("interface exists and is not a bridge")
	}
	if err := SetNodeBridgeSTP(name, st.STP); err != nil {
		return err
	}
	for _, member := range st.Members {
		if err := CreateNodeBridgeVlan(name, member.Parent, member.VLAN); err != nil {
			return err
		}
	}
	for _, member := range st.Links {
		if err := SetNodeBridgeMember(name, member, true); err != nil {
			return err
		}
	}
	for _, conf := range st.Vxlans {
		if err := CreateNodeBridgeVxlan(name, conf); err != nil {
			return err
		}
	}
	return nil
}
