package api

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
)

func zoneAPIFixture(t *testing.T) {
	t.Helper()
	oldZone := service.SERVICE.Zone
	t.Cleanup(func() { service.SERVICE.Zone = oldZone })
	file := filepath.Join(t.TempDir(), "zone.json")
	data := `{"node-a":{"url":"https://10.0.0.5:10010","username":"admin","password":"secret"}}`
	if err := os.WriteFile(file, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	zone := &service.Zone{}
	if err := zone.Load(file); err != nil {
		t.Fatal(err)
	}
	service.SERVICE.Zone = zone
}

func zoneRequest(t *testing.T, method, target, body string, user, pass string, vars map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var reader *strings.Reader
	if body != "" {
		reader = strings.NewReader(body)
	} else {
		reader = strings.NewReader("")
	}
	req := httptest.NewRequest(method, "https://lightstar"+target, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if vars != nil {
		req = mux.SetURLVars(req, vars)
	}
	if user != "" {
		req.SetBasicAuth(user, pass)
	}
	w := httptest.NewRecorder()
	switch method {
	case "GET":
		Zone{}.Get(w, req)
	case "POST":
		Zone{}.Post(w, req)
	case "PUT":
		Zone{}.Put(w, req)
	case "DELETE":
		Zone{}.Delete(w, req)
	}
	return w
}

func TestZoneAPIRead(t *testing.T) {
	accessFixture(t)
	zoneAPIFixture(t)

	w := zoneRequest(t, "GET", "/api/zone", "", "admin", "admin-pw", nil)
	if w.Code != 200 {
		t.Fatalf("admin list status = %d", w.Code)
	}
	var hosts []schema.Host
	if err := json.Unmarshal(w.Body.Bytes(), &hosts); err != nil {
		t.Fatal(err)
	}
	var node *schema.Host
	for i := range hosts {
		if hosts[i].Name == "node-a" {
			node = &hosts[i]
		}
	}
	if node == nil || node.Username != "admin" || node.Password != "" {
		t.Fatalf("admin zone list = %+v", hosts)
	}

	w = zoneRequest(t, "GET", "/api/zone", "", "bob", "bob-pw", nil)
	if w.Code != 200 {
		t.Fatalf("guest list status = %d", w.Code)
	}
	hosts = nil
	if err := json.Unmarshal(w.Body.Bytes(), &hosts); err != nil {
		t.Fatal(err)
	}
	for _, h := range hosts {
		if h.Name == "node-a" && h.Username != "" {
			t.Fatalf("guest received node credentials: %+v", h)
		}
		if h.Password != "" {
			t.Fatalf("zone password leaked: %+v", h)
		}
	}
}

func TestZoneAPIMutations(t *testing.T) {
	accessFixture(t)
	zoneAPIFixture(t)

	body := `{"name":"node-b","url":"https://10.0.0.6:10010/","username":"admin","password":"pw2"}`
	if w := zoneRequest(t, "POST", "/api/zone", body, "bob", "bob-pw", nil); w.Code != 403 {
		t.Fatalf("guest create status = %d", w.Code)
	}
	if w := zoneRequest(t, "POST", "/api/zone", body, "", "", nil); w.Code != 403 {
		t.Fatalf("anonymous create status = %d", w.Code)
	}
	if w := zoneRequest(t, "POST", "/api/zone", body, "admin", "admin-pw", nil); w.Code != 200 {
		t.Fatalf("create status = %d (%s)", w.Code, w.Body.String())
	}
	if node := service.SERVICE.Zone.Get("node-b"); node == nil || node.Url != "https://10.0.0.6:10010" {
		t.Fatalf("created node = %+v", node)
	}
	if w := zoneRequest(t, "POST", "/api/zone", body, "admin", "admin-pw", nil); w.Code != 400 {
		t.Fatalf("duplicate create status = %d", w.Code)
	}
	badURL := `{"name":"node-c","url":"10.0.0.7:10010","username":"admin","password":"pw"}`
	if w := zoneRequest(t, "POST", "/api/zone", badURL, "admin", "admin-pw", nil); w.Code != 400 {
		t.Fatalf("invalid url status = %d", w.Code)
	}

	update := `{"url":"https://10.0.0.6:10011","username":"ops","password":""}`
	if w := zoneRequest(t, "PUT", "/api/zone/node-b", update, "admin", "admin-pw", map[string]string{"name": "node-b"}); w.Code != 200 {
		t.Fatalf("update status = %d (%s)", w.Code, w.Body.String())
	}
	node := service.SERVICE.Zone.Get("node-b")
	if node.Url != "https://10.0.0.6:10011" || node.Username != "ops" || node.Password != "pw2" {
		t.Fatalf("updated node = %+v", node)
	}
	if w := zoneRequest(t, "PUT", "/api/zone/localhost", update, "admin", "admin-pw", map[string]string{"name": "localhost"}); w.Code != 400 {
		t.Fatalf("local update status = %d", w.Code)
	}
	if w := zoneRequest(t, "PUT", "/api/zone/node-b", update, "bob", "bob-pw", map[string]string{"name": "node-b"}); w.Code != 403 {
		t.Fatalf("guest update status = %d", w.Code)
	}

	if w := zoneRequest(t, "DELETE", "/api/zone/localhost", "", "admin", "admin-pw", map[string]string{"name": "localhost"}); w.Code != 400 {
		t.Fatalf("local delete status = %d", w.Code)
	}
	if w := zoneRequest(t, "DELETE", "/api/zone/node-b", "", "admin", "admin-pw", map[string]string{"name": "node-b"}); w.Code != 200 {
		t.Fatalf("delete status = %d", w.Code)
	}
	if service.SERVICE.Zone.Get("node-b") != nil {
		t.Fatal("node was not deleted")
	}
	if w := zoneRequest(t, "DELETE", "/api/zone/node-b", "", "bob", "bob-pw", map[string]string{"name": "node-b"}); w.Code != 403 {
		t.Fatalf("guest delete status = %d", w.Code)
	}
}
