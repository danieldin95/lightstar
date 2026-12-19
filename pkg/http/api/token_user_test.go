package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
)

// errorEnvelope is the v1 error body returned by the per-user token endpoints.
type errorEnvelope struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func decodeError(t *testing.T, body string) errorEnvelope {
	t.Helper()
	var envelope errorEnvelope
	if err := json.Unmarshal([]byte(body), &envelope); err != nil {
		t.Fatalf("invalid error envelope %q: %s", body, err)
	}
	return envelope
}

type listedToken struct {
	Id     string   `json:"id"`
	Name   string   `json:"name"`
	User   string   `json:"user"`
	Hash   string   `json:"hash"`
	Scopes []string `json:"scopes"`
	Groups []string `json:"groups"`
}

func tokenItems(t *testing.T, body string) []listedToken {
	t.Helper()
	var resp struct {
		Items []listedToken `json:"items"`
		Total int           `json:"total"`
	}
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		t.Fatalf("invalid token list %q: %s", body, err)
	}
	if resp.Total != len(resp.Items) {
		t.Fatalf("token list total = %d, items = %d", resp.Total, len(resp.Items))
	}
	return resp.Items
}

// tokenUserRouter mounts both the v1 token API and the legacy user-manager
// endpoints that the user management UI uses.
func tokenUserRouter() *mux.Router {
	router := mux.NewRouter()
	V1{}.Router(router)
	User{}.Router(router)
	return router
}

// Admin callers may create a token owned by another account by naming the
// owner, and list only that owner's tokens with ?user=.
func TestV1TokenOwnerSelection(t *testing.T) {
	password := v1Fixture(t)
	router := v1Router()

	req := httptest.NewRequest("POST", "http://lightstar/api/v1/token",
		strings.NewReader(`{"name":"bob-ci","user":"bob","scopes":["instance:r"],"expires":"1h"}`))
	req.SetBasicAuth("admin", password)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create token for bob: %d %s", w.Code, w.Body.String())
	}
	var created createdToken
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.User != "bob" || created.Name != "bob-ci" || created.Token == "" {
		t.Fatalf("created token = %+v", created)
	}

	// The owner filter narrows the list to exactly that account.
	req = httptest.NewRequest("GET", "http://lightstar/api/v1/token?user=bob", nil)
	req.SetBasicAuth("admin", password)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("list bob tokens: %d %s", w.Code, w.Body.String())
	}
	bobItems := tokenItems(t, w.Body.String())
	if len(bobItems) != 1 || bobItems[0].User != "bob" || bobItems[0].Id != created.Id {
		t.Fatalf("bob token list = %+v", bobItems)
	}
	if strings.Contains(w.Body.String(), created.Token) || strings.Contains(w.Body.String(), "hash") {
		t.Fatalf("token list leaked secret material: %s", w.Body.String())
	}

	req = httptest.NewRequest("GET", "http://lightstar/api/v1/token?user=admin", nil)
	req.SetBasicAuth("admin", password)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if items := tokenItems(t, w.Body.String()); len(items) != 0 {
		t.Fatalf("admin token list = %+v", items)
	}

	// An unknown owner is a validation error, not a token for a ghost account.
	req = httptest.NewRequest("POST", "http://lightstar/api/v1/token",
		strings.NewReader(`{"name":"ghost","user":"nobody"}`))
	req.SetBasicAuth("admin", password)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown owner status = %d %s", w.Code, w.Body.String())
	}
	if envelope := decodeError(t, w.Body.String()); envelope.Error.Code != "unknown_user" {
		t.Fatalf("unknown owner error = %+v", envelope.Error)
	}
}

