package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
)

func TestNodeTopologyValidationAndScope(t *testing.T) {
	password := v1Fixture(t)
	router := federationRouter()
	networksR := nodeScopeToken(t, password, "networks-r", "node:networks:r")
	networksRW := nodeScopeToken(t, password, "networks-rw", "node:networks:rw")
	instancesRW := nodeScopeToken(t, password, "instances-rw", "node:instances:rw")

	call := func(method, target, token, body string) *httptest.ResponseRecorder {
		return serveAPI(router, nodeAutomationRequest(method, target, token, body))
	}

	// The segment endpoint accepts a node service token only. An interactive
	// administrator session cannot call it, and an unrelated node scope is
	// rejected before any payload validation.
	w := call("GET", "http://lightstar/api/v1/node/topology/segments/10000", "", "")
	requireNodeError(t, w, http.StatusUnauthorized, "unauthorized")
	w = serveAPI(router, basicRequest("GET", "http://lightstar/api/v1/node/topology/segments/10000", "admin", password, ""))
	requireNodeError(t, w, http.StatusForbidden, "forbidden")
	w = call("GET", "http://lightstar/api/v1/node/topology/segments/10000", instancesRW, "")
	requireNodeError(t, w, http.StatusForbidden, "forbidden")
	w = call("POST", "http://lightstar/api/v1/node/topology/segments", instancesRW, `{}`)
	requireNodeError(t, w, http.StatusForbidden, "forbidden")

	// Malformed JSON, invalid allocations and missing delete IDs are rejected
	// without touching kernel networking.
	w = call("POST", "http://lightstar/api/v1/node/topology/segments", networksRW, `{`)
	requireNodeError(t, w, http.StatusBadRequest, "invalid_body")
	w = call("POST", "http://lightstar/api/v1/node/topology/segments", networksRW,
		`{"id":"ct-short","vni":10000,"prefix":"10.77.0.0/24","mtu":1450}`)
	requireNodeError(t, w, http.StatusUnprocessableEntity, "invalid_topology")
	w = call("POST", "http://lightstar/api/v1/node/topology/segments", networksRW,
		`{"id":"ct-0123456789abcdef","vni":10000,"prefix":"10.77.0.1/24","mtu":1450}`)
	requireNodeError(t, w, http.StatusUnprocessableEntity, "invalid_topology")
	w = call("POST", "http://lightstar/api/v1/node/topology/segments", networksRW,
		`{"id":"ct-0123456789abcdef","vni":10000,"prefix":"10.77.0.0/24","mtu":1450,"local":"192.0.2.1","peers":["192.0.2.1"]}`)
	requireNodeError(t, w, http.StatusUnprocessableEntity, "invalid_topology")

	// Read scope can query but cannot delete; the VNI must be in range.
	w = call("GET", "http://lightstar/api/v1/node/topology/segments/999", networksR, "")
	requireNodeError(t, w, http.StatusUnprocessableEntity, "invalid_topology")
	w = call("DELETE", "http://lightstar/api/v1/node/topology/segments/10000", networksR, "")
	requireNodeError(t, w, http.StatusForbidden, "forbidden")
	w = call("DELETE", "http://lightstar/api/v1/node/topology/segments/10000", networksRW, "")
	requireNodeError(t, w, http.StatusBadRequest, "invalid_topology")

	// The attachment in a federated environment create requires network write
	// scope in addition to instance write scope.
	w = call("POST", nodeAutomationBase, instancesRW,
		`{"name":"lab","attachment":{"id":"ct-0123456789abcdef","vni":10000,"ip":"10.77.0.2"}}`)
	requireNodeError(t, w, http.StatusForbidden, "forbidden")
}

func TestAttachEnvironmentNetwork(t *testing.T) {
	conf := &schema.Instance{}
	spec := schema.TopologySegment{
		ID: "ct-0123456789abcdef", VNI: 10000, Prefix: "10.77.0.0/24", MTU: 1450,
		Local: "192.0.2.1", Peers: []string{"192.0.2.2"},
	}
	if err := attachEnvironmentNetwork(conf, spec, "10.77.0.2"); err != nil {
		t.Fatalf("attach environment network: %v", err)
	}
	if len(conf.Interfaces) != 2 {
		t.Fatalf("interfaces = %+v, want management and overlay NICs", conf.Interfaces)
	}
	if conf.Interfaces[0].Source != "virbr0" || conf.Interfaces[0].Address == "" {
		t.Fatalf("management interface = %+v", conf.Interfaces[0])
	}
	if conf.Interfaces[1].Source != "vr-10000" || conf.Interfaces[1].Address == "" ||
		conf.Interfaces[1].Address == conf.Interfaces[0].Address {
		t.Fatalf("overlay interface = %+v", conf.Interfaces[1])
	}
	networkConfig := string(conf.CloudInit.NetworkConfig)
	for _, want := range []string{conf.Interfaces[0].Address, conf.Interfaces[1].Address, "10.77.0.2/24", "mtu: 1450"} {
		if !strings.Contains(networkConfig, want) {
			t.Fatalf("network-config missing %q:\n%s", want, networkConfig)
		}
	}

	// A template that already selects the VXLAN bridge keeps its NIC (no
	// duplicate overlay) and only gains the management NIC.
	selected := &schema.Instance{Interfaces: []schema.Interface{
		{Source: spec.Bridge(), Model: "virtio"},
		{Source: "br0", Model: "virtio"},
	}}
	if err := attachEnvironmentNetwork(selected, spec, "10.77.0.3"); err != nil {
		t.Fatalf("attach template-selected bridge: %v", err)
	}
	if len(selected.Interfaces) != 2 || selected.Interfaces[0].Source != "br0" ||
		selected.Interfaces[1].Source != spec.Bridge() {
		t.Fatalf("template-selected interfaces = %+v", selected.Interfaces)
	}
	if !strings.Contains(string(selected.CloudInit.NetworkConfig), "10.77.0.3/24") {
		t.Fatalf("template-selected network-config missing address: %s", selected.CloudInit.NetworkConfig)
	}

	duplicate := &schema.Instance{Interfaces: []schema.Interface{
		{Source: spec.Bridge()}, {Source: spec.Bridge()},
	}}
	if err := attachEnvironmentNetwork(duplicate, spec, "10.77.0.4"); err == nil {
		t.Fatal("duplicate segment bridge interfaces were accepted")
	}
}
