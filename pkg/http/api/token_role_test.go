package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/gorilla/mux"
)

func tokenRoleRouter(manager bool) *mux.Router {
	router := mux.NewRouter()
	Token{Manager: manager}.Router(router)
	return router
}

func TestTokenRolesAreSeparated(t *testing.T) {
	password := v1Fixture(t)
	call := func(router *mux.Router, body string) *httptest.ResponseRecorder {
		return serveAPI(router, basicRequest("POST", "http://lightstar/api/v1/token", "admin", password, body))
	}

	node := tokenRoleRouter(false)
	w := call(node, `{"name":"node-ci","scopes":["instance-write"]}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("node token = %d %s", w.Code, w.Body.String())
	}
	w = call(node, `{"name":"node-cluster","scopes":["cluster-read"]}`)
	if w.Code != http.StatusUnprocessableEntity || decodeError(t, w.Body.String()).Error.Code != "invalid_token" {
		t.Fatalf("node cluster token = %d %s", w.Code, w.Body.String())
	}

	manager := tokenRoleRouter(true)
	w = call(manager, `{"name":"manager-ci","scopes":["cluster-read"]}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("manager token = %d %s", w.Code, w.Body.String())
	}
	w = call(manager, `{"name":"manager-node","scopes":["instance-write"]}`)
	if w.Code != http.StatusUnprocessableEntity || decodeError(t, w.Body.String()).Error.Code != "invalid_token" {
		t.Fatalf("manager node token = %d %s", w.Code, w.Body.String())
	}
	// Empty scopes default to cluster:r on the manager, instance:rw on a node.
	w = call(manager, `{"name":"manager-default"}`)
	if w.Code != http.StatusCreated || !strings.Contains(w.Body.String(), `"cluster:r"`) {
		t.Fatalf("manager default = %d %s", w.Code, w.Body.String())
	}
}

func TestTokenSelfUsesTokenIDForDuplicateNames(t *testing.T) {
	password := v1Fixture(t)
	router := v1Router()
	first := createToken(t, router, password, `{"name":"polarstar-node","scopes":["instance:r"],"expires":"1h"}`)
	second := createToken(t, router, password, `{"name":"polarstar-node","scopes":["instance:rw"],"expires":"1h"}`)
	req := bearerTokenRequest("GET", "http://lightstar/api/v1/token/self", second.Token, "")
	w := serveAPI(router, req)
	if w.Code != http.StatusOK {
		t.Fatalf("token self = %d %s", w.Code, w.Body.String())
	}
	var self schema.ListToken
	if err := json.Unmarshal(w.Body.Bytes(), &self); err != nil {
		t.Fatal(err)
	}
	if self.Id != second.Id || len(self.Scopes) != 1 || self.Scopes[0] != "instance:rw" {
		t.Fatalf("token self = %+v, want id %s scopes [instance:rw] (first %s)", self, second.Id, first.Id)
	}
}