// The legacy user-manager routes list, create and revoke tokens for one named
// account and stay administrator-only.
func TestUserTokenLifecycle(t *testing.T) {
	password := v1Fixture(t)
	router := tokenUserRouter()

	// Unknown accounts are 404s for both list and create.
	for _, method := range []string{"GET", "POST"} {
		req := httptest.NewRequest(method, "http://lightstar/api/user/nobody/token",
			strings.NewReader(`{"name":"x"}`))
		req.SetBasicAuth("admin", password)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusNotFound {
			t.Fatalf("%s unknown user token: %d %s", method, w.Code, w.Body.String())
		}
	}

	// bob starts without tokens.
	req := httptest.NewRequest("GET", "http://lightstar/api/user/bob/token", nil)
	req.SetBasicAuth("admin", password)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("list bob tokens: %d %s", w.Code, w.Body.String())
	}
	if items := tokenItems(t, w.Body.String()); len(items) != 0 {
		t.Fatalf("bob starts with tokens = %+v", items)
	}

	// Creating for the named owner returns the plaintext exactly once.
	req = httptest.NewRequest("POST", "http://lightstar/api/user/bob/token",
		strings.NewReader(`{"name":"bob-legacy","scopes":["instance:r"],"expires":"1h"}`))
	req.SetBasicAuth("admin", password)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create bob token: %d %s", w.Code, w.Body.String())
	}
	var created createdToken
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.User != "bob" || created.Name != "bob-legacy" || !strings.HasPrefix(created.Token, service.TokenPlainPrefix) {
		t.Fatalf("created token = %+v", created)
	}

	// The list is owner-scoped and never carries the hash or plaintext.
	req = httptest.NewRequest("GET", "http://lightstar/api/user/bob/token", nil)
	req.SetBasicAuth("admin", password)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("list bob tokens: %d %s", w.Code, w.Body.String())
	}
	items := tokenItems(t, w.Body.String())
	if len(items) != 1 || items[0].Id != created.Id {
		t.Fatalf("bob token list = %+v", items)
	}
	if strings.Contains(w.Body.String(), created.Token) || strings.Contains(w.Body.String(), "hash") {
		t.Fatalf("token list leaked secret material: %s", w.Body.String())
	}

	// Revoking through another owner's path must not work.
	req = httptest.NewRequest("DELETE", "http://lightstar/api/user/admin/token/"+created.Id, nil)
	req.SetBasicAuth("admin", password)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("delete through wrong owner: %d %s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest("DELETE", "http://lightstar/api/user/bob/token/"+created.Id, nil)
	req.SetBasicAuth("admin", password)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("delete bob token: %d %s", w.Code, w.Body.String())
	}
	req = httptest.NewRequest("DELETE", "http://lightstar/api/user/bob/token/"+created.Id, nil)
	req.SetBasicAuth("admin", password)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("second delete status = %d %s", w.Code, w.Body.String())
	}

	// Unauthenticated access is rejected with the v1 error envelope.
	req = httptest.NewRequest("GET", "http://lightstar/api/user/bob/token", nil)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated list status = %d %s", w.Code, w.Body.String())
	}
	if envelope := decodeError(t, w.Body.String()); envelope.Error.Code != "unauthorized" {
		t.Fatalf("unauthenticated error = %+v", envelope.Error)
	}
}

