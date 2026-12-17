package network

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
)

const testSegmentID = "ct-0123456789abcdef"

func validTestSegment() schema.TopologySegment {
	return schema.TopologySegment{
		ID: testSegmentID, VNI: 10000, Prefix: "10.77.0.0/25", MTU: 1450,
		Local: "192.0.2.1", Peers: []string{"192.0.2.2", "192.0.2.3"},
	}
}

func TestValidateSegment(t *testing.T) {
	valid := validTestSegment()
	if err := ValidateSegment(valid); err != nil {
		t.Fatalf("valid segment rejected: %v", err)
	}
	local := valid
	local.Local, local.Peers = "", nil
	if err := ValidateSegment(local); err != nil {
		t.Fatalf("single-node segment rejected: %v", err)
	}
	cases := []struct {
		name string
		edit func(*schema.TopologySegment)
	}{
		{"bad allocation ID", func(s *schema.TopologySegment) { s.ID = "ct-short" }},
		{"VNI below range", func(s *schema.TopologySegment) { s.VNI = schema.MinEnvironmentVNI - 1 }},
		{"VNI above range", func(s *schema.TopologySegment) { s.VNI = schema.MaxEnvironmentVNI + 1 }},
		{"bad prefix", func(s *schema.TopologySegment) { s.Prefix = "10.77.0.1/25" }},
		{"bad MTU", func(s *schema.TopologySegment) { s.MTU = 100 }},
		{"local endpoint without peer", func(s *schema.TopologySegment) { s.Peers = nil }},
		{"invalid local endpoint", func(s *schema.TopologySegment) { s.Local = "127.0.0.1" }},
		{"invalid peer", func(s *schema.TopologySegment) { s.Peers = []string{"node-b"} }},
		{"duplicate peer", func(s *schema.TopologySegment) { s.Peers = []string{"192.0.2.2", "192.0.2.2"} }},
		{"local peer", func(s *schema.TopologySegment) { s.Peers = []string{"192.0.2.1"} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := validTestSegment()
			tc.edit(&spec)
			if err := ValidateSegment(spec); err == nil {
				t.Fatal("invalid segment accepted")
			}
		})
	}
}

// fakeSegmentNet keeps just enough kernel state for the ip/bridge commands
// issued by applySegment, checkUnderlay and segmentFDB.
type fakeSegmentNet struct {
	mu    sync.Mutex
	links map[string]*nodeLink
	fdb   map[string]map[string]bool
	calls [][]string
}

func newFakeSegmentNet() *fakeSegmentNet {
	eth := &nodeLink{
		Name:      "eth0",
		MTU:       1500,
		Flags:     []string{"UP"},
		Addresses: []nodeAddress{{Address: "192.0.2.10/24", Scope: "global"}},
	}
	return &fakeSegmentNet{
		links: map[string]*nodeLink{"eth0": eth},
		fdb:   map[string]map[string]bool{},
	}
}

func (f *fakeSegmentNet) run(name string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, append([]string{name}, args...))
	switch name {
	case "ip":
		return f.ip(args)
	case "bridge":
		return f.bridge(args)
	}
	return nil, fmt.Errorf("unexpected command %s %v", name, args)
}

