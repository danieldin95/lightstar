package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/network"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

type vxlanCallLog struct {
	mu     sync.Mutex
	events []string
}

func (l *vxlanCallLog) add(event string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, event)
}

func (l *vxlanCallLog) snapshot() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.events...)
}

// vxlanTestNode is a fake node that implements the segment, automations and
// cleanup surfaces the manager calls while creating a cross-node environment.
type vxlanTestNode struct {
	mu             sync.Mutex
	name           string
	log            *vxlanCallLog
	envs           map[string]schema.Environment
	segments       map[int]schema.TopologySegment
	attachments    map[string]schema.EnvironmentAttachment
	templates      map[string]schema.Template
	failSegment    bool
	failSegmentDel bool
	failCreate     string
}

func newVXLANTestNode(t *testing.T, name string, log *vxlanCallLog) (*vxlanTestNode, *httptest.Server) {
	t.Helper()
	node := &vxlanTestNode{
		name: name, log: log,
		envs: make(map[string]schema.Environment), segments: make(map[int]schema.TopologySegment),
		attachments: make(map[string]schema.EnvironmentAttachment), templates: make(map[string]schema.Template),
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		node.log.add(node.name + " " + r.Method + " " + r.URL.RequestURI())
		node.serve(t, w, r)
	}))
	t.Cleanup(server.Close)
	return node, server
}

func (n *vxlanTestNode) serve(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	n.mu.Lock()
	defer n.mu.Unlock()
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/node/templates":
		items := make([]schema.Template, 0, len(n.templates))
		for _, template := range n.templates {
			items = append(items, template)
		}
		writeTestJSON(t, w, schema.ListTemplate{Items: items, Total: len(items)})
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/node/networks":
		writeTestJSON(t, w, schema.ListNetwork{})
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/node/topology/segments":
		var spec schema.TopologySegment
		if err := json.NewDecoder(r.Body).Decode(&spec); err != nil {
			ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
			return
		}
		if err := network.ValidateSegment(spec); err != nil {
			ErrorJson(w, http.StatusUnprocessableEntity, "invalid_topology", err.Error())
			return
		}
		if n.failSegment {
			ErrorJson(w, http.StatusInternalServerError, "segment_failed", "injected segment failure")
			return
		}
		n.segments[spec.VNI] = spec
		writeTestJSON(t, w, spec)
	case strings.HasPrefix(r.URL.Path, "/api/v1/node/topology/segments/"):
		vni, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/api/v1/node/topology/segments/"))
		if err != nil {
			ErrorJson(w, http.StatusUnprocessableEntity, "invalid_topology", "invalid VNI")
			return
		}
		if r.Method == http.MethodGet {
			spec, ok := n.segments[vni]
			if !ok {
				ErrorJson(w, http.StatusNotFound, "not_found", "segment not found")
				return
			}
			writeTestJSON(t, w, spec)
			return
		}
		if r.Method == http.MethodPut {
			var spec schema.TopologySegment
			if err := json.NewDecoder(r.Body).Decode(&spec); err != nil {
				ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
				return
			}
			old, ok := n.segments[vni]
			if !ok {
				ErrorJson(w, http.StatusNotFound, "not_found", "segment not found")
				return
			}
			if spec.ID != old.ID || spec.VNI != old.VNI {
				ErrorJson(w, http.StatusConflict, "segment_conflict", "allocation differs")
				return
			}
			n.segments[vni] = spec
			writeTestJSON(t, w, spec)
			return
		}
		if n.failSegmentDel {
			ErrorJson(w, http.StatusInternalServerError, "segment_failed", "injected delete failure")
			return
		}
		id := r.URL.Query().Get("id")
		if spec, ok := n.segments[vni]; ok && spec.ID != id {
			ErrorJson(w, http.StatusConflict, "segment_conflict", "allocation differs")
			return
		}
		delete(n.segments, vni)
		writeTestJSON(t, w, map[string]string{"message": "deleted"})
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/node/automation/environments":
		var req schema.NodeEnvironmentCreate
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
			return
		}
		if n.failCreate != "" && n.failCreate == req.Name {
			ErrorJson(w, http.StatusUnprocessableEntity, "invalid_template", "injected create failure")
			return
		}
		env := req.Environment
		if req.Attachment != nil {
			env.SegmentID = req.Attachment.ID
			n.attachments[env.Name] = *req.Attachment
		}
		env.Instance = "uuid-" + env.Name
		env.InstanceName = env.Name
		env.Owner = req.Owner
		env.CreatedAt = time.Now().Format(time.RFC3339)
		n.envs[env.Name] = env
		writeTestJSON(t, w, map[string]interface{}{
			"environment": env,
			"ssh":         map[string]string{"name": env.Name, "uuid": env.Instance},
		})
	case strings.HasPrefix(r.URL.Path, "/api/v1/node/automation/environments/"):
		name := strings.TrimPrefix(r.URL.Path, "/api/v1/node/automation/environments/")
		if r.Method == http.MethodGet {
			env, ok := n.envs[name]
			if !ok {
				ErrorJson(w, http.StatusNotFound, "not_found", "environment not found")
				return
			}
			writeTestJSON(t, w, map[string]interface{}{"environment": env})
			return
		}
		env, ok := n.envs[name]
		if !ok {
			ErrorJson(w, http.StatusNotFound, "not_found", "environment not found")
			return
		}
		if id := r.URL.Query().Get("segmentId"); id != "" && id != env.SegmentID {
			ErrorJson(w, http.StatusConflict, "segment_conflict", "member allocation has changed")
			return
		}
		delete(n.envs, name)
		writeTestJSON(t, w, map[string]string{"message": "deleted"})
	default:
		http.NotFound(w, r)
	}
}