// A guest's token must not reach the administrator-only per-user token API.
// Guest-owned tokens may no longer carry the admin scope at all, and an allowed
// guest token is still authorized by its owner role for these endpoints.
func TestUserTokenEndpointsRequireAdmin(t *testing.T) {
	password := v1Fixture(t)
	router := tokenUserRouter()

	// The admin scope is reserved for administrator-owned tokens: a guest-owned
	// request is rejected before any token is stored.
	req := httptest.NewRequest("POST", "http://lightstar/api/v1/token",
		strings.NewReader(`{"name":"bob-admin-scope","user":"bob","scopes":["admin"]}`))
	req.SetBasicAuth("admin", password)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("guest admin-scope token = %d %s", w.Code, w.Body.String())
	}
	if envelope := decodeError(t, w.Body.String()); envelope.Error.Code != "invalid_token" {
		t.Fatalf("guest admin-scope error = %+v", envelope.Error)
	}

	req = httptest.NewRequest("POST", "http://lightstar/api/v1/token",
		strings.NewReader(`{"name":"bob-instance-read","user":"bob","scopes":["instance:r"]}`))
	req.SetBasicAuth("admin", password)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create bob token: %d %s", w.Code, w.Body.String())
	}
	var created createdToken
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}

	for _, target := range []string{
		"http://lightstar/api/user/bob/token",
		"http://lightstar/api/user/admin/token",
	} {
		req = httptest.NewRequest("GET", target, nil)
		req.Header.Set("Authorization", "Bearer "+created.Token)
		w = httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("guest token listed %s: %d %s", target, w.Code, w.Body.String())
		}
	}

	req = httptest.NewRequest("POST", "http://lightstar/api/user/bob/token",
		strings.NewReader(`{"name":"escalate"}`))
	req.Header.Set("Authorization", "Bearer "+created.Token)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("guest token created a token: %d %s", w.Code, w.Body.String())
	}

	// The token works as Bearer credentials, so revoking through the
	// administrator-only route is rejected before touching the token.
	req = httptest.NewRequest("DELETE", "http://lightstar/api/user/bob/token/"+created.Id, nil)
	req.Header.Set("Authorization", "Bearer "+created.Token)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("guest token revoked a token: %d %s", w.Code, w.Body.String())
	}

	// A guest session (Basic here) is rejected the same way.
	req = httptest.NewRequest("GET", "http://lightstar/api/user/bob/token", nil)
	req.SetBasicAuth("bob", "bob-secret")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("guest listed bob tokens: %d %s", w.Code, w.Body.String())
	}

	// The administrator still sees the token.
	req = httptest.NewRequest("GET", "http://lightstar/api/user/bob/token", nil)
	req.SetBasicAuth("admin", password)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("admin list bob tokens: %d %s", w.Code, w.Body.String())
	}
	if items := tokenItems(t, w.Body.String()); len(items) != 1 || items[0].Id != created.Id {
		t.Fatalf("bob token list = %+v", items)
	}
}

