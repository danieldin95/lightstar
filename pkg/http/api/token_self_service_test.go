package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/mux"
)

// guestSelfTokenRouter mounts the manager token/user endpoints used by the
// guest self-service tests.
func guestSelfTokenRouter() *mux.Router {
	router := mux.NewRouter()
	Token{Manager: true}.Router(router)
	User{Manager: true}.Router(router)
	return router
}

func tokenSelfReq(router *mux.Router, method, target, bearer, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://lightstar"+target, strings.NewReader(body))
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func tokenSelfBasicReq(router *mux.Router, method, target, user, password, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://lightstar"+target, strings.NewReader(body))
	req.SetBasicAuth(user, password)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func tokenNames(items []listedToken) map[string]string {
	out := make(map[string]string, len(items))
	for _, item := range items {
		out[item.Name] = item.User
	}
	return out
}

// TestGuestSelfServiceTokensOnManager covers the PolarStar manager's guest
// token self-service: a guest password session or guest-owned token can list,
// create and revoke tokens owned by itself only; a guest token may only mint a
// subset of its own scopes; admin and cluster:rw stay forbidden for guest
// owners; and administrator identities keep their existing full control.
func TestGuestSelfServiceTokensOnManager(t *testing.T) {
	password := v1Fixture(t)
	router := guestSelfTokenRouter()
	adminCreate := func(body string) createdTokenGroups {
		t.Helper()
		return createTokenAsAdmin(t, router, password, body)
	}
	adminAdmin := adminCreate(`{"name":"admin-admin","scopes":["admin"]}`)
	adminCatalog := adminCreate(`{"name":"admin-catalog","scopes":["catalog:rw"]}`)
	bobEnv := adminCreate(`{"name":"bob-env","user":"bob","scopes":["env-automation"]}`)
	bobOwner := adminCreate(`{"name":"bob-owner","user":"bob","scopes":["owner-admin"]}`)
	bobCluster := adminCreate(`{"name":"bob-cluster","user":"bob","scopes":["cluster-read"]}`)
	bobRaw := adminCreate(`{"name":"bob-raw","user":"bob","scopes":["catalog:r"]}`)
	bobDelete1 := adminCreate(`{"name":"bob-delete-1","user":"bob","scopes":["cluster-read"]}`)
	bobDelete2 := adminCreate(`{"name":"bob-delete-2","user":"bob","scopes":["cluster-read"]}`)

	mustCode := func(w *httptest.ResponseRecorder, want int, what string) {
		t.Helper()
		if w.Code != want {
			t.Fatalf("%s = %d, want %d: %s", what, w.Code, want, w.Body.String())
		}
	}
	mustForbidden := func(w *httptest.ResponseRecorder, what string) {
		t.Helper()
		mustCode(w, http.StatusForbidden, what)
		if envelope := decodeError(t, w.Body.String()); envelope.Error.Code != "forbidden" {
			t.Fatalf("%s error = %+v", what, envelope.Error)
		}
	}
	mustInvalid := func(w *httptest.ResponseRecorder, what string) {
		t.Helper()
		mustCode(w, http.StatusUnprocessableEntity, what)
		if envelope := decodeError(t, w.Body.String()); envelope.Error.Code != "invalid_token" {
			t.Fatalf("%s error = %+v", what, envelope.Error)
		}
	}
	listed := func(w *httptest.ResponseRecorder, what string) map[string]string {
		t.Helper()
		mustCode(w, http.StatusOK, what)
		for _, item := range tokenItems(t, w.Body.String()) {
			if item.User != "bob" {
				t.Fatalf("%s listed another account's token: %+v", what, item)
			}
			if strings.Contains(w.Body.String(), "hash") || strings.Contains(w.Body.String(), "lst_") {
				t.Fatalf("%s leaked token secret material: %s", what, w.Body.String())
			}
		}
		return tokenNames(tokenItems(t, w.Body.String()))
	}
	// A guest password session manages only its own account's tokens.
	own := listed(tokenSelfBasicReq(router, "GET", "/api/v1/token", "bob", "bob-secret", ""), "bob session list")
	for _, name := range []string{"bob-env", "bob-owner", "bob-cluster", "bob-raw"} {
		if own[name] != "bob" {
			t.Fatalf("bob session list missing %s: %v", name, own)
		}
	}
	if _, leaked := own["admin-admin"]; leaked {
		t.Fatalf("bob session list leaked admin token: %v", own)
	}
	mustForbidden(tokenSelfBasicReq(router, "GET", "/api/v1/token?user=admin", "bob", "bob-secret", ""),
		"bob session selects admin token filter")
	mustForbidden(tokenSelfBasicReq(router, "GET", "/api/v1/token?user=carol", "bob", "bob-secret", ""),
		"bob session selects carol token filter")
	mustCode(tokenSelfBasicReq(router, "GET", "/api/v1/token?user=bob", "bob", "bob-secret", ""), 200,
		"bob session own token filter")

	sessionCreated := tokenSelfBasicReq(router, "POST", "/api/v1/token", "bob", "bob-secret",
		`{"name":"bob-session-ea","scopes":["env-automation"],"expires":"1h"}`)
	mustCode(sessionCreated, http.StatusCreated, "bob session creates token")
	bobSessionEA := decodeCreatedTokenGroups(t, sessionCreated.Body.String())
	if bobSessionEA.User != "bob" || bobSessionEA.Id == "" || bobSessionEA.Token == "" {
		t.Fatalf("session-created token = %+v", bobSessionEA)
	}
	mustForbidden(tokenSelfBasicReq(router, "POST", "/api/v1/token", "bob", "bob-secret",
		`{"name":"bob-session-other","user":"admin","scopes":["env-automation"]}`), "bob session creates for admin")
	mustInvalid(tokenSelfBasicReq(router, "POST", "/api/v1/token", "bob", "bob-secret",
		`{"name":"bob-session-admin","scopes":["admin"]}`), "bob session admin scope")
	mustInvalid(tokenSelfBasicReq(router, "POST", "/api/v1/token", "bob", "bob-secret",
		`{"name":"bob-session-cw","scopes":["cluster-write"]}`), "bob session cluster-write")
	if w := tokenSelfBasicReq(router, "POST", "/api/v1/token", "bob", "bob-secret",
		`{"name":"bob-session-owner","user":"bob","scopes":["owner-admin"],"expires":"1h"}`); w.Code != http.StatusCreated {
		t.Fatalf("bob session owner-admin create = %d %s", w.Code, w.Body.String())
	} else if created := decodeCreatedTokenGroups(t, w.Body.String()); created.User != "bob" {
		t.Fatalf("bob session created owner = %q", created.User)
	}
	// A guest password session may revoke its own tokens but not an admin's.
	mustCode(tokenSelfBasicReq(router, "DELETE", "/api/v1/token/"+bobDelete1.Id, "bob", "bob-secret", ""), 200,
		"bob session revokes own token")
	mustForbidden(tokenSelfBasicReq(router, "DELETE", "/api/v1/token/"+adminAdmin.Id, "bob", "bob-secret", ""),
		"bob session revokes admin token")

	// A guest token may list/revoke tokens for its own account...
	bobEnvList := listed(tokenSelfReq(router, "GET", "/api/v1/token", bobEnv.Token, ""), "bob env token list")
	for _, name := range []string{"bob-env", "bob-cluster", "bob-raw", "bob-session-ea", "bob-session-owner"} {
		if bobEnvList[name] != "bob" {
			t.Fatalf("bob env token list missing %s: %v", name, bobEnvList)
		}
	}
	mustForbidden(tokenSelfReq(router, "GET", "/api/v1/token?user=admin", bobEnv.Token, ""),
		"bob env token selects admin filter")
	if w := tokenSelfReq(router, "GET", "/api/v1/token?user=bob", bobEnv.Token, ""); w.Code != 200 {
		t.Fatalf("bob env token own filter = %d %s", w.Code, w.Body.String())
	}

	// ...and may only print tokens whose scopes are a subset of its own.
	bobEnvCreated := tokenSelfReq(router, "POST", "/api/v1/token", bobEnv.Token,
		`{"name":"bob-env-same","scopes":["env-automation"],"expires":"1h"}`)
	mustCode(bobEnvCreated, http.StatusCreated, "env token spawns env token")
	if created := decodeCreatedTokenGroups(t, bobEnvCreated.Body.String()); created.User != "bob" {
		t.Fatalf("env token created owner = %q", created.User)
	}
	mustCode(tokenSelfReq(router, "POST", "/api/v1/token", bobEnv.Token,
		`{"name":"bob-env-fine","scopes":["catalog:r"],"expires":"1h"}`), http.StatusCreated,
		"env token spawns catalog:r subset")
	mustForbidden(tokenSelfReq(router, "POST", "/api/v1/token", bobEnv.Token,
		`{"name":"bob-env-cluster","scopes":["cluster-read"]}`), "env token spawns cluster-read")
	mustForbidden(tokenSelfReq(router, "POST", "/api/v1/token", bobEnv.Token,
		`{"name":"bob-env-owner","scopes":["owner-admin"]}`), "env token spawns owner-admin")
	mustForbidden(tokenSelfReq(router, "POST", "/api/v1/token", bobEnv.Token,
		`{"name":"bob-env-other","user":"carol","scopes":["env-automation"]}`), "env token creates for carol")
	mustInvalid(tokenSelfReq(router, "POST", "/api/v1/token", bobEnv.Token,
		`{"name":"bob-env-admin","scopes":["admin"]}`), "env token spawns admin")
	mustInvalid(tokenSelfReq(router, "POST", "/api/v1/token", bobEnv.Token,
		`{"name":"bob-env-cw","scopes":["cluster-write"]}`), "env token spawns cluster-write")
	// A guest token may revoke another token of its own account, but never an
	// admin-owned token.
	mustCode(tokenSelfReq(router, "DELETE", "/api/v1/token/"+bobDelete2.Id, bobEnv.Token, ""), 200,
		"env token revokes own account token")
	mustForbidden(tokenSelfReq(router, "DELETE", "/api/v1/token/"+adminAdmin.Id, bobEnv.Token, ""),
		"env token revokes admin token")

	// owner-admin can mint owner-admin but not env-automation; cluster-read
	// can mint only cluster-read; a raw catalog:r token can mint only catalog:r.
	mustCode(tokenSelfReq(router, "POST", "/api/v1/token", bobOwner.Token,
		`{"name":"bob-owner-same","scopes":["owner-admin"],"expires":"1h"}`), http.StatusCreated,
		"owner token spawns owner token")
	mustForbidden(tokenSelfReq(router, "POST", "/api/v1/token", bobOwner.Token,
		`{"name":"bob-owner-env","scopes":["env-automation"]}`), "owner token spawns env token")
	mustCode(tokenSelfReq(router, "POST", "/api/v1/token", bobCluster.Token,
		`{"name":"bob-cluster-same","scopes":["cluster-read"],"expires":"1h"}`), http.StatusCreated,
		"cluster token spawns cluster token")
	mustForbidden(tokenSelfReq(router, "POST", "/api/v1/token", bobCluster.Token,
		`{"name":"bob-cluster-env","scopes":["env-automation"]}`), "cluster token spawns env token")
	mustCode(tokenSelfReq(router, "POST", "/api/v1/token", bobRaw.Token,
		`{"name":"bob-raw-same","scopes":["catalog:r"],"expires":"1h"}`), http.StatusCreated,
		"raw token spawns catalog:r subset")
	mustForbidden(tokenSelfReq(router, "POST", "/api/v1/token", bobRaw.Token,
		`{"name":"bob-raw-env","scopes":["env-automation"]}`), "raw token spawns env token")

	// Administrator identities keep full token management.
	if w := tokenSelfReq(router, "GET", "/api/v1/token", adminAdmin.Token, ""); w.Code != 200 {
		t.Fatalf("admin-scope token list = %d %s", w.Code, w.Body.String())
	}
	if w := tokenSelfReq(router, "POST", "/api/v1/token", adminAdmin.Token,
		`{"name":"admin-made-bob","user":"bob","scopes":["env-automation"],"expires":"1h"}`); w.Code != http.StatusCreated {
		t.Fatalf("admin-scope token creates guest token = %d %s", w.Code, w.Body.String())
	}
	if w := tokenSelfReq(router, "DELETE", "/api/v1/token/"+bobRaw.Id, adminAdmin.Token, ""); w.Code != 200 {
		t.Fatalf("admin-scope token revokes guest token = %d %s", w.Code, w.Body.String())
	}
	// An admin-owned token without the admin scope still cannot manage tokens.
	for _, req := range []struct{ method, target, body string }{
		{"GET", "/api/v1/token", ""},
		{"POST", "/api/v1/token", `{"name":"admin-token-from-limited","scopes":["catalog:r"]}`},
		{"DELETE", "/api/v1/token/" + adminAdmin.Id, ""},
		{"DELETE", "/api/v1/token/" + bobCluster.Id, ""},
	} {
		mustForbidden(tokenSelfReq(router, req.method, req.target, adminCatalog.Token, req.body),
			"admin catalog:rw token "+req.method+" "+req.target)
	}

	// The legacy per-user manager routes stay administrator-only.
	mustForbidden(tokenSelfBasicReq(router, "GET", "/api/user/bob/token", "bob", "bob-secret", ""),
		"guest session reads legacy user token list")
	mustForbidden(tokenSelfBasicReq(router, "POST", "/api/user/bob/token", "bob", "bob-secret",
		`{"name":"bob-legacy-self","scopes":["env-automation"]}`), "guest session creates legacy user token")
	mustForbidden(tokenSelfReq(router, "GET", "/api/user/bob/token", bobEnv.Token, ""),
		"guest token reads legacy user token list")
}

// TestGuestSelfServiceTokensManagerOnly verifies the node listener keeps token
// management administrator-only even for a guest's own account.
func TestGuestSelfServiceTokensManagerOnly(t *testing.T) {
	password := v1Fixture(t)
	manager := guestSelfTokenRouter()
	node := tokenRoleRouter(false)

	// Create the guest tokens on the manager (with manager scopes).
	bobEA := createTokenAsAdmin(t, manager, password,
		`{"name":"bob-env","user":"bob","scopes":["env-automation"]}`)
	adminToken := createTokenAsAdmin(t, manager, password,
		`{"name":"admin-self","scopes":["admin"]}`)
	// A node-side guest token (issued by an admin on the node listener).
	nodeBob := createTokenAsAdmin(t, node, password,
		`{"name":"node-bob","user":"bob","scopes":["instance:r"]}`)

	for _, c := range []struct {
		name    string
		request func() *httptest.ResponseRecorder
	}{
		{"guest password list", func() *httptest.ResponseRecorder {
			return tokenSelfBasicReq(node, "GET", "/api/v1/token", "bob", "bob-secret", "")
		}},
		{"guest password create", func() *httptest.ResponseRecorder {
			return tokenSelfBasicReq(node, "POST", "/api/v1/token", "bob", "bob-secret",
				`{"name":"bob-node-self","scopes":["instance:r"]}`)
		}},
		{"guest manager token list", func() *httptest.ResponseRecorder {
			return tokenSelfReq(node, "GET", "/api/v1/token", bobEA.Token, "")
		}},
		{"guest manager token create", func() *httptest.ResponseRecorder {
			return tokenSelfReq(node, "POST", "/api/v1/token", bobEA.Token,
				`{"name":"bob-node-self","scopes":["instance:r"]}`)
		}},
		{"guest node token delete", func() *httptest.ResponseRecorder {
			return tokenSelfReq(node, "DELETE", "/api/v1/token/"+nodeBob.Id, nodeBob.Token, "")
		}},
	} {
		w := c.request()
		if w.Code != http.StatusForbidden {
			t.Fatalf("node %s = %d, want 403: %s", c.name, w.Code, w.Body.String())
		}
	}

	// The node listener still accepts administrator identities.
	if w := tokenSelfReq(node, "GET", "/api/v1/token", adminToken.Token, ""); w.Code != 200 {
		t.Fatalf("node admin list = %d %s", w.Code, w.Body.String())
	}
	if w := tokenSelfBasicReq(node, "GET", "/api/v1/token", "admin", password, ""); w.Code != 200 {
		t.Fatalf("node admin session list = %d %s", w.Code, w.Body.String())
	}
}
