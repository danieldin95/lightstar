package http

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
)

func usersFixture(t *testing.T) {
	t.Helper()
	old := service.SERVICE.Users
	t.Cleanup(func() { service.SERVICE.Users = old })
	path := filepath.Join(t.TempDir(), "auth.json")
	data := `{"admin":{"type":"admin","password":"admin-pw"},
		"alice":{"type":"guest","password":"alice-pw","instances":["z1/uuid-1"]},
		"bob":{"type":"guest","password":"bob-pw","instances":[]}}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	service.SERVICE.Users = &service.Users{}
	if err := service.SERVICE.Users.Load(path); err != nil {
		t.Fatal(err)
	}
}

func withZone(t *testing.T, host *schema.Host) {
	t.Helper()
	old, existed := service.SERVICE.Zone.Host[host.Name]
	service.SERVICE.Zone.Host[host.Name] = host
	t.Cleanup(func() {
		if existed {
			service.SERVICE.Zone.Host[host.Name] = old
		} else {
			delete(service.SERVICE.Zone.Host, host.Name)
		}
	})
}

func zoneServer(t *testing.T, instances string) (*httptest.Server, *int) {
	t.Helper()
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "node" || pass != "secret" {
			http.Error(w, "bad credentials", http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/api/instance" {
			calls++
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, instances)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/instance/") {
			calls++
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"code":0,"message":"success"}`)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

const zoneInstances = `{"items":[
	{"uuid":"uuid-1","name":"web.1","state":"running","graphics":[{"type":"vnc","port":"5901"}]},
	{"uuid":"uuid-2","name":"other.web","state":"shutoff"}
],"metadata":{"size":2,"total":2}}`

func TestInstanceIDPath(t *testing.T) {
	cases := []struct {
		path string
		id   string
		ok   bool
	}{
		{"/api/instance", "", false},
		{"/api/instance/stats", "", false},
		{"/api/instance/uuid-1", "uuid-1", true},
		{"/api/instance/uuid-1/start", "uuid-1", true},
		{"/api/instance/uuid-1/snapshot/s1", "uuid-1", true},
		{"/api/datastore", "", false},
	}
	for _, c := range cases {
		id, ok := instanceID(c.path)
		if id != c.id || ok != c.ok {
			t.Fatalf("instanceID(%s) = %q,%v want %q,%v", c.path, id, ok, c.id, c.ok)
		}
	}
}

func TestRemoteInstanceAndAllowInstance(t *testing.T) {
	srv, calls := zoneServer(t, zoneInstances)
	node := &schema.Host{Name: "z1", Url: srv.URL, Username: "node", Password: "secret", Hostname: "10.0.0.1"}
	withZone(t, node)

	inst, err := remoteInstance(node, "web.1")
	if err != nil || inst.UUID != "uuid-1" {
		t.Fatalf("lookup by name: %+v %v", inst, err)
	}
	inst, err = remoteInstance(node, "uuid-2")
	if err != nil || inst.Name != "other.web" {
		t.Fatalf("lookup by uuid: %+v %v", inst, err)
	}
	if _, err := remoteInstance(node, "missing"); err == nil {
		t.Fatal("missing guest resolved")
	}

	h := Host{}
	alice := schema.User{Name: "alice", Type: "guest", Instances: []string{"z1/uuid-1"}}
	if !h.allowInstance(alice, "z1", "web.1") || !h.allowInstance(alice, "z1", "uuid-1") {
		t.Fatal("owner denied")
	}
	bob := schema.User{Name: "bob", Type: "guest", Instances: []string{}}
	if h.allowInstance(bob, "z1", "web.1") {
		t.Fatal("non-owner allowed")
	}
	if !h.allowInstance(schema.User{Type: "admin"}, "unknown", "x") {
		t.Fatal("administrator denied")
	}
	if h.allowInstance(alice, "unknown", "web.1") {
		t.Fatal("unknown zone allowed")
	}
	if *calls == 0 {
		t.Fatal("zone was never queried")
	}
}

func TestHostHandleOwnership(t *testing.T) {
	usersFixture(t)
	srv, calls := zoneServer(t, zoneInstances)
	node := &schema.Host{Name: "z1", Url: srv.URL, Username: "node", Password: "secret"}
	withZone(t, node)
	h := Host{}

	cases := []struct {
		name   string
		user   string
		pass   string
		id     string
		status int
	}{
		{"owner", "alice", "alice-pw", "uuid-1", http.StatusOK},
		{"non-owner", "bob", "bob-pw", "web.1", http.StatusForbidden},
		{"administrator", "admin", "admin-pw", "uuid-2", http.StatusOK},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest("PUT", "https://lightstar/host/z1/api/instance/"+c.id+"/start", nil)
			req = mux.SetURLVars(req, map[string]string{"name": "z1"})
			req.SetBasicAuth(c.user, c.pass)
			w := httptest.NewRecorder()
			h.Handle(w, req)
			if w.Code != c.status {
				t.Fatalf("status = %d (%s), want %d", w.Code, w.Body.String(), c.status)
			}
		})
	}
	if *calls == 0 {
		t.Fatal("allowed requests were not proxied")
	}
}