// Guest-owned tokens are limited to the three manager presets env-automation,
// owner-admin and cluster-read (plus fine scopes inside their union). The
// admin scope and cluster:rw are administrator-only: both token creation
// endpoints reject them for a guest owner, and a pre-existing guest token that
// carries them is rejected at authentication.
func TestGuestTokenOwnerScopePolicy(t *testing.T) {
	password := v1Fixture(t)
	router := mux.NewRouter()
	Token{Manager: true}.Router(router)
	User{Manager: true}.Router(router)

	call := func(token, method, target, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://lightstar"+target, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		} else {
			req.SetBasicAuth("admin", password)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	expectInvalid := func(w *httptest.ResponseRecorder, what string) {
		t.Helper()
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s = %d, want 422: %s", what, w.Code, w.Body.String())
		}
		envelope := decodeError(t, w.Body.String())
		if envelope.Error.Code != "invalid_token" || !strings.Contains(envelope.Error.Message, "guest-owned") {
			t.Fatalf("%s error = %+v", what, envelope.Error)
		}
	}

	// Allowed guest groups still create tokens owned by the guest account.
	for _, body := range []string{
		`{"name":"bob-ea","user":"bob","scopes":["env-automation"]}`,
		`{"name":"bob-oa","user":"bob","scopes":["owner-admin"]}`,
		`{"name":"bob-cr","user":"bob","scopes":["cluster-read"]}`,
		`{"name":"bob-fine","user":"bob","scopes":["catalog:r","catalog:rw","env:rw","image:r","image:rw","guest:rw","network:rw"]}`,
	} {
		w := call("", "POST", "/api/v1/token", body)
		if w.Code != http.StatusCreated {
			t.Fatalf("allowed guest token %s = %d %s", body, w.Code, w.Body.String())
		}
		created := decodeCreatedTokenGroups(t, w.Body.String())
		if created.User != "bob" {
			t.Fatalf("guest token owner = %q, want bob (%s)", created.User, body)
		}
	}

	// guest-owned cluster-write / cluster:rw / admin are rejected.
	for _, body := range []string{
		`{"name":"bob-cw","user":"bob","scopes":["cluster-write"]}`,
		`{"name":"bob-crw","user":"bob","scopes":["cluster:rw"]}`,
		`{"name":"bob-admin","user":"bob","scopes":["admin"]}`,
		`{"name":"bob-cr-admin","user":"bob","scopes":["cluster-read","admin"]}`,
		`{"name":"bob-cw-admin","user":"bob","scopes":["cluster-write","admin"]}`,
	} {
		expectInvalid(call("", "POST", "/api/v1/token", body), body)
	}

	// The per-user manager token endpoint applies the same owner policy.
	expectInvalid(call("", "POST", "/api/user/bob/token",
		`{"name":"bob-legacy-cw","scopes":["cluster-write"]}`), "per-user guest cluster-write")
	expectInvalid(call("", "POST", "/api/user/bob/token",
		`{"name":"bob-legacy-admin","scopes":["admin"]}`), "per-user guest admin scope")
	if w := call("", "POST", "/api/user/bob/token",
		`{"name":"bob-legacy-ok","scopes":["env-automation"]}`); w.Code != http.StatusCreated {
		t.Fatalf("per-user allowed guest token = %d %s", w.Code, w.Body.String())
	}

	// Administrator-owned tokens keep cluster-write and the admin scope.
	for _, body := range []string{
		`{"name":"admin-cw","scopes":["cluster-write"]}`,
		`{"name":"admin-admin","scopes":["admin"]}`,
	} {
		if w := call("", "POST", "/api/v1/token", body); w.Code != http.StatusCreated {
			t.Fatalf("admin token %s = %d %s", body, w.Code, w.Body.String())
		}
	}

	// A guest-owned token issued before the policy (or after a role change)
	// fails authentication even though it exists in the token store.
	for _, scopes := range [][]string{
		{service.ScopeClusterR, service.ScopeClusterRW},
		{service.ScopeAdmin},
		{service.ScopeCatalogRW, service.ScopeAdmin},
	} {
		created, plain, err := service.SERVICE.Tokens.Create("bob-legacy", "bob", scopes, time.Time{})
		if err != nil {
			t.Fatalf("store legacy guest token %v: %v", scopes, err)
		}
		if w := call(plain, "GET", "/api/v1/token/self", ""); w.Code != http.StatusUnauthorized {
			t.Fatalf("legacy guest token %v = %d, want 401: %s", scopes, w.Code, w.Body.String())
		}
		// A session derived from that token is invalidated as well.
		guest, exists := service.SERVICE.Users.Get("bob")
		if !exists {
			t.Fatal("bob user missing")
		}
		sess := &schema.Session{Uuid: "legacy-session", User: "bob", TokenId: created.Id}
		if applySessionToken(&guest, sess) {
			t.Fatalf("legacy guest token %v session still applies", scopes)
		}
	}

	// An allowed guest token still authenticates.
	_, allowedPlain, err := service.SERVICE.Tokens.Create("bob-allowed", "bob",
		[]string{service.ScopeClusterR, service.ScopeCatalogR, service.ScopeEnvRW}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if w := call(allowedPlain, "GET", "/api/v1/token/self", ""); w.Code != http.StatusOK {
		t.Fatalf("allowed guest token = %d %s", w.Code, w.Body.String())
	}

	// HasScope defense in depth: a guest token never receives the admin or
	// cluster-writer capabilities, and the admin scope grants nothing to it.
	guestAdmin := schema.User{Name: "bob", Type: "guest", Token: "legacy",
		Scopes: []string{service.ScopeAdmin}}
	for _, scope := range []string{
		service.ScopeAdmin, service.ScopeClusterRW, service.ScopeClusterR,
		service.ScopeCatalogR, service.ScopeCatalogRW, service.ScopeEnvRW,
		service.ScopeImageR, service.ScopeImageRW, service.ScopeGuestRW,
		service.ScopeNetworkRW,
	} {
		if HasScope(guestAdmin, scope) {
			t.Fatalf("guest admin-scope token granted %q", scope)
		}
	}
	guestClusterWrite := schema.User{Name: "bob", Type: "guest", Token: "legacy",
		Scopes: []string{service.ScopeClusterR, service.ScopeClusterRW}}
	if HasScope(guestClusterWrite, service.ScopeClusterRW) {
		t.Fatal("guest cluster-write token granted cluster:rw")
	}
	if !HasScope(guestClusterWrite, service.ScopeClusterR) {
		t.Fatal("guest cluster-write token lost cluster:r")
	}
	adminToken := schema.User{Name: "admin", Type: "admin", Token: "admin",
		Scopes: []string{service.ScopeAdmin}}
	if !HasScope(adminToken, service.ScopeClusterRW) || !HasScope(adminToken, service.ScopeAdmin) {
		t.Fatal("admin-owned admin token lost its grant")
	}
}

// Deleting an account must revoke every API token it owns, so a deleted
// account cannot keep working credentials.
func TestDeleteUserRevokesTokens(t *testing.T) {
	password := v1Fixture(t)
	router := tokenUserRouter()

	req := httptest.NewRequest("POST", "http://lightstar/api/v1/token",
		strings.NewReader(`{"name":"bob-ci","user":"bob","scopes":["instance:rw"]}`))
	req.SetBasicAuth("admin", password)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create bob token: %d %s", w.Code, w.Body.String())
	}
	var created createdToken
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}

	// The token authenticates before the account is deleted.
	req = httptest.NewRequest("GET", "http://lightstar/api/v1/health", nil)
	req.Header.Set("Authorization", "Bearer "+created.Token)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("token before deletion: %d %s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest("DELETE", "http://lightstar/api/user/bob", nil)
	req.SetBasicAuth("admin", password)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("delete bob: %d %s", w.Code, w.Body.String())
	}

	if items := service.SERVICE.Tokens.List("bob"); len(items) != 0 {
		t.Fatalf("bob tokens survived account deletion: %+v", items)
	}
	if _, ok := service.SERVICE.Tokens.GetByID(created.Id); ok {
		t.Fatal("deleted account token still resolves by id")
	}
	req = httptest.NewRequest("GET", "http://lightstar/api/v1/health", nil)
	req.Header.Set("Authorization", "Bearer "+created.Token)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("deleted account token accepted: %d %s", w.Code, w.Body.String())
	}
}