func (n *vxlanTestNode) segment(vni int) (schema.TopologySegment, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	spec, ok := n.segments[vni]
	return spec, ok
}

func (n *vxlanTestNode) environment(name string) (schema.Environment, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	env, ok := n.envs[name]
	return env, ok
}

func (n *vxlanTestNode) attachment(name string) (schema.EnvironmentAttachment, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	a, ok := n.attachments[name]
	return a, ok
}

func (n *vxlanTestNode) counts() (envs, segments int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.envs), len(n.segments)
}

func (n *vxlanTestNode) setTemplate(template schema.Template) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.templates[template.Name] = template
}

func (n *vxlanTestNode) clearTemplates() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.templates = make(map[string]schema.Template)
}

func (n *vxlanTestNode) setFailure(segment, segmentDel bool, create string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.failSegment, n.failSegmentDel, n.failCreate = segment, segmentDel, create
}

func vxlanManagerFixture(t *testing.T) (*service.ClusterEnvironments, *vxlanTestNode, *vxlanTestNode, *httptest.Server, *httptest.Server, *vxlanCallLog, string) {
	t.Helper()
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	oldStore := service.SERVICE.ClusterEnvs
	t.Cleanup(func() { service.SERVICE.ClusterEnvs = oldStore })
	store := &service.ClusterEnvironments{}
	if err := store.Load(filepath.Join(t.TempDir(), "environments.json")); err != nil {
		t.Fatal(err)
	}
	service.SERVICE.ClusterEnvs = store
	log := &vxlanCallLog{}
	nodeA, serverA := newVXLANTestNode(t, "node-a", log)
	nodeB, serverB := newVXLANTestNode(t, "node-b", log)
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-a", URL: serverA.URL, Token: "tok",
		Labels: map[string]string{"vxlan-ip": "192.0.2.1"},
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-b", URL: serverB.URL, Token: "tok",
		Labels: map[string]string{"vxlan-ip": "192.0.2.2"},
		Status: schema.NodeStatus{State: schema.NodeStateReady},
	})
	return store, nodeA, nodeB, serverA, serverB, log, password
}

