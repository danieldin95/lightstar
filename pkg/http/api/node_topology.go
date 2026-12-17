package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"strconv"

	"github.com/danieldin95/lightstar/pkg/cloudinit"
	"github.com/danieldin95/lightstar/pkg/network"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

func topologyError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, network.ErrSegmentMissing):
		ErrorJson(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, network.ErrBridgeConflict):
		ErrorJson(w, http.StatusConflict, "segment_conflict", err.Error())
	default:
		ErrorJson(w, http.StatusInternalServerError, "segment_failed", err.Error())
	}
}

func (Node) TopologySegment(w http.ResponseWriter, r *http.Request) {
	scope := service.ScopeNodeNetworksRW
	if r.Method == http.MethodGet {
		scope = service.ScopeNodeNetworksR
	}
	if !nodeScopeAllowed(w, r, scope) {
		return
	}
	if user, _ := GetUser(r); user.Token == "" {
		ErrorJson(w, http.StatusForbidden, "forbidden", "a node service token is required")
		return
	}
	if r.Method == http.MethodPost {
		var spec schema.TopologySegment
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&spec); err != nil {
			ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
			return
		}
		if err := network.ValidateSegment(spec); err != nil {
			ErrorJson(w, http.StatusUnprocessableEntity, "invalid_topology", err.Error())
			return
		}
		if err := network.HOST.EnsureSegment(spec); err != nil {
			topologyError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, spec)
		return
	}
	raw, _ := GetArg(r, "vni")
	vni, err := strconv.Atoi(raw)
	if err != nil || !schema.ValidEnvironmentVNI(vni) {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_topology", "invalid segment VNI")
		return
	}
	if r.Method == http.MethodPut {
		var spec schema.TopologySegment
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&spec); err != nil {
			ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
			return
		}
		if spec.VNI != vni {
			ErrorJson(w, http.StatusUnprocessableEntity, "invalid_topology", "segment VNI does not match the path")
			return
		}
		if err := network.ValidateSegment(spec); err != nil {
			ErrorJson(w, http.StatusUnprocessableEntity, "invalid_topology", err.Error())
			return
		}
		if err := network.HOST.UpdateSegment(spec); err != nil {
			topologyError(w, err)
			return
		}
		ResponseJson(w, spec)
		return
	}
	if r.Method == http.MethodDelete {
		id := r.URL.Query().Get("id")
		if id == "" {
			ErrorJson(w, http.StatusBadRequest, "invalid_topology", "allocation ID required")
			return
		}
		if err := network.HOST.DeleteSegment(vni, id, ensureUnusedBridge); err != nil {
			topologyError(w, err)
			return
		}
		ResponseJson(w, map[string]string{"message": "deleted"})
		return
	}
	spec, err := network.HOST.Segment(vni)
	if err != nil {
		topologyError(w, err)
		return
	}
	ResponseJson(w, spec)
}

// Keep the management interface first and on DHCP for SSH and bootstrap.
// The isolated NIC carrying the static IP is the template-selected interface
// when one already names this bridge; otherwise it is appended. Match both
// NICs by the MACs passed to libvirt, independent of guest-side enumeration.
func attachEnvironmentNetwork(conf *schema.Instance, spec schema.TopologySegment, ip string) error {
	prefix, err := netip.ParsePrefix(spec.Prefix)
	if err != nil {
		return err
	}
	overlayIndex := -1
	for i := range conf.Interfaces {
		if conf.Interfaces[i].Source == spec.Bridge() {
			if overlayIndex >= 0 {
				return errors.New("template includes the environment bridge more than once")
			}
			overlayIndex = i
		}
	}
	overlay := schema.Interface{Source: spec.Bridge(), Model: "virtio"}
	if overlayIndex >= 0 {
		overlay = conf.Interfaces[overlayIndex]
		conf.Interfaces = append(conf.Interfaces[:overlayIndex], conf.Interfaces[overlayIndex+1:]...)
	}
	if len(conf.Interfaces) == 0 {
		conf.Interfaces = []schema.Interface{{Source: "virbr0", Model: "virtio"}}
	}
	for i := range conf.Interfaces {
		conf.Interfaces[i].Address = ""
	}
	mgmt, lab := randomMAC(), randomMAC()
	for lab == mgmt {
		lab = randomMAC()
	}
	conf.Interfaces[0].Address = mgmt
	if overlay.Model == "" {
		overlay.Model = "virtio"
	}
	overlay.Address = lab
	conf.Interfaces = append(conf.Interfaces, overlay)
	if conf.CloudInit == nil {
		conf.CloudInit = &schema.CloudInit{}
	}
	conf.CloudInit.NetworkConfig, err = cloudinit.EnvironmentNetwork(mgmt, lab, fmt.Sprintf("%s/%d", ip, prefix.Bits()), spec.MTU)
	return err
}