// createdTokenGroups is the create response of the v1 token API, including the
// derived permission groups.
type createdTokenGroups struct {
	Id     string   `json:"id"`
	Name   string   `json:"name"`
	User   string   `json:"user"`
	Token  string   `json:"token"`
	Scopes []string `json:"scopes"`
	Groups []string `json:"groups"`
}

func decodeCreatedTokenGroups(t *testing.T, body string) createdTokenGroups {
	t.Helper()
	var created createdTokenGroups
	if err := json.Unmarshal([]byte(body), &created); err != nil {
		t.Fatalf("invalid token create response %q: %s", body, err)
	}
	return created
}

func createTokenAsAdmin(t *testing.T, router *mux.Router, password, body string) createdTokenGroups {
	t.Helper()
	req := httptest.NewRequest("POST", "http://lightstar/api/v1/token", strings.NewReader(body))
	req.SetBasicAuth("admin", password)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create token: %d %s", w.Code, w.Body.String())
	}
	return decodeCreatedTokenGroups(t, w.Body.String())
}

func bearerTokenRequest(method, target, token, body string) *http.Request {
	var reader *strings.Reader
	if body != "" {
		reader = strings.NewReader(body)
	} else {
		reader = strings.NewReader("")
	}
	req := httptest.NewRequest(method, target, reader)
	req.Header.Set("Authorization", "Bearer "+token)
	return req
}

