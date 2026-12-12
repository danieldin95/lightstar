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

// A guest assigned instances by UUID must see them in the monitoring cards: the
// instance list already matches by UUID, so the usage endpoints must too.
func TestInstanceUsageMatchesUUIDAssignments(t *testing.T) {
	v1Fixture(t)
	oldSnapshot := guestUsageSnapshot
	t.Cleanup(func() { guestUsageSnapshot = oldSnapshot })
	guestUsageSnapshot = func() (int64, []metrics.GuestUsage) {
		return 1700000000, []metrics.GuestUsage{
			{Name: "vm-uuid", UUID: "uuid-a", State: "running", VCPU: 2, At: 1700000000},
			{Name: "vm-other", UUID: "uuid-b", State: "running", VCPU: 1, At: 1700000000},
		}
	}
	if err := service.SERVICE.Users.Add(&schema.User{
		Name: "dave", Type: "guest", Password: "dave-secret",
		Instances: []string{"uuid-a"},
	}); err != nil {
		t.Fatal(err)
	}
	list := decodeUsage(t, getUsage(t, usageRouter(), "dave", "dave-secret"))
	if len(list.Items) != 1 || list.Items[0].Name != "vm-uuid" || list.Items[0].UUID != "uuid-a" {
		t.Fatalf("uuid-assigned usage = %+v", list.Items)
	}

	oldQuery := guestUsageHistoryQuery
	t.Cleanup(func() { guestUsageHistoryQuery = oldQuery })
	guestUsageHistoryQuery = func(since int64, keep func(string) bool) []metrics.GuestSeries {
		if !keep("vm-uuid") {
			t.Error("uuid-assigned guest must stay visible in history")
		}
		if keep("vm-other") {
			t.Error("foreign guest must be filtered out of history")
		}
		return []metrics.GuestSeries{{
			Name: "vm-uuid", UUID: "uuid-a", VCPU: 2, At: 1700000000,
			Points: []metrics.GuestPoint{},
		}}
	}
	history := decodeUsageHistory(t, getUsageHistory(t, usageRouter(), "dave", "dave-secret", ""))
	if history.Guests != 1 || len(history.Series) != 1 || history.Series[0].UUID != "uuid-a" {
		t.Fatalf("uuid-assigned history = %+v", history)
	}
}
func usageHistoryFixture(t *testing.T, series []metrics.GuestSeries) *int {
	t.Helper()
	old := guestUsageHistoryQuery
	t.Cleanup(func() { guestUsageHistoryQuery = old })
	calls := 0
	guestUsageHistoryQuery = func(since int64, keep func(string) bool) []metrics.GuestSeries {
		calls++
		return series
	}
	return &calls
}

func getUsageHistory(t *testing.T, router *mux.Router, user, password, query string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", "http://lightstar/api/instance/usage/history"+query, nil)
	if user != "" {
		req.SetBasicAuth(user, password)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func decodeUsageHistory(t *testing.T, w *httptest.ResponseRecorder) guestUsageHistory {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("usage history = %d: %s", w.Code, w.Body.String())
	}
	var list guestUsageHistory
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	return list
}

func TestInstanceUsageHistory(t *testing.T) {
	password := v1Fixture(t)
	series := []metrics.GuestSeries{
		{
			Name: "vm-a", State: "running", VCPU: 2, CPU: 50, Read: 4096, Write: 0,
			At: 1700000030,
			Points: []metrics.GuestPoint{
				{Time: 1700000000, CPU: 25, Read: 1024, Write: 2048},
				{Time: 1700000030, CPU: 50, Read: 4096, Write: 0},
			},
		},
		{
			Name: "vm-b", State: "running", VCPU: 1, CPU: 10, Read: 0, Write: 512,
			At:     1700000020,
			Points: []metrics.GuestPoint{{Time: 1700000020, CPU: 10, Read: 0, Write: 512}},
		},
	}
	usageHistoryFixture(t, series)

	list := decodeUsageHistory(t, getUsageHistory(t, usageRouter(), "admin", password, "?range=1h"))
	if list.Range != "1h" || list.Step != 30 {
		t.Fatalf("history fields = %+v", list)
	}
	if list.End-list.Start != 3600 {
		t.Fatalf("window = %d..%d", list.Start, list.End)
	}
	if list.At != 1700000030 {
		t.Fatalf("at = %d", list.At)
	}
	if list.Guests != 2 || list.Cores != 3 {
		t.Fatalf("summary = %+v", list)
	}
	if len(list.Series) != 2 {
		t.Fatalf("series = %+v", list.Series)
	}
	first := list.Series[0]
	if first.Name != "vm-a" || first.CPU != 50 || first.Read != 4096 || first.Write != 0 || first.VCPU != 2 {
		t.Fatalf("first series = %+v", first)
	}
	if len(first.Points) != 2 || first.Points[1].CPU != 50 || first.Points[1].Read != 4096 {
		t.Fatalf("first points = %+v", first.Points)
	}
}

func TestInstanceUsageHistoryDefaultRangeAndFilter(t *testing.T) {
	v1Fixture(t)
	usageFixture(t)
	// The query is filtered at the sampler level so a guest never sees the
	// series of an instance it does not own.
	old := guestUsageHistoryQuery
	t.Cleanup(func() { guestUsageHistoryQuery = old })
	guestUsageHistoryQuery = func(since int64, keep func(string) bool) []metrics.GuestSeries {
		if !keep("vm-a") {
			t.Errorf("vm-a must stay visible")
		}
		if keep("vm-b") {
			t.Errorf("vm-b must be filtered out")
		}
		return []metrics.GuestSeries{{
			Name: "vm-a", State: "running", VCPU: 2, CPU: 10, At: 1700000000,
			Points: []metrics.GuestPoint{{Time: 1700000000, CPU: 10}},
		}}
	}
	list := decodeUsageHistory(t, getUsageHistory(t, usageRouter(), "carol", "carol-secret", ""))
	if list.Range != "1h" {
		t.Fatalf("default range = %q", list.Range)
	}
	if list.Guests != 1 || list.Cores != 2 || len(list.Series) != 1 || list.Series[0].Name != "vm-a" {
		t.Fatalf("filtered history = %+v", list)
	}
}

func TestInstanceUsageHistoryRejectsUnknownRange(t *testing.T) {
	password := v1Fixture(t)
	usageHistoryFixture(t, nil)

	w := getUsageHistory(t, usageRouter(), "admin", password, "?range=24h")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("unknown range = %d: %s", w.Code, w.Body.String())
	}
}

func TestInstanceUsageHistoryRequiresAuthentication(t *testing.T) {
	v1Fixture(t)
	usageHistoryFixture(t, nil)

	w := getUsageHistory(t, usageRouter(), "", "", "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous history = %d: %s", w.Code, w.Body.String())
	}
}
