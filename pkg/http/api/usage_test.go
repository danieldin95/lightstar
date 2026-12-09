package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/danieldin95/lightstar/pkg/metrics"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
)

func usageRouter() *mux.Router {
	router := mux.NewRouter()
	Instance{}.Router(router)
	return router
}

// usageFixture installs the sampled usage and returns a guest user that may
// only see vm-a.
func usageFixture(t *testing.T) {
	t.Helper()
	old := guestUsageSnapshot
	t.Cleanup(func() { guestUsageSnapshot = old })
	guestUsageSnapshot = func() (int64, []metrics.GuestUsage) {
		return 1700000000, []metrics.GuestUsage{
			{Name: "vm-a", State: "running", VCPU: 2, CPU: 42.5, MemUsed: 512, MemTotal: 1024, At: 1700000000},
			{Name: "vm-b", State: "paused", VCPU: 1, CPU: 1, MemUsed: 64, MemTotal: 128, At: 1700000000},
		}
	}
	if err := service.SERVICE.Users.Add(&schema.User{
		Name:      "carol",
		Type:      "guest",
		Password:  "carol-secret",
		Instances: []string{"vm-a"},
	}); err != nil {
		t.Fatal(err)
	}
}

func getUsage(t *testing.T, router *mux.Router, user, password string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", "http://lightstar/api/instance/usage", nil)
	if user != "" {
		req.SetBasicAuth(user, password)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func decodeUsage(t *testing.T, w *httptest.ResponseRecorder) guestUsageList {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("usage = %d: %s", w.Code, w.Body.String())
	}
	var list guestUsageList
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	return list
}

func TestInstanceUsageAdminSeesEveryGuest(t *testing.T) {
	password := v1Fixture(t)
	usageFixture(t)

	list := decodeUsage(t, getUsage(t, usageRouter(), "admin", password))
	if list.At != 1700000000 {
		t.Fatalf("sample time = %d", list.At)
	}
	if len(list.Items) != 2 || list.Metadata.Size != 2 || list.Metadata.Total != 2 {
		t.Fatalf("admin usage = %+v", list)
	}
	first := list.Items[0]
	if first.Name != "vm-a" || first.CPU != 42.5 || first.VCPU != 2 {
		t.Fatalf("first item = %+v", first)
	}
	if first.MemUsed != 512 || first.MemTotal != 1024 {
		t.Fatalf("memory = %+v", first)
	}
}

func TestInstanceUsageFiltersByOwnership(t *testing.T) {
	v1Fixture(t)
	usageFixture(t)

	// bob owns no guest, carol owns vm-a only.
	if list := decodeUsage(t, getUsage(t, usageRouter(), "bob", "bob-secret")); len(list.Items) != 0 {
		t.Fatalf("bob saw %+v", list.Items)
	}
	list := decodeUsage(t, getUsage(t, usageRouter(), "carol", "carol-secret"))
	if len(list.Items) != 1 || list.Items[0].Name != "vm-a" {
		t.Fatalf("carol saw %+v", list.Items)
	}
	if list.Metadata.Total != 1 {
		t.Fatalf("metadata = %+v", list.Metadata)
	}
}

func TestInstanceUsageRequiresAuthentication(t *testing.T) {
	v1Fixture(t)
	usageFixture(t)

	w := getUsage(t, usageRouter(), "", "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous usage = %d: %s", w.Code, w.Body.String())
	}
}