// The four permission groups are presets: create/list/self report the expanded
// fine scopes plus the matching group names.
func TestTokenPermissionGroupsAPI(t *testing.T) {
	password := v1Fixture(t)
	router := v1Router()

	created := createTokenAsAdmin(t, router, password, `{"name":"group-ci","scopes":["instance-read","catalog-read"]}`)
	assertGroupStrings(t, "create scopes", created.Scopes,
		[]string{service.ScopeInstanceR, service.ScopeTemplateR, service.ScopeImageR, service.ScopeSecretR})
	assertGroupStrings(t, "create groups", created.Groups, []string{service.GroupInstanceRead, service.GroupCatalogRead})
	if !strings.HasPrefix(created.Token, service.TokenPlainPrefix) {
		t.Fatalf("plaintext token = %q", created.Token)
	}

	// The list reports the same derived groups (and still no hash/plaintext).
	req := httptest.NewRequest("GET", "http://lightstar/api/v1/token?user=admin", nil)
	req.SetBasicAuth("admin", password)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("list tokens: %d %s", w.Code, w.Body.String())
	}
	var listed *listedToken
	for _, item := range tokenItems(t, w.Body.String()) {
		if item.Id == created.Id {
			copy := item
			listed = &copy
		}
	}
	if listed == nil {
		t.Fatal("created token missing from the list")
	}
	assertGroupStrings(t, "list scopes", listed.Scopes,
		[]string{service.ScopeInstanceR, service.ScopeTemplateR, service.ScopeImageR, service.ScopeSecretR})
	assertGroupStrings(t, "list groups", listed.Groups, []string{service.GroupInstanceRead, service.GroupCatalogRead})
	if strings.Contains(w.Body.String(), created.Token) || strings.Contains(w.Body.String(), "hash") {
		t.Fatalf("token list leaked secret material: %s", w.Body.String())
	}

	// self describes the calling token, including its groups.
	req = bearerTokenRequest("GET", "http://lightstar/api/v1/token/self", created.Token, "")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("token self: %d %s", w.Code, w.Body.String())
	}
	var self listedToken
	if err := json.Unmarshal(w.Body.Bytes(), &self); err != nil {
		t.Fatal(err)
	}
	assertGroupStrings(t, "self scopes", self.Scopes,
		[]string{service.ScopeInstanceR, service.ScopeTemplateR, service.ScopeImageR, service.ScopeSecretR})
	assertGroupStrings(t, "self groups", self.Groups, []string{service.GroupInstanceRead, service.GroupCatalogRead})

	// The legacy user-manager create path reports groups the same way.
	userRouter := tokenUserRouter()
	req = httptest.NewRequest("POST", "http://lightstar/api/user/bob/token",
		strings.NewReader(`{"name":"bob-groups","scopes":["instance-write","catalog-read"]}`))
	req.SetBasicAuth("admin", password)
	w = httptest.NewRecorder()
	userRouter.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create bob token: %d %s", w.Code, w.Body.String())
	}
	bobToken := decodeCreatedTokenGroups(t, w.Body.String())
	if bobToken.User != "bob" {
		t.Fatalf("bob token owner = %q", bobToken.User)
	}
	assertGroupStrings(t, "bob scopes", bobToken.Scopes,
		[]string{service.ScopeInstanceRW, service.ScopeTemplateR, service.ScopeImageR, service.ScopeSecretR})
	assertGroupStrings(t, "bob groups", bobToken.Groups, []string{service.GroupInstanceWrite, service.GroupCatalogRead})

	// A token created with fine scopes still reports the matching preset.
	fine := createTokenAsAdmin(t, router, password, `{"name":"fine-only","scopes":["instance:rw"]}`)
	assertGroupStrings(t, "fine scopes", fine.Scopes, []string{service.ScopeInstanceRW})
	assertGroupStrings(t, "fine groups", fine.Groups, []string{service.GroupInstanceWrite})

	// The pre-rename identifiers are still accepted for compatibility, but the
	// response reports the canonical capability names.
	legacy := createTokenAsAdmin(t, router, password,
		`{"name":"legacy-groups","scopes":["ci-read","admin-write"]}`)
	assertGroupStrings(t, "legacy scopes", legacy.Scopes,
		[]string{service.ScopeInstanceR, service.ScopeTemplateRW, service.ScopeImageRW, service.ScopeSecretRW})
	assertGroupStrings(t, "legacy groups", legacy.Groups,
		[]string{service.GroupInstanceRead, service.GroupCatalogWrite})
}

