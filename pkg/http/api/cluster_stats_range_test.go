package api

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
)

func TestParseStatsWindow(t *testing.T) {
	cases := []struct {
		value  string
		window time.Duration
		step   time.Duration
	}{
		{"", time.Hour, 30 * time.Second},
		{"1h", time.Hour, 30 * time.Second},
		{" 6H ", 6 * time.Hour, time.Minute},
		{"24h", 24 * time.Hour, 5 * time.Minute},
	}
	for _, c := range cases {
		window, err := parseStatsWindow(c.value)
		if err != nil {
			t.Fatalf("%q: %v", c.value, err)
		}
		if window.Window != c.window || window.Step != c.step {
			t.Fatalf("%q = %+v, want %v/%v", c.value, window, c.window, c.step)
		}
	}
	if _, err := parseStatsWindow("48h"); err == nil {
		t.Fatal("48h was accepted")
	}
}

// TestClusterStatsRangeForwarding proves the zoom dialog's range reaches the
// node that owns the history, and that an unknown range fails before any node
// call.
func TestClusterStatsRangeForwarding(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	router := federationRouter()
	server, captured := fakeFederationNode(t, map[string]http.HandlerFunc{
		"GET /api/v1/node/datastores/datastore@01/stats": jsonReply(dataStoreStats{
			Name: "datastore@01", Capacity: 1000, Used: 600, Available: 400, Pct: 60,
			Start: 100, End: 200, Step: 300,
		}),
		"GET /api/v1/node/networks/net-a/stats": jsonReply(networkStats{
			Name: "net-a", Bridge: "virbr0", RX: 1024, TX: 2048, Start: 100, End: 200, Step: 300,
		}),
	})
	injectNode(t, cluster, schema.ClusterNode{Name: "node-a", URL: server.URL, Token: "lst_node_a"})

	w := serveAPI(router, basicRequest(http.MethodGet,
		"http://lightstar/api/v1/cluster/datastores/datastore@01/stats?node=node-a&range=24h",
		"admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("datastore stats = %d %s", w.Code, w.Body.String())
	}
	request := nextCapturedRequest(t, captured)
	if request.Path != "/api/v1/node/datastores/datastore@01/stats" || request.RawQuery != "range=24h" {
		t.Fatalf("datastore stats request = %s?%s", request.Path, request.RawQuery)
	}
	if body := w.Body.String(); !strings.Contains(body, `"step":300`) || !strings.Contains(body, `"end":200`) {
		t.Fatalf("datastore stats payload = %s", body)
	}

	w = serveAPI(router, basicRequest(http.MethodGet,
		"http://lightstar/api/v1/cluster/networks/net-a/stats?node=node-a&range=6h",
		"admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("network stats = %d %s", w.Code, w.Body.String())
	}
	request = nextCapturedRequest(t, captured)
	if request.Path != "/api/v1/node/networks/net-a/stats" || request.RawQuery != "range=6h" {
		t.Fatalf("network stats request = %s?%s", request.Path, request.RawQuery)
	}

	w = serveAPI(router, basicRequest(http.MethodGet,
		"http://lightstar/api/v1/cluster/networks/net-a/stats?node=node-a&range=48h",
		"admin", password, ""))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid range = %d %s", w.Code, w.Body.String())
	}
	if code := decodeError(t, w.Body.String()).Error.Code; code != "invalid_range" {
		t.Fatalf("invalid range code = %q", code)
	}
	expectNoCapturedRequest(t, captured)
}
