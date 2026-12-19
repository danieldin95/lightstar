package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

// One shared private subnet per environment. Endpoint selection is exclusively
// from the administrator's node registry, never from an env:rw request.
func prepareEnvironmentNetwork(req schema.ClusterEnvironmentCreate, members []schema.ClusterEnvironmentMember) ([]schema.EnvironmentNetwork, error) {
	if len(req.Links) > 0 || len(req.Networks) > 1 {
		return nil, errors.New("only one shared network without explicit links is supported")
	}
	if len(req.Networks) == 0 {
		for _, m := range members {
			if len(m.Networks) != 0 {
				return nil, errors.New("instance references an undeclared network")
			}
		}
		return nil, nil
	}
	n := req.Networks[0]
	n.Segments = nil
	if n.Name == "" {
		n.Name = "lab"
	}
	if n.Provider == "" {
		n.Provider = "vxlan-mesh"
	}
	if n.MTU == 0 {
		n.MTU = 1450
	}
	if n.Prefix == "" {
		n.Prefix = "10.77.0.0/24"
	}
	if !service.ValidCatalogName(n.Name) || n.Provider != "vxlan-mesh" || n.DHCP {
		return nil, errors.New("expected a named vxlan-mesh network with DHCP disabled")
	}
	if n.VNI != 0 && !schema.ValidEnvironmentVNI(n.VNI) {
		return nil, fmt.Errorf("VNI must be in %d–%d or 0 for automatic allocation", schema.MinEnvironmentVNI, schema.MaxEnvironmentVNI)
	}
	prefix, err := schema.EnvironmentPrefix(n.Prefix, n.MTU)
	if err != nil {
		return nil, err
	}
	// Reserve the network, first host (gateway) and broadcast.
	addr := prefix.Addr().Next()
	seen := make(map[string]bool)
	for i := range members {
		m := &members[i]
		if len(m.Networks) > 1 || (len(m.Networks) == 1 && m.Networks[0] != n.Name) {
			return nil, fmt.Errorf("instance %q references an unknown network", m.Name)
		}
		addr = addr.Next()
		if !prefix.Contains(addr.Next()) {
			return nil, fmt.Errorf("not enough instance IPs in %s", prefix)
		}
		m.IP = addr.String()
		m.Networks = []string{n.Name}
		if !seen[m.Node] {
			seen[m.Node] = true
			n.Segments = append(n.Segments, schema.EnvironmentSegment{Node: m.Node, State: "pending"})
		}
	}
	if len(n.Segments) > 1 {
		endpoints := make(map[string]bool)
		for i := range n.Segments {
			seg := &n.Segments[i]
			node, ok := service.SERVICE.Cluster.Get(seg.Node)
			if !ok {
				return nil, fmt.Errorf("node %q is no longer registered", seg.Node)
			}
			local, err := clusterNodeVXLANAddress(node)
			if err != nil {
				return nil, err
			}
			if endpoints[local] {
				return nil, fmt.Errorf("node %q reuses VXLAN underlay %s", seg.Node, local)
			}
			seg.Local = local
			endpoints[local] = true
		}
	}
	return []schema.EnvironmentNetwork{n}, nil
}

const segmentsPath = "/api/v1/node/topology/segments"

func nodeSegment(record schema.ClusterEnvironmentRecord, index int) schema.TopologySegment {
	n := record.Networks[0]
	s := schema.TopologySegment{ID: record.TaskID, VNI: n.VNI, Prefix: n.Prefix, MTU: n.MTU, Local: n.Segments[index].Local}
	for i, peer := range n.Segments {
		if i != index {
			s.Peers = append(s.Peers, peer.Local)
		}
	}
	return s
}

func setSegmentState(name string, index int, state, message string) error {
	return clusterEnvironmentStore().Update(name, func(rec *schema.ClusterEnvironmentRecord) {
		s := &rec.Networks[0].Segments[index]
		s.State, s.Error = state, message
	})
}

func ensureEnvironmentSegments(record schema.ClusterEnvironmentRecord) error {
	for i, seg := range record.Networks[0].Segments {
		node, _, _, err := validateClusterEnvironmentNode(seg.Node)
		if err != nil {
			return err
		}
		if err := setSegmentState(record.Name, i, "creating", ""); err != nil {
			return err
		}
		spec := nodeSegment(record, i)
		var result schema.TopologySegment
		err = nodeRequestJSONContext(context.Background(), node, http.MethodPost, segmentsPath, spec, &result, time.Minute)
		if err == nil && (result.ID != spec.ID || result.VNI != spec.VNI) {
			err = errors.New("segment acknowledgement does not match allocation")
		}
		if err != nil {
			state := "unknown"
			if status := asProbeError(err).status; status >= 400 && status < 500 {
				state = "failed" // rejected before any changes
			}
			_ = setSegmentState(record.Name, i, state, err.Error())
			return fmt.Errorf("segment on %s: %w", seg.Node, err)
		}
		if err := setSegmentState(record.Name, i, "ready", ""); err != nil {
			return err
		}
	}
	return nil
}

func removeEnvironmentSegments(record schema.ClusterEnvironmentRecord) error {
	if len(record.Networks) == 0 {
		return nil
	}
	var failures []error
	n := record.Networks[0]
	for i, seg := range n.Segments {
		switch seg.State {
		case "pending", "failed", "deleted":
			continue
		}
		node, ok := service.SERVICE.Cluster.Get(seg.Node)
		var err error
		if !ok {
			err = errEnvironmentNodeMissing
		} else {
			path := fmt.Sprintf("%s/%d?id=%s", segmentsPath, n.VNI, url.QueryEscape(record.TaskID))
			err = nodeRequestJSONContext(context.Background(), node, http.MethodDelete, path, nil, nil, time.Minute)
		}
		if err != nil {
			_ = setSegmentState(record.Name, i, "unknown", err.Error())
			failures = append(failures, fmt.Errorf("remove segment on %s: %w", seg.Node, err))
		} else if err = setSegmentState(record.Name, i, "deleted", ""); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