func assertGroupStrings(t *testing.T, label string, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s = %v, want %v", label, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s = %v, want %v", label, got, want)
		}
	}
}

// A guest-owned token is authorized by its scopes on the v1 catalog/secret
// endpoints: catalog-read/catalog-write tokens work without the guest account
// having the administrator role, while ci-* tokens stay denied and password
// guests still need the admin role.
func TestTokenScopeAuthorizesCatalogAndSecrets(t *testing.T) {
	password := v1Fixture(t)
	router := v1Router()

	adminWrite := createTokenAsAdmin(t, router, password,
		`{"name":"bob-catalog-write","user":"bob","scopes":["catalog-write"]}`)
	if adminWrite.User != "bob" {
		t.Fatalf("catalog-write token owner = %q", adminWrite.User)
	}
	adminRead := createTokenAsAdmin(t, router, password,
		`{"name":"bob-catalog-read","user":"bob","scopes":["catalog-read"]}`)
	ciWrite := createTokenAsAdmin(t, router, password,
		`{"name":"bob-instance-write","user":"bob","scopes":["instance-write"]}`)

	serve := func(req *http.Request) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	// Reading deploy keys is granted by catalog-read/catalog-write scopes even for
	// a guest-owned token.
	for _, token := range []createdTokenGroups{adminRead, adminWrite} {
		w := serve(bearerTokenRequest("GET", "http://lightstar/api/v1/secret", token.Token, ""))
		if w.Code != http.StatusOK {
			t.Fatalf("%s could not list secrets: %d %s", token.Name, w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "items") {
			t.Fatalf("secret list = %s", w.Body.String())
		}
	}

	// catalog-write can reach template creation; validation (not authorization)
	// rejects the empty body.
	w := serve(bearerTokenRequest("POST", "http://lightstar/api/v1/template", adminWrite.Token, `{}`))
	if w.Code == http.StatusForbidden {
		t.Fatalf("catalog-write token was denied template creation: %d %s", w.Code, w.Body.String())
	}
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("template create status = %d %s", w.Code, w.Body.String())
	}
	if envelope := decodeError(t, w.Body.String()); envelope.Error.Code != "invalid_name" {
		t.Fatalf("template create error = %+v", envelope.Error)
	}

	// Catalog reads stay open to every authenticated identity.
	for _, token := range []createdTokenGroups{adminRead, adminWrite, ciWrite} {
		w := serve(bearerTokenRequest("GET", "http://lightstar/api/v1/image", token.Token, ""))
		if w.Code != http.StatusOK {
			t.Fatalf("%s could not list images: %d %s", token.Name, w.Code, w.Body.String())
		}
	}

	// ci-* tokens do not gain catalog administration or secret access.
	for _, token := range []createdTokenGroups{ciWrite} {
		w := serve(bearerTokenRequest("GET", "http://lightstar/api/v1/secret", token.Token, ""))
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s listed secrets: %d %s", token.Name, w.Code, w.Body.String())
		}
		if envelope := decodeError(t, w.Body.String()); envelope.Error.Code != "forbidden" {
			t.Fatalf("instance-write secret error = %+v", envelope.Error)
		}
		w = serve(bearerTokenRequest("POST", "http://lightstar/api/v1/template", token.Token, `{}`))
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s created a template: %d %s", token.Name, w.Code, w.Body.String())
		}
	}

	// catalog-read may read secrets but must not write the catalog.
	w = serve(bearerTokenRequest("POST", "http://lightstar/api/v1/template", adminRead.Token, `{}`))
	if w.Code != http.StatusForbidden {
		t.Fatalf("catalog-read created a template: %d %s", w.Code, w.Body.String())
	}

	// Non-token guests keep requiring the administrator role, and admin
	// password sessions are unchanged.
	guest := httptest.NewRequest("GET", "http://lightstar/api/v1/secret", nil)
	guest.SetBasicAuth("bob", "bob-secret")
	if w := serve(guest); w.Code != http.StatusForbidden {
		t.Fatalf("guest Basic listed secrets: %d %s", w.Code, w.Body.String())
	}
	guest = httptest.NewRequest("POST", "http://lightstar/api/v1/template", strings.NewReader(`{}`))
	guest.SetBasicAuth("bob", "bob-secret")
	if w := serve(guest); w.Code != http.StatusForbidden {
		t.Fatalf("guest Basic created a template: %d %s", w.Code, w.Body.String())
	}
	admin := httptest.NewRequest("GET", "http://lightstar/api/v1/secret", nil)
	admin.SetBasicAuth("admin", password)
	if w := serve(admin); w.Code != http.StatusOK {
		t.Fatalf("admin Basic could not list secrets: %d %s", w.Code, w.Body.String())
	}
}