func (f *fakeSegmentNet) ip(args []string) ([]byte, error) {
	if len(args) >= 4 && args[0] == "-j" && args[len(args)-1] == "show" {
		links := make([]nodeLink, 0, len(f.links))
		for _, link := range f.links {
			links = append(links, *link)
		}
		sort.Slice(links, func(i, j int) bool { return links[i].Name < links[j].Name })
		return json.Marshal(links)
	}
	if len(args) >= 3 && args[0] == "-j" && args[1] == "route" && args[2] == "get" {
		return []byte(`[{"dev":"eth0"}]`), nil
	}
	if len(args) < 2 || args[0] != "link" {
		return nil, fmt.Errorf("unexpected ip command %v", args)
	}
	switch args[1] {
	case "add":
		link := &nodeLink{Flags: []string{"UP"}}
		for i := 2; i < len(args); i++ {
			switch args[i] {
			case "name":
				link.Name = args[i+1]
				i++
			case "alias":
				link.Alias = args[i+1]
				i++
			case "type":
				link.LinkInfo.Kind = args[i+1]
				i++
			case "id":
				link.LinkInfo.InfoData.ID, _ = strconv.Atoi(args[i+1])
				i++
			case "local":
				link.LinkInfo.InfoData.Local = args[i+1]
				i++
			case "dstport":
				link.LinkInfo.InfoData.Port, _ = strconv.Atoi(args[i+1])
				i++
			}
		}
		if link.Name == "" {
			return nil, fmt.Errorf("link add without a name: %v", args)
		}
		f.links[link.Name] = link
		return nil, nil
	case "set":
		index := 2
		if len(args) > 3 && args[2] == "dev" {
			index = 3
		}
		if len(args) <= index || args[index] == "" {
			return nil, fmt.Errorf("link set without a device: %v", args)
		}
		link := f.links[args[index]]
		if link == nil {
			return nil, fmt.Errorf("link %s does not exist", args[index])
		}
		for i := index + 1; i < len(args); i++ {
			switch args[i] {
			case "alias":
				link.Alias = args[i+1]
				i++
			case "mtu":
				link.MTU, _ = strconv.Atoi(args[i+1])
				i++
			case "master":
				link.Master = args[i+1]
				i++
			case "up":
				link.Flags = []string{"UP"}
			}
		}
		return nil, nil
	case "delete":
		if len(args) < 4 {
			return nil, fmt.Errorf("link delete without a device: %v", args)
		}
		delete(f.links, args[3])
		return nil, nil
	}
	return nil, fmt.Errorf("unexpected ip link command %v", args)
}

func (f *fakeSegmentNet) bridge(args []string) ([]byte, error) {
	if len(args) >= 4 && args[0] == "link" && args[1] == "set" {
		return nil, nil
	}
	if len(args) >= 5 && args[0] == "-j" && args[1] == "fdb" && args[2] == "show" {
		dev := args[4]
		entries := make([]map[string]string, 0, len(f.fdb[dev]))
		for peer := range f.fdb[dev] {
			entries = append(entries, map[string]string{"mac": "00:00:00:00:00:00", "dst": peer})
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i]["dst"] < entries[j]["dst"] })
		return json.Marshal(entries)
	}
	if len(args) >= 8 && args[0] == "fdb" && args[1] == "append" && args[3] == "dev" && args[5] == "dst" {
		dev, peer := args[4], args[6]
		if f.fdb[dev] == nil {
			f.fdb[dev] = make(map[string]bool)
		}
		f.fdb[dev][peer] = true
		return nil, nil
	}
	if len(args) >= 8 && args[0] == "fdb" && args[1] == "del" && args[3] == "dev" && args[5] == "dst" {
		delete(f.fdb[args[4]], args[6])
		return nil, nil
	}
	return nil, fmt.Errorf("unexpected bridge command %v", args)
}

func (f *fakeSegmentNet) link(name string) *nodeLink {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.links[name]
}

func (f *fakeSegmentNet) callCount(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	count := 0
	for _, call := range f.calls {
		if strings.HasPrefix(strings.Join(call, " "), prefix) {
			count++
		}
	}
	return count
}