func waitClusterEnvironment(t *testing.T, store *service.ClusterEnvironments, name string, ready func(schema.ClusterEnvironmentRecord) bool) schema.ClusterEnvironmentRecord {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		record, ok := store.Get(name)
		if ok && ready(record) {
			return record
		}
		if time.Now().After(deadline) {
			t.Fatalf("environment %s did not reach expected state: %+v", name, record)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestPrepareEnvironmentNetwork(t *testing.T) {
	cluster := clusterApiFixture(t)
	injectNode(t, cluster, schema.ClusterNode{Name: "node-a", Labels: map[string]string{"vxlan-ip": "192.0.2.1"}})
	injectNode(t, cluster, schema.ClusterNode{Name: "node-b", Labels: map[string]string{"vxlan-ip": "192.0.2.2"}})

	req := schema.ClusterEnvironmentCreate{Networks: []schema.EnvironmentNetwork{{Prefix: "10.88.0.0/24"}}}
	members := []schema.ClusterEnvironmentMember{
		{Name: "client", Node: "node-a"}, {Name: "server", Node: "node-b"},
	}
	networks, err := prepareEnvironmentNetwork(req, members)
	if err != nil {
		t.Fatalf("prepare network: %v", err)
	}
	if len(networks) != 1 {
		t.Fatalf("networks = %+v", networks)
	}
	network := networks[0]
	if network.Name != "lab" || network.Provider != "vxlan-mesh" || network.Prefix != "10.88.0.0/24" ||
		network.MTU != 1450 || network.VNI != 0 || network.DHCP {
		t.Fatalf("defaulted network = %+v", network)
	}
	if len(network.Segments) != 2 || network.Segments[0].Node != "node-a" || network.Segments[1].Node != "node-b" {
		t.Fatalf("segments = %+v", network.Segments)
	}
	if network.Segments[0].Local != "192.0.2.1" || network.Segments[1].Local != "192.0.2.2" {
		t.Fatalf("segment underlay addresses = %+v", network.Segments)
	}
	if members[0].IP != "10.88.0.2" || members[1].IP != "10.88.0.3" {
		t.Fatalf("member IPs = %q, %q", members[0].IP, members[1].IP)
	}
	if members[0].Networks[0] != "lab" || members[1].Networks[0] != "lab" {
		t.Fatalf("member networks = %+v", members)
	}

	// Members on one node produce a single segment without a tunnel endpoint.
	single := []schema.ClusterEnvironmentMember{{Name: "a", Node: "node-a"}, {Name: "b", Node: "node-a"}}
	singleNetworks, err := prepareEnvironmentNetwork(req, single)
	if err != nil {
		t.Fatalf("prepare single-node network: %v", err)
	}
	if len(singleNetworks[0].Segments) != 1 || singleNetworks[0].Segments[0].Local != "" {
		t.Fatalf("single-node segments = %+v", singleNetworks[0].Segments)
	}

	cases := []struct {
		name    string
		req     schema.ClusterEnvironmentCreate
		members []schema.ClusterEnvironmentMember
	}{
		{"links", schema.ClusterEnvironmentCreate{Networks: req.Networks, Links: []interface{}{map[string]string{"from": "a"}}}, []schema.ClusterEnvironmentMember{{Node: "node-a"}}},
		{"multiple networks", schema.ClusterEnvironmentCreate{Networks: []schema.EnvironmentNetwork{{Name: "a"}, {Name: "b"}}}, []schema.ClusterEnvironmentMember{{Node: "node-a"}}},
		{"unknown provider", schema.ClusterEnvironmentCreate{Networks: []schema.EnvironmentNetwork{{Provider: "openlan"}}}, []schema.ClusterEnvironmentMember{{Node: "node-a"}}},
		{"dhcp", schema.ClusterEnvironmentCreate{Networks: []schema.EnvironmentNetwork{{DHCP: true}}}, []schema.ClusterEnvironmentMember{{Node: "node-a"}}},
		{"bad network name", schema.ClusterEnvironmentCreate{Networks: []schema.EnvironmentNetwork{{Name: "../lab"}}}, []schema.ClusterEnvironmentMember{{Node: "node-a"}}},
		{"bad VNI", schema.ClusterEnvironmentCreate{Networks: []schema.EnvironmentNetwork{{VNI: 999}}}, []schema.ClusterEnvironmentMember{{Node: "node-a"}}},
		{"bad prefix", schema.ClusterEnvironmentCreate{Networks: []schema.EnvironmentNetwork{{Prefix: "10.88.0.1/24"}}}, []schema.ClusterEnvironmentMember{{Node: "node-a"}}},
		{"bad MTU", schema.ClusterEnvironmentCreate{Networks: []schema.EnvironmentNetwork{{MTU: 100}}}, []schema.ClusterEnvironmentMember{{Node: "node-a"}}},
		{"member unknown network", schema.ClusterEnvironmentCreate{Networks: req.Networks}, []schema.ClusterEnvironmentMember{{Node: "node-a", Networks: []string{"other"}}}},
		{"member references undeclared network", schema.ClusterEnvironmentCreate{}, []schema.ClusterEnvironmentMember{{Node: "node-a", Networks: []string{"lab"}}}},
		{"unknown node", req, []schema.ClusterEnvironmentMember{{Node: "node-a"}, {Node: "missing"}}},
		{"too many members", schema.ClusterEnvironmentCreate{Networks: []schema.EnvironmentNetwork{{Prefix: "10.88.0.0/29"}}},
			[]schema.ClusterEnvironmentMember{{Node: "node-a"}, {Node: "node-a"}, {Node: "node-a"}, {Node: "node-a"}, {Node: "node-a"}, {Node: "node-a"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := prepareEnvironmentNetwork(tc.req, tc.members); err == nil {
				t.Fatal("invalid topology accepted")
			}
		})
	}

	t.Run("duplicate underlay", func(t *testing.T) {
		cluster := clusterApiFixture(t)
		injectNode(t, cluster, schema.ClusterNode{Name: "node-a", Labels: map[string]string{"vxlan-ip": "192.0.2.1"}})
		injectNode(t, cluster, schema.ClusterNode{Name: "node-b", Labels: map[string]string{"vxlan-ip": "192.0.2.1"}})
		members := []schema.ClusterEnvironmentMember{{Node: "node-a"}, {Node: "node-b"}}
		if _, err := prepareEnvironmentNetwork(req, members); err == nil {
			t.Fatal("duplicate underlay accepted")
		}
	})
}

func TestClusterEnvironmentVXLANLifecycle(t *testing.T) {
	store, nodeA, nodeB, _, _, log, password := vxlanManagerFixture(t)
	router := federationRouter()
	call := func(method, target, body string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest(method, "http://lightstar"+target, "admin", password, body))
	}
	body := `{"name":"mesh","project":{"url":"git@example.com:acme/app.git"},"template":"ubuntu",
		"members":[{"name":"client","node":"node-a"},{"name":"server","node":"node-b"}],
		"networks":[{"name":"lab","provider":"vxlan-mesh","prefix":"10.88.0.0/24"}]}`
	w := call(http.MethodPost, "/api/v1/cluster/environments", body)
	if w.Code != http.StatusAccepted {
		t.Fatalf("create = %d %s", w.Code, w.Body.String())
	}
	var accepted struct {
		TaskID string `json:"taskId"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &accepted); err != nil {
		t.Fatal(err)
	}
	record := waitClusterEnvironment(t, store, "mesh", func(record schema.ClusterEnvironmentRecord) bool {
		return record.State == "ready"
	})
	if len(record.Networks) != 1 || record.Networks[0].VNI != schema.MinEnvironmentVNI ||
		record.Networks[0].Prefix != "10.88.0.0/24" || record.Networks[0].MTU != 1450 {
		t.Fatalf("record network = %+v", record.Networks)
	}
	if len(record.Members) != 2 || record.Members[0].IP != "10.88.0.2" ||
		record.Members[1].IP != "10.88.0.3" || record.Members[0].State != "ready" ||
		record.Members[1].State != "ready" {
		t.Fatalf("record members = %+v", record.Members)
	}
	for index, seg := range record.Networks[0].Segments {
		if seg.State != "ready" {
			t.Fatalf("segment[%d] = %+v", index, seg)
		}
	}
	specA, ok := nodeA.segment(schema.MinEnvironmentVNI)
	if !ok || specA.ID != accepted.TaskID || specA.Local != "192.0.2.1" ||
		len(specA.Peers) != 1 || specA.Peers[0] != "192.0.2.2" || specA.Prefix != "10.88.0.0/24" {
		t.Fatalf("node-a segment = %+v (found %v)", specA, ok)
	}
	specB, ok := nodeB.segment(schema.MinEnvironmentVNI)
	if !ok || specB.ID != accepted.TaskID || specB.Local != "192.0.2.2" ||
		len(specB.Peers) != 1 || specB.Peers[0] != "192.0.2.1" {
		t.Fatalf("node-b segment = %+v (found %v)", specB, ok)
	}
	envA, ok := nodeA.environment("mesh-client")
	if !ok || envA.SegmentID != accepted.TaskID || envA.Instance != "uuid-mesh-client" {
		t.Fatalf("node-a environment = %+v (found %v)", envA, ok)
	}
	attachmentA, ok := nodeA.attachment("mesh-client")
	if !ok || attachmentA.ID != accepted.TaskID || attachmentA.VNI != schema.MinEnvironmentVNI ||
		attachmentA.IP != "10.88.0.2" {
		t.Fatalf("node-a attachment = %+v (found %v)", attachmentA, ok)
	}
	attachmentB, ok := nodeB.attachment("mesh-server")
	if !ok || attachmentB.ID != accepted.TaskID || attachmentB.IP != "10.88.0.3" {
		t.Fatalf("node-b attachment = %+v (found %v)", attachmentB, ok)
	}

	w = call(http.MethodGet, "/api/v1/cluster/environments/mesh", "")
	if w.Code != http.StatusOK {
		t.Fatalf("detail = %d %s", w.Code, w.Body.String())
	}
	var detail schema.ClusterEnvironment
	if err := json.Unmarshal(w.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if len(detail.Networks) != 1 || detail.Networks[0].VNI != schema.MinEnvironmentVNI ||
		len(detail.Members) != 2 || detail.Members[1].IP != "10.88.0.3" {
		t.Fatalf("detail = %+v", detail)
	}

	w = call(http.MethodDelete, "/api/v1/cluster/environments/mesh", "")
	if w.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", w.Code, w.Body.String())
	}
	if _, ok := store.Get("mesh"); ok {
		t.Fatal("environment record was not removed")
	}
	if envs, segments := nodeA.counts(); envs != 0 || segments != 0 {
		t.Fatalf("node-a leftovers: %d environments, %d segments", envs, segments)
	}
	if envs, segments := nodeB.counts(); envs != 0 || segments != 0 {
		t.Fatalf("node-b leftovers: %d environments, %d segments", envs, segments)
	}
	events := log.snapshot()
	firstSegment, firstMember, lastMemberDelete, firstSegmentDelete := -1, -1, -1, -1
	for index, event := range events {
		switch {
		case strings.Contains(event, "POST /api/v1/node/topology/segments"):
			if firstSegment < 0 {
				firstSegment = index
			}
		case strings.Contains(event, "POST /api/v1/node/automation/environments"):
			if firstMember < 0 {
				firstMember = index
			}
		case strings.Contains(event, "DELETE /api/v1/node/automation/environments/"):
			lastMemberDelete = index
		case strings.Contains(event, "DELETE /api/v1/node/topology/segments/"):
			if firstSegmentDelete < 0 {
				firstSegmentDelete = index
			}
		}
	}
	if firstSegment < 0 || firstMember < 0 || lastMemberDelete < 0 || firstSegmentDelete < 0 {
		t.Fatalf("missing lifecycle calls: %v", events)
	}
	if firstSegment > firstMember {
		t.Fatalf("segments must be created before members: %v", events)
	}
	if lastMemberDelete > firstSegmentDelete {
		t.Fatalf("members must be deleted before segments: %v", events)
	}
}

func TestClusterEnvironmentVXLANFailureCleanup(t *testing.T) {
	store, nodeA, nodeB, _, _, _, password := vxlanManagerFixture(t)
	router := federationRouter()
	call := func(method, target, body string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest(method, "http://lightstar"+target, "admin", password, body))
	}
	body := `{"name":"mesh","project":{"url":"git@example.com:acme/app.git"},"template":"ubuntu",
		"members":[{"name":"client","node":"node-a"},{"name":"server","node":"node-b"}],
		"networks":[{"name":"lab","prefix":"10.88.0.0/24"}]}`

	t.Run("cleanup failure leaves partial record", func(t *testing.T) {
		nodeB.setFailure(true, false, "")
		nodeA.setFailure(false, true, "")
		w := call(http.MethodPost, "/api/v1/cluster/environments", body)
		if w.Code != http.StatusAccepted {
			t.Fatalf("create = %d %s", w.Code, w.Body.String())
		}
		record := waitClusterEnvironment(t, store, "mesh", func(record schema.ClusterEnvironmentRecord) bool {
			return record.State == "partial"
		})
		if record.Error == "" || !strings.Contains(record.Error, "cleanup") {
			t.Fatalf("partial record error = %q", record.Error)
		}
		if len(record.Networks[0].Segments) != 2 ||
			record.Networks[0].Segments[0].State != "unknown" ||
			record.Networks[0].Segments[1].State != "deleted" {
			t.Fatalf("partial segments = %+v", record.Networks[0].Segments)
		}
		if envs, _ := nodeA.counts(); envs != 0 {
			t.Fatalf("node-a environments = %d", envs)
		}

		// Once the node recovers the same delete reclaims the segment and the
		// manager record.
		nodeA.setFailure(false, false, "")
		w = call(http.MethodDelete, "/api/v1/cluster/environments/mesh", "")
		if w.Code != http.StatusOK {
			t.Fatalf("retry delete = %d %s", w.Code, w.Body.String())
		}
		if _, ok := store.Get("mesh"); ok {
			t.Fatal("partial environment record was not removed after cleanup")
		}
		if envs, segments := nodeA.counts(); envs != 0 || segments != 0 {
			t.Fatalf("node-a leftovers after retry: %d environments, %d segments", envs, segments)
		}
		nodeB.setFailure(false, false, "")
	})

	t.Run("segment failure removes created segment", func(t *testing.T) {
		nodeB.setFailure(true, false, "")
		body2 := strings.Replace(body, `"name":"mesh"`, `"name":"mesh2"`, 1)
		w := call(http.MethodPost, "/api/v1/cluster/environments", body2)
		if w.Code != http.StatusAccepted {
			t.Fatalf("create = %d %s", w.Code, w.Body.String())
		}
		record := waitClusterEnvironment(t, store, "mesh2", func(record schema.ClusterEnvironmentRecord) bool {
			return record.State == "failed"
		})
		if !strings.Contains(record.Error, "segment") {
			t.Fatalf("failed record error = %q", record.Error)
		}
		if envs, segments := nodeA.counts(); envs != 0 || segments != 0 {
			t.Fatalf("node-a leftovers after segment failure: %d environments, %d segments", envs, segments)
		}
		w = call(http.MethodDelete, "/api/v1/cluster/environments/mesh2", "")
		if w.Code != http.StatusOK {
			t.Fatalf("delete failed environment = %d %s", w.Code, w.Body.String())
		}
		nodeB.setFailure(false, false, "")
	})

	t.Run("member failure removes members and segments", func(t *testing.T) {
		nodeB.setFailure(false, false, "mesh3-server")
		body3 := strings.Replace(body, `"name":"mesh"`, `"name":"mesh3"`, 1)
		w := call(http.MethodPost, "/api/v1/cluster/environments", body3)
		if w.Code != http.StatusAccepted {
			t.Fatalf("create = %d %s", w.Code, w.Body.String())
		}
		record := waitClusterEnvironment(t, store, "mesh3", func(record schema.ClusterEnvironmentRecord) bool {
			return record.State == "failed"
		})
		if !strings.Contains(record.Error, "invalid_template") && !strings.Contains(record.Error, "missing template") &&
			!strings.Contains(record.Error, "injected") {
			t.Fatalf("failed record error = %q", record.Error)
		}
		if envs, segments := nodeA.counts(); envs != 0 || segments != 0 {
			t.Fatalf("node-a leftovers after member failure: %d environments, %d segments", envs, segments)
		}
		if envs, segments := nodeB.counts(); envs != 0 || segments != 0 {
			t.Fatalf("node-b leftovers after member failure: %d environments, %d segments", envs, segments)
		}
		w = call(http.MethodDelete, "/api/v1/cluster/environments/mesh3", "")
		if w.Code != http.StatusOK {
			t.Fatalf("delete failed environment = %d %s", w.Code, w.Body.String())
		}
		nodeB.setFailure(false, false, "")
	})
}