// The legacy user manager authorizes token identities by admin scope as well as
// by the admin owner role. Password sessions are not scope limited; admin-owned
// tokens without the admin scope keep the historical plain / JSON error shapes
// and cannot mint tokens; guest-owned admin-scope tokens stay denied by role.
func TestLegacyUserTokenScopeRequiresAdminScope(t *testing.T) {
	password := v1Fixture(t)
	creator := v1Router()
	narrow := createToken(t, creator, password, `{"name":"narrow-admin-owner","scopes":["instance:r"]}`)
	full := createToken(t, creator, password, `{"name":"full-admin-owner","scopes":["admin"]}`)
	router := tokenUserRouter()

	serve := func(method, target, token, body string) *httptest.ResponseRecorder {
		var req *http.Request
		if body == "" {
			req = httptest.NewRequest(method, target, nil)
		} else {
			req = httptest.NewRequest(method, target, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	// /api/user keeps its plain-text denial for a token without admin scope.
	w := serve("GET", "http://lightstar/api/user", narrow.Token, "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("narrow token GET /api/user = %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "administrator access required") ||
		strings.Contains(w.Body.String(), `"error"`) {
		t.Fatalf("narrow token /api/user error shape changed: %s", w.Body.String())
	}

	// The token manager keeps the v1 JSON envelope and denies before creating.
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{"GET", "http://lightstar/api/user/bob/token", ""},
		{"POST", "http://lightstar/api/user/bob/token", `{"name":"narrow-escalate","scopes":["admin"]}`},
		{"DELETE", "http://lightstar/api/user/bob/token/t-1", ""},
	} {
		w = serve(tc.method, tc.path, narrow.Token, tc.body)
		if w.Code != http.StatusForbidden {
			t.Fatalf("narrow token %s %s = %d %s", tc.method, tc.path, w.Code, w.Body.String())
		}
		if envelope := decodeError(t, w.Body.String()); envelope.Error.Code != "forbidden" {
			t.Fatalf("narrow token %s %s error = %+v", tc.method, tc.path, envelope.Error)
		}
	}
	for _, item := range service.SERVICE.Tokens.List("bob") {
		if item.Name == "narrow-escalate" {
			t.Fatal("narrow token created an admin-scope token")
		}
	}

	// An administrator-owned admin-scope token may still manage users/tokens.
	w = serve("GET", "http://lightstar/api/user", full.Token, "")
	if w.Code != http.StatusOK {
		t.Fatalf("admin-scope token GET /api/user = %d %s", w.Code, w.Body.String())
	}
	w = serve("GET", "http://lightstar/api/user/bob/token", full.Token, "")
	if w.Code != http.StatusOK {
		t.Fatalf("admin-scope token GET /api/user/bob/token = %d %s", w.Code, w.Body.String())
	}
	w = serve("POST", "http://lightstar/api/user/bob/token", full.Token,
		`{"name":"full-created","scopes":["instance:r"]}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("admin-scope token create = %d %s", w.Code, w.Body.String())
	}

	// An admin session remains unconstrained by token scopes.
	admin := httptest.NewRequest("GET", "http://lightstar/api/user", nil)
	admin.SetBasicAuth("admin", password)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, admin)
	if w.Code != http.StatusOK {
		t.Fatalf("admin session GET /api/user = %d %s", w.Code, w.Body.String())
	}
}
