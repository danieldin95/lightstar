package network

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"

	"github.com/danieldin95/lightstar/pkg/schema"
)

var (
	segmentCommand    = runNet
	allocationID      = regexp.MustCompile(`^(ct|cn)-[a-f0-9]{16,20}$`)
	ErrSegmentMissing = errors.New("segment not found")
)

func ValidateSegment(spec schema.TopologySegment) error {
	if !schema.ValidEnvironmentVNI(spec.VNI) || !allocationID.MatchString(spec.ID) {
		return errors.New("invalid allocation ID or VNI")
	}
	if _, err := schema.EnvironmentPrefix(spec.Prefix, spec.MTU); err != nil {
		return err
	}
	if len(spec.Peers) == 0 {
		if spec.Local != "" {
			return errors.New("a local segment cannot have a tunnel endpoint")
		}
		return nil
	}
	if !schema.UnderlayIPv4(spec.Local) {
		return errors.New("invalid local VXLAN address")
	}
	seen := map[string]bool{spec.Local: true}
	for _, peer := range spec.Peers {
		if !schema.UnderlayIPv4(peer) || seen[peer] {
			return errors.New("invalid, duplicate or local VXLAN peer")
		}
		seen[peer] = true
	}
	return nil
}

func segmentLinks() (map[string]nodeLink, error) {
	data, err := segmentCommand("ip", "-j", "-d", "address", "show")
	if err != nil {
		return nil, err
	}
	return decodeNodeLinks(data)
}

func checkUnderlay(spec schema.TopologySegment, links map[string]nodeLink) error {
	for _, peer := range spec.Peers {
		data, err := segmentCommand("ip", "-j", "route", "get", peer, "from", spec.Local)
		if err != nil {
			return err
		}
		var routes []struct {
			Dev string `json:"dev"`
		}
		if err := json.Unmarshal(data, &routes); err != nil || len(routes) == 0 {
			return fmt.Errorf("no route from %s to %s", spec.Local, peer)
		}
		dev := links[routes[0].Dev]
		if dev.Name == "lo" || !dev.adminUp() || dev.MTU < spec.MTU+50 {
			return fmt.Errorf("route to %s needs an active underlay with MTU >= %d", peer, spec.MTU+50)
		}
	}
	return nil
}

// Never adopt or remove an unrelated link, even if its name and VNI match.
// The alias is created with the link, including during crash recovery.
func checkSegmentLinks(spec schema.TopologySegment, links map[string]nodeLink, fresh bool) error {
	for name, link := range links {
		info := link.LinkInfo.InfoData
		if link.LinkInfo.Kind == "vxlan" && info.ID == spec.VNI && name != spec.Device() {
			return fmt.Errorf("%w: VNI %d already used by %s", ErrBridgeConflict, spec.VNI, name)
		}
		if name != spec.Bridge() && name != spec.Device() {
			continue
		}
		// Older kernels can ignore alias on link creation. A segment recorded
		// in host.json may therefore have an empty alias; applySegment repairs
		// it explicitly below. Non-empty aliases must still match.
		if fresh || (link.Alias != "" && link.Alias != "polarstar-"+spec.ID) || link.hasAddress() {
			return fmt.Errorf("%w: %s already in use", ErrBridgeConflict, name)
		}
		if name == spec.Bridge() {
			if link.LinkInfo.Kind != "bridge" || link.Master != "" {
				return fmt.Errorf("%w: invalid segment bridge", ErrBridgeConflict)
			}
		} else if len(spec.Peers) == 0 || link.LinkInfo.Kind != "vxlan" || info.ID != spec.VNI ||
			info.Local != spec.Local || info.Port != 4789 || info.Remote != "" || info.Learning ||
			(link.Master != "" && link.Master != spec.Bridge()) {
			return fmt.Errorf("%w: invalid VXLAN device", ErrBridgeConflict)
		}
	}
	return nil
}

// A single learning VXLAN port per VNI avoids both duplicate VNI bindings
// and bridge loops. Zero-MAC entries replicate broadcast and unknown traffic.
func segmentFDB(spec schema.TopologySegment, repair bool) error {
	data, err := segmentCommand("bridge", "-j", "fdb", "show", "dev", spec.Device())
	if err != nil {
		return err
	}
	var entries []struct {
		MAC string `json:"mac"`
		Dst string `json:"dst"`
	}
	if err := json.Unmarshal(data, &entries); err != nil {
		return err
	}
	const flood = "00:00:00:00:00:00"
	present := make(map[string]bool)
	for _, entry := range entries {
		if entry.MAC == flood && entry.Dst != "" {
			if !slices.Contains(spec.Peers, entry.Dst) {
				if !repair {
					return fmt.Errorf("%w: unexpected VXLAN peer %s", ErrBridgeConflict, entry.Dst)
				}
				if _, err := segmentCommand("bridge", "fdb", "del", flood, "dev", spec.Device(),
					"dst", entry.Dst, "self"); err != nil {
					return err
				}
				continue
			}
			present[entry.Dst] = true
		}
	}
	for _, peer := range spec.Peers {
		if present[peer] {
			continue
		}
		if !repair {
			return fmt.Errorf("missing VXLAN peer %s", peer)
		}
		if _, err := segmentCommand("bridge", "fdb", "append", flood, "dev", spec.Device(), "dst", peer, "self", "permanent"); err != nil {
			return err
		}
	}
	return nil
}