func TestWsGraphicsRemoteOwnership(t *testing.T) {
	srv, _ := zoneServer(t, zoneInstances)
	node := &schema.Host{Name: "z1", Url: srv.URL, Username: "node", Password: "secret", Hostname: "10.0.0.1"}
	withZone(t, node)
	w := WsGraphics{}
	alice := schema.User{Name: "alice", Type: "guest", Instances: []string{"z1/uuid-1"}}
	if target := w.GetRemote(alice, "z1", "uuid-1", "vnc"); target != "10.0.0.1:5901" {
		t.Fatalf("target = %q", target)
	}
	bob := schema.User{Name: "bob", Type: "guest", Instances: []string{}}
	if target := w.GetRemote(bob, "z1", "uuid-1", "vnc"); target != "" {
		t.Fatalf("non-owner console target = %q", target)
	}
	if target := w.GetRemote(alice, "unknown", "uuid-1", "vnc"); target != "" {
		t.Fatalf("unknown zone console target = %q", target)
	}
}

func proxyResponse(method, path, body string) *http.Response {
	req := httptest.NewRequest(method, "https://lightstar"+path, nil)
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
		Header:     make(http.Header),
	}
}

func TestHostFilterRemoteIdentityAndStats(t *testing.T) {
	srv, _ := zoneServer(t, zoneInstances)
	node := &schema.Host{Name: "z1", Url: srv.URL, Username: "node", Password: "secret"}
	withZone(t, node)
	h := Host{}
	alice := schema.User{Name: "alice", Type: "guest", Instances: []string{"z1/uuid-1"}}
	data := &hostFilter{user: alice, host: "z1"}

	// The zone answers with its own administrator identity; the manager must
	// replace it with the signed-in user.
	body := `{"version":{"version":"1"},"user":{"name":"node-admin","type":"admin"},"hyper":{"name":"z1"}}`
	w := httptest.NewRecorder()
	if !h.Filter(proxyResponse("GET", "/api/hyper", body), w, data) {
		t.Fatal("hyper response was not filtered")
	}
	var index schema.Index
	if err := json.Unmarshal(w.Body.Bytes(), &index); err != nil {
		t.Fatal(err)
	}
	if index.User.Name != "alice" || index.User.Type != "guest" {
		t.Fatalf("remote identity leaked: %+v", index.User)
	}

	// Host-wide counters must not leak; only the assigned guest is counted.
	body = `{"instance":{"active":9,"inactive":9,"unknown":9,"total":9},` +
		`"datastore":{"active":7,"inactive":7,"unknown":7,"total":7},` +
		`"network":{"active":8,"inactive":8,"unknown":8,"total":8},` +
		`"ports":{"active":9,"inactive":9,"unknown":9,"total":9}}`
	w = httptest.NewRecorder()
	if !h.Filter(proxyResponse("GET", "/api/hyper/statics", body), w, data) {
		t.Fatal("statics response was not filtered")
	}
	var statics schema.Statics
	if err := json.Unmarshal(w.Body.Bytes(), &statics); err != nil {
		t.Fatal(err)
	}
	if statics.Instance.Total != 1 || statics.DataStore.Total != 0 || statics.Network.Total != 0 {
		t.Fatalf("unexpected filtered statics: %+v", statics)
	}

	// The aggregate instance stats are recomputed from the assigned guest.
	body = `{"running":10,"shutdown":10,"others":10}`
	w = httptest.NewRecorder()
	if !h.Filter(proxyResponse("GET", "/api/instance/stats", body), w, data) {
		t.Fatal("instance stats response was not filtered")
	}
	var stats schema.InstancesStats
	if err := json.Unmarshal(w.Body.Bytes(), &stats); err != nil {
		t.Fatal(err)
	}
	if stats.Running != 1 || stats.Shutdown != 0 || stats.Others != 0 {
		t.Fatalf("unexpected filtered stats: %+v", stats)
	}

	// Administrators keep the unfiltered host-wide counter.
	admin := &hostFilter{user: schema.User{Name: "admin", Type: "admin"}, host: "z1"}
	if h.Filter(proxyResponse("GET", "/api/hyper/statics", body), httptest.NewRecorder(), admin) {
		t.Fatal("administrator statics response was filtered")
	}
}