func fakeSegmentHost(t *testing.T, fake *fakeSegmentNet) *HostState {
	t.Helper()
	old := segmentCommand
	segmentCommand = fake.run
	t.Cleanup(func() { segmentCommand = old })
	state := &HostState{}
	if err := state.Load(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	return state
}

func TestHostStateSegmentLifecycle(t *testing.T) {
	fake := newFakeSegmentNet()
	state := fakeSegmentHost(t, fake)
	spec := validTestSegment()
	if err := state.EnsureSegment(spec); err != nil {
		t.Fatalf("ensure segment: %v", err)
	}
	if got := state.Segments[spec.VNI]; got.ID != spec.ID || got.Local != spec.Local ||
		len(got.Peers) != 2 || got.Peers[0] != spec.Peers[0] {
		t.Fatalf("stored segment = %+v", got)
	}
	bridge, vxlan := fake.link(spec.Bridge()), fake.link(spec.Device())
	if bridge == nil || bridge.LinkInfo.Kind != "bridge" || bridge.Alias != "polarstar-"+spec.ID || bridge.MTU != spec.MTU {
		t.Fatalf("bridge link = %+v", bridge)
	}
	if vxlan == nil || vxlan.LinkInfo.Kind != "vxlan" || vxlan.LinkInfo.InfoData.ID != spec.VNI ||
		vxlan.LinkInfo.InfoData.Local != spec.Local || vxlan.LinkInfo.InfoData.Port != 4789 ||
		vxlan.Master != spec.Bridge() {
		t.Fatalf("vxlan link = %+v", vxlan)
	}
	for _, peer := range spec.Peers {
		if !fake.fdb[spec.Device()][peer] {
			t.Fatalf("missing flood FDB peer %s: %+v", peer, fake.fdb)
		}
	}
	if got, err := state.Segment(spec.VNI); err != nil || got.ID != spec.ID {
		t.Fatalf("segment status = %+v, %v", got, err)
	}
	// A retry is idempotent and does not create a second device.
	if err := state.EnsureSegment(spec); err != nil {
		t.Fatalf("idempotent ensure segment: %v", err)
	}
	if got := fake.callCount("ip link add"); got != 2 {
		t.Fatalf("link add calls = %d, want 2", got)
	}
	foundNoLearning := false
	for _, call := range fake.calls {
		line := strings.Join(call, " ")
		if strings.Contains(line, "type vxlan") && strings.Contains(line, "nolearning") {
			foundNoLearning = true
		}
	}
	if !foundNoLearning {
		t.Fatalf("VXLAN device was not created with nolearning: %v", fake.calls)
	}
	foundSplitHorizon, foundBridgeNoLearning := false, false
	for _, call := range fake.calls {
		line := strings.Join(call, " ")
		if strings.Contains(line, "bridge link set dev "+spec.Device()+" hairpin off") {
			foundSplitHorizon = true
		}
		if strings.Contains(line, "bridge link set dev "+spec.Device()+" learning off") {
			foundBridgeNoLearning = true
		}
	}
	if !foundSplitHorizon || !foundBridgeNoLearning {
		t.Fatalf("VXLAN bridge port has no split-horizon/no-learning guard: %v", fake.calls)
	}

	// The desired state survives a reload and can be restored.
	reloaded := &HostState{}
	if err := reloaded.Load(state.path[:len(state.path)-len("host.json")]); err != nil {
		t.Fatal(err)
	}
	if len(reloaded.Segments) != 1 || reloaded.Segments[spec.VNI].ID != spec.ID {
		t.Fatalf("reloaded segments = %+v", reloaded.Segments)
	}
	if err := reloaded.Apply(); err != nil {
		t.Fatalf("apply restored segment: %v", err)
	}

	_, release, err := state.AcquireSegment(schema.EnvironmentAttachment{
		ID: spec.ID, VNI: spec.VNI, IP: "10.77.0.2",
	})
	if err != nil {
		t.Fatalf("acquire segment: %v", err)
	}
	if err := state.DeleteSegment(spec.VNI, spec.ID, func(string) error { return nil }); !errors.Is(err, ErrBridgeConflict) {
		t.Fatalf("delete while attaching = %v, want ErrBridgeConflict", err)
	}
	release()
	if err := state.DeleteSegment(spec.VNI, "ct-ffffffffffffffff", func(string) error { return nil }); !errors.Is(err, ErrBridgeConflict) {
		t.Fatalf("delete with stale allocation = %v, want ErrBridgeConflict", err)
	}
	if err := state.DeleteSegment(spec.VNI, spec.ID, func(string) error { return nil }); err != nil {
		t.Fatalf("delete segment: %v", err)
	}
	if _, ok := state.Segments[spec.VNI]; ok {
		t.Fatal("segment allocation still recorded")
	}
	if fake.link(spec.Bridge()) != nil || fake.link(spec.Device()) != nil {
		t.Fatal("segment links were not deleted")
	}
}

func TestHostStateSegmentRejectsForeignAllocation(t *testing.T) {
	spec := validTestSegment()
	t.Run("same VNI under another name", func(t *testing.T) {
		fake := newFakeSegmentNet()
		foreign := &nodeLink{Name: "vx-foreign"}
		foreign.LinkInfo.Kind = "vxlan"
		foreign.LinkInfo.InfoData.ID = spec.VNI
		fake.links[foreign.Name] = foreign
		state := fakeSegmentHost(t, fake)
		if err := state.EnsureSegment(spec); !errors.Is(err, ErrBridgeConflict) {
			t.Fatalf("ensure over foreign VXLAN = %v, want ErrBridgeConflict", err)
		}
		if len(state.Segments) != 0 {
			t.Fatalf("conflicting segment was recorded: %+v", state.Segments)
		}
	})
	t.Run("existing bridge name", func(t *testing.T) {
		fake := newFakeSegmentNet()
		bridge := &nodeLink{Name: spec.Bridge()}
		bridge.LinkInfo.Kind = "bridge"
		fake.links[bridge.Name] = bridge
		state := fakeSegmentHost(t, fake)
		if err := state.EnsureSegment(spec); !errors.Is(err, ErrBridgeConflict) {
			t.Fatalf("ensure over existing bridge = %v, want ErrBridgeConflict", err)
		}
	})
	t.Run("allocation differs over same VNI", func(t *testing.T) {
		fake := newFakeSegmentNet()
		state := fakeSegmentHost(t, fake)
		if err := state.EnsureSegment(spec); err != nil {
			t.Fatal(err)
		}
		changed := spec
		changed.Peers = []string{"192.0.2.3", "192.0.2.2"}
		if err := state.EnsureSegment(changed); !errors.Is(err, ErrBridgeConflict) {
			t.Fatalf("ensure different allocation = %v, want ErrBridgeConflict", err)
		}
	})
	t.Run("missing route to peer", func(t *testing.T) {
		fake := newFakeSegmentNet()
		original := segmentCommand
		segmentCommand = func(name string, args ...string) ([]byte, error) {
			if len(args) >= 3 && name == "ip" && args[0] == "-j" && args[1] == "route" {
				return nil, errors.New("network is unreachable")
			}
			return fake.run(name, args...)
		}
		t.Cleanup(func() { segmentCommand = original })
		state := &HostState{}
		if err := state.Load(t.TempDir()); err != nil {
			t.Fatal(err)
		}
		if err := state.EnsureSegment(spec); err == nil || !strings.Contains(err.Error(), "unreachable") {
			t.Fatalf("ensure without underlay route = %v", err)
		}
	})
}

func TestHostStateSegmentUpdatePeers(t *testing.T) {
	fake := newFakeSegmentNet()
	state := fakeSegmentHost(t, fake)
	spec := validTestSegment()
	if err := state.EnsureSegment(spec); err != nil {
		t.Fatal(err)
	}
	updated := spec
	updated.Peers = []string{"192.0.2.3", "192.0.2.4"}
	if err := state.UpdateSegment(updated); err != nil {
		t.Fatalf("update peers: %v", err)
	}
	if got := state.Segments[spec.VNI]; len(got.Peers) != 2 || got.Peers[0] != "192.0.2.3" || got.Peers[1] != "192.0.2.4" {
		t.Fatalf("updated segment = %+v", got)
	}
	if fake.fdb[spec.Device()]["192.0.2.2"] {
		t.Fatal("removed peer stayed in the FDB")
	}
	if !fake.fdb[spec.Device()]["192.0.2.3"] || !fake.fdb[spec.Device()]["192.0.2.4"] {
		t.Fatalf("new peers missing from FDB: %+v", fake.fdb)
	}
	changed := updated
	changed.ID = "cn-ffffffffffffffff"
	if err := state.UpdateSegment(changed); !errors.Is(err, ErrBridgeConflict) {
		t.Fatalf("update with changed allocation = %v, want ErrBridgeConflict", err)
	}
	// Shrinking to a single node removes the VXLAN tunnel port.
	updated.Peers = nil
	updated.Local = ""
	if err := state.UpdateSegment(updated); err != nil {
		t.Fatalf("shrink to single node: %v", err)
	}
	if fake.link(spec.Device()) != nil {
		t.Fatal("VXLAN device stayed after the network shrank to one node")
	}
}

func TestHostStateSegmentSingleNode(t *testing.T) {
	fake := newFakeSegmentNet()
	old := segmentCommand
	segmentCommand = fake.run
	t.Cleanup(func() { segmentCommand = old })
	state := &HostState{}
	if err := state.Load(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	spec := validTestSegment()
	spec.Peers, spec.Local = nil, ""
	if err := state.EnsureSegment(spec); err != nil {
		t.Fatalf("ensure single-node segment: %v", err)
	}
	if fake.link(spec.Bridge()) == nil || fake.link(spec.Device()) != nil {
		t.Fatalf("single-node segment links: bridge=%v vxlan=%v", fake.link(spec.Bridge()), fake.link(spec.Device()))
	}
}