func applySegment(spec schema.TopologySegment, fresh bool) error {
	if err := ValidateSegment(spec); err != nil {
		return err
	}
	bridgeChanges.Lock()
	defer bridgeChanges.Unlock()
	links, err := segmentLinks()
	if err != nil {
		return err
	}
	if err := checkSegmentLinks(spec, links, fresh); err != nil {
		return err
	}
	if err := checkUnderlay(spec, links); err != nil {
		return err
	}
	mtu, alias := strconv.Itoa(spec.MTU), "polarstar-"+spec.ID
	br, vx := spec.Bridge(), spec.Device()
	if _, ok := links[br]; !ok {
		if _, err := segmentCommand("ip", "link", "add", "name", br, "type", "bridge"); err != nil {
			return err
		}
	}
	// Set the alias after creation: some older kernels ignore IFLA_IFALIAS in
	// the create request, which would make ownership checks fail on delete.
	if _, err := segmentCommand("ip", "link", "set", "dev", br, "alias", alias); err != nil {
		return err
	}
	if _, err := segmentCommand("ip", "link", "set", "dev", br, "mtu", mtu, "up"); err != nil {
		return err
	}
	if len(spec.Peers) == 0 {
		return nil
	}
	if _, ok := links[vx]; !ok {
		if _, err := segmentCommand("ip", "link", "add", "name", vx, "type", "vxlan",
			"id", strconv.Itoa(spec.VNI), "local", spec.Local, "dstport", "4789", "nolearning"); err != nil {
			return err
		}
	}
	if _, err := segmentCommand("ip", "link", "set", "dev", vx, "alias", alias); err != nil {
		return err
	}
	if _, err := segmentCommand("ip", "link", "set", "dev", vx, "mtu", mtu, "master", br, "up"); err != nil {
		return err
	}
	// Split horizon: a frame received on the VXLAN port is never forwarded
	// back out that same port. There is one VXLAN port per VNI per node, so
	// flooding is head-end replicated to the explicit remote FDB entries and
	// can never bounce between remote peers. Learning is disabled on both the
	// VXLAN device and its bridge port; peers must be configured statically.
	if _, err := segmentCommand("bridge", "link", "set", "dev", vx, "learning", "off"); err != nil {
		return err
	}
	if _, err := segmentCommand("bridge", "link", "set", "dev", vx, "hairpin", "off"); err != nil {
		return err
	}
	return segmentFDB(spec, true)
}

func (s *HostState) EnsureSegment(spec schema.TopologySegment) error {
	if err := ValidateSegment(spec); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old, exists := s.Segments[spec.VNI]
	if exists {
		if old.ID != spec.ID || old.Local != spec.Local || old.MTU != spec.MTU || old.Prefix != spec.Prefix || !slices.Equal(old.Peers, spec.Peers) {
			return fmt.Errorf("%w: segment allocation differs", ErrBridgeConflict)
		}
	} else {
		if _, exists := s.Bridges[spec.Bridge()]; exists {
			return fmt.Errorf("%w: reserved bridge name", ErrBridgeConflict)
		}
		links, err := segmentLinks()
		if err != nil {
			return err
		}
		if err := checkSegmentLinks(spec, links, true); err != nil {
			return err
		}
		// Write intent before touching the kernel, so a retry or restart
		// can finish a partially applied segment.
		if s.Segments == nil {
			s.Segments = make(map[int]schema.TopologySegment)
		}
		spec.Peers = slices.Clone(spec.Peers)
		s.Segments[spec.VNI] = spec
		if err := s.saveLocked(); err != nil {
			delete(s.Segments, spec.VNI)
			return err
		}
	}
	if err := applySegment(spec, !exists); err != nil {
		// The manager must attempt cleanup even on a late link conflict.
		return fmt.Errorf("apply segment: %v", err)
	}
	return nil
}

