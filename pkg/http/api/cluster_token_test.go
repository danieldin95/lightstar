package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
)

func TestClusterNodeToken(t *testing.T) {
	password := v1Fixture(t)
	cluster := clusterApiFixture(t)
	router := federationRouter()
	token := schema.ListToken{
		Id:     "tok-1",
		Name:   "polarstar-node",
		User:   "admin",
		Scopes: []string{"node:identity:r", "node:facts:r"},
		Groups: []string{"node-service"},
	}
	server, captured := fakeFederationNode(t, map[string]http.HandlerFunc{
		"GET /api/v1/token/self": jsonReply(token),
	})
	injectNode(t, cluster, schema.ClusterNode{Name: "node-a", URL: server.URL, Token: "lst_node_a"})
	call := func(target string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest("GET", "http://lightstar"+target, "admin", password, ""))
	}

	w := call("/api/v1/nodes/node-a/token")
	if w.Code != http.StatusOK {
		t.Fatalf("node token = %d %s", w.Code, w.Body.String())
	}
	got := schema.ListToken{}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Name != token.Name || strings.Join(got.Scopes, ",") != strings.Join(token.Scopes, ",") {
		t.Fatalf("token = %+v", got)
	}
	request := nextCapturedRequest(t, captured)
	if request.Method != http.MethodGet || request.Path != "/api/v1/token/self" {
		t.Fatalf("forwarded request = %s %s", request.Method, request.Path)
	}

	// A legacy Basic node has no service token to introspect.
	injectNode(t, cluster, schema.ClusterNode{
		Name: "node-old", URL: "https://10.0.0.9:10010",
		AuthType: schema.NodeAuthLegacyBasic, Username: "admin", Password: "secret",
	})
	w = call("/api/v1/nodes/node-old/token")
	if w.Code != http.StatusConflict ||
		decodeError(t, w.Body.String()).Error.Code != "no_service_token" {
		t.Fatalf("legacy node token = %d %s", w.Code, w.Body.String())
	}

	injectNode(t, cluster, schema.ClusterNode{Name: "node-dead", URL: deadNodeURL(t), Token: "tok"})
	w = call("/api/v1/nodes/node-dead/token")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("dead node token = %d %s", w.Code, w.Body.String())
	}
	w = call("/api/v1/nodes/missing/token")
	if w.Code != http.StatusNotFound ||
		decodeError(t, w.Body.String()).Error.Code != "node_not_found" {
		t.Fatalf("unknown node token = %d %s", w.Code, w.Body.String())
	}
}