// UpdateSegment changes the explicit remote peers of an existing segment. The
// allocation identity, local underlay, prefix and MTU are immutable; only the
// peer list may change while the network membership is edited.
func (s *HostState) UpdateSegment(spec schema.TopologySegment) error {
	if err := ValidateSegment(spec); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.Segments[spec.VNI]
	if !ok {
		return ErrSegmentMissing
	}
	if old.ID != spec.ID || old.MTU != spec.MTU || old.Prefix != spec.Prefix ||
		(old.Local != spec.Local && len(old.Peers) > 0 && len(spec.Peers) > 0) {
		return fmt.Errorf("%w: segment allocation differs", ErrBridgeConflict)
	}
	if s.attaching[spec.VNI] > 0 {
		return fmt.Errorf("%w: segment is being attached", ErrBridgeConflict)
	}
	if slices.Equal(old.Peers, spec.Peers) && old.Local == spec.Local {
		return nil
	}
	spec.Peers = slices.Clone(spec.Peers)
	if len(spec.Peers) == 0 {
		// A single-node segment has no VXLAN device. Remove the tunnel port
		// when the network shrinks back to one node.
		bridgeChanges.Lock()
		links, err := segmentLinks()
		if err == nil {
			if link, exists := links[spec.Device()]; exists && link.LinkInfo.Kind == "vxlan" {
				if _, err := segmentCommand("ip", "link", "delete", "dev", spec.Device(), "type", "vxlan"); err != nil {
					bridgeChanges.Unlock()
					return err
				}
			}
		}
		bridgeChanges.Unlock()
	}
	s.Segments[spec.VNI] = spec
	if err := s.saveLocked(); err != nil {
		s.Segments[spec.VNI] = old
		return err
	}
	if err := applySegment(spec, false); err != nil {
		return fmt.Errorf("apply segment update: %v", err)
	}
	return nil
}

func (s *HostState) segmentLocked(vni int) (schema.TopologySegment, error) {
	spec, ok := s.Segments[vni]
	if !ok {
		return spec, ErrSegmentMissing
	}
	links, err := segmentLinks()
	if err != nil {
		return spec, err
	}
	if err := checkSegmentLinks(spec, links, false); err != nil {
		return spec, err
	}
	br, vx := links[spec.Bridge()], links[spec.Device()]
	if !br.adminUp() || br.MTU != spec.MTU {
		return spec, errors.New("segment bridge is not ready")
	}
	if len(spec.Peers) > 0 {
		if !vx.adminUp() || vx.MTU != spec.MTU || vx.Master != spec.Bridge() {
			return spec, errors.New("VXLAN port is not ready")
		}
		return spec, segmentFDB(spec, false)
	}
	return spec, nil
}

func (s *HostState) Segment(vni int) (schema.TopologySegment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.segmentLocked(vni)
}

// Hold the allocation across guest creation, including slow preflight work.
// A manager timeout must not race a late guest onto a reused bridge.
func (s *HostState) AcquireSegment(a schema.EnvironmentAttachment) (schema.TopologySegment, func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	spec, err := s.segmentLocked(a.VNI)
	if err != nil {
		return spec, nil, err
	}
	p, err := schema.EnvironmentPrefix(spec.Prefix, spec.MTU)
	ip, parseErr := netip.ParseAddr(a.IP)
	if spec.ID != a.ID || err != nil || parseErr != nil || !p.Contains(ip) || !p.Contains(ip.Next()) ||
		ip == p.Addr() || ip == p.Addr().Next() {
		return spec, nil, errors.New("invalid environment attachment")
	}
	if s.attaching == nil {
		s.attaching = make(map[int]int)
	}
	s.attaching[spec.VNI]++
	return spec, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.attaching[spec.VNI]--
	}, nil
}

func (s *HostState) DeleteSegment(vni int, id string, check func(string) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	spec, ok := s.Segments[vni]
	if !ok {
		return nil
	}
	if spec.ID != id || s.attaching[vni] > 0 {
		return fmt.Errorf("%w: segment allocation differs or is busy", ErrBridgeConflict)
	}
	bridgeChanges.Lock()
	defer bridgeChanges.Unlock()
	links, err := segmentLinks()
	if err != nil {
		return err
	}
	if err := checkSegmentLinks(spec, links, false); err != nil {
		return err
	}
	for name, link := range links {
		if link.Master == spec.Bridge() && name != spec.Device() {
			return fmt.Errorf("%w: segment still has port %s", ErrBridgeConflict, name)
		}
	}
	if _, present := links[spec.Bridge()]; present {
		if err := check(spec.Bridge()); err != nil {
			return err
		}
	}
	for _, name := range []string{spec.Device(), spec.Bridge()} {
		if link, ok := links[name]; ok {
			if _, err := segmentCommand("ip", "link", "delete", "dev", name, "type", link.LinkInfo.Kind); err != nil {
				return err
			}
		}
	}
	delete(s.Segments, vni)
	if err := s.saveLocked(); err != nil {
		s.Segments[vni] = spec
		return err
	}
	return nil
}
