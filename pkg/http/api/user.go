package api

import (
	"net/http"
	"sort"

	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
)

type User struct {
	Manager bool
}

type Password struct {
	Old string `json:"old"`
	New string `json:"new"`
}

func (u User) Router(router *mux.Router) {
	router.HandleFunc("/api/me", u.Me).Methods("GET")
	router.HandleFunc("/api/user", u.Get).Methods("GET")
	router.HandleFunc("/api/user", u.Post).Methods("POST")
	router.HandleFunc("/api/user/{name}", u.Edit).Methods("PUT")
	router.HandleFunc("/api/user/{name}/password", u.Put).Methods("PUT")
	router.HandleFunc("/api/user/{name}", u.Delete).Methods("DELETE")
	router.HandleFunc("/api/user/{name}/token", u.TokenList).Methods("GET")
	router.HandleFunc("/api/user/{name}/token", u.TokenPost).Methods("POST")
	router.HandleFunc("/api/user/{name}/token/{id}", u.TokenDelete).Methods("DELETE")
}

func userAdmin(w http.ResponseWriter, r *http.Request) bool {
	user, ok := GetUser(r)
	// User management is administrator-only. Token identities additionally
	// need the admin scope: HasScope is true for sessions (user.Token == ""),
	// so administrator sessions are unchanged, while an administrator-owned
	// token with only a resource scope cannot manage users. A guest-owned
	// token stays denied by the role check.
	if !ok || user.Type != "admin" || !HasScope(user, service.ScopeAdmin) {
		http.Error(w, "administrator access required", http.StatusForbidden)
		return false
	}
	return true
}

// userTokenAdmin authorizes the per-user token endpoints, which are new API
// surface and therefore use the v1 error envelope. Like userAdmin, a token
// identity needs the admin scope in addition to an admin owner; an admin
// session is not scope limited.
func userTokenAdmin(w http.ResponseWriter, r *http.Request) bool {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return false
	}
	if user.Type != "admin" || !HasScope(user, service.ScopeAdmin) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "administrator access required")
		return false
	}
	return true
}

func (u User) Me(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		http.Error(w, "Authorization Required", http.StatusUnauthorized)
		return
	}
	ResponseJson(w, service.PublicUser(user))
}

func (u User) Get(w http.ResponseWriter, r *http.Request) {
	if !userAdmin(w, r) {
		return
	}
	users := schema.ListUser{Items: make([]schema.User, 0)}
	for user := range service.SERVICE.Users.List() {
		users.Items = append(users.Items, *user)
	}
	sort.Slice(users.Items, func(i, j int) bool {
		return users.Items[i].Name < users.Items[j].Name
	})
	users.Metadata.Size = len(users.Items)
	users.Metadata.Total = len(users.Items)
	ResponseJson(w, users)
}

func (u User) Post(w http.ResponseWriter, r *http.Request) {
	if !userAdmin(w, r) {
		return
	}
	data := &schema.User{}
	r.Body = http.MaxBytesReader(w, r.Body, 65536)
	if err := GetData(r, data); err != nil {
		http.Error(w, "invalid user request", http.StatusBadRequest)
		return
	}
	if data.Type != "" && data.Type != "admin" && data.Type != "guest" {
		http.Error(w, "role must be admin or guest", http.StatusBadRequest)
		return
	}
	if err := service.SERVICE.Users.Add(data); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ResponseMsg(w, 0, "success")
}

func (u User) Edit(w http.ResponseWriter, r *http.Request) {
	if !userAdmin(w, r) {
		return
	}
	name, _ := GetArg(r, "name")
	var data struct {
		Type      string    `json:"type"`
		Instances *[]string `json:"instances"`
		Password  string    `json:"password"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 65536)
	if err := GetData(r, &data); err != nil {
		http.Error(w, "invalid user request", http.StatusBadRequest)
		return
	}
	actor, _ := GetUser(r)
	if actor.Name == name && data.Type != "" && data.Type != "admin" {
		http.Error(w, "cannot demote your own account", http.StatusConflict)
		return
	}
	var instances []string
	if data.Instances != nil {
		instances = *data.Instances
	}
	if err := service.SERVICE.Users.Update(name, data.Type, instances, data.Password); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ResponseMsg(w, 0, "success")
}

func (u User) Put(w http.ResponseWriter, r *http.Request) {
	name, _ := GetArg(r, "name")
	actor, ok := GetUser(r)
	if !ok || actor.Name != name {
		http.Error(w, "can only change your own password", http.StatusForbidden)
		return
	}
	data := &Password{}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := GetData(r, data); err != nil {
		http.Error(w, "invalid password request", http.StatusBadRequest)
		return
	}
	if data.New == "" {
		http.Error(w, "password is required", http.StatusBadRequest)
		return
	}
	if err := service.SERVICE.Users.SetPass(name, data.Old, data.New); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ResponseMsg(w, 0, "success")
}

func (u User) Delete(w http.ResponseWriter, r *http.Request) {
	if !userAdmin(w, r) {
		return
	}
	name, _ := GetArg(r, "name")
	actor, _ := GetUser(r)
	if name == actor.Name {
		http.Error(w, "cannot delete your own account", http.StatusConflict)
		return
	}
	if err := service.SERVICE.Users.Del(name); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// Remove every credential a deleted account may still hold; the user is
	// already gone, so a token store failure must not undo the deletion.
	if tokens := service.SERVICE.Tokens; tokens != nil {
		if count, err := tokens.DelByUser(name); err != nil {
			libstar.Warn("User.Delete tokens for %s: %s", name, err)
		} else if count > 0 {
			libstar.Info("User.Delete %s: revoked %d tokens", name, count)
		}
	}
	// A deleted account's per-account Codex auth must not linger and be reused
	// if the name is later recreated.
	if auths := service.SERVICE.CatalogAuths; auths != nil {
		if err := auths.DeleteOwner(name); err != nil {
			libstar.Warn("User.Delete catalog auth for %s: %s", name, err)
		}
	}
	ResponseMsg(w, 0, "success")
}

// TokenList returns the tokens owned by one user. It is administrator only.
func (u User) TokenList(w http.ResponseWriter, r *http.Request) {
	if !userTokenAdmin(w, r) {
		return
	}
	name, _ := GetArg(r, "name")
	if _, ok := service.SERVICE.Users.Get(name); !ok {
		ErrorJson(w, http.StatusNotFound, "not_found", "user not found")
		return
	}
	if !tokenStoreReady(w) {
		return
	}
	writeTokenList(w, service.SERVICE.Tokens.List(name))
}

// TokenPost creates a token for one user. The plaintext value is returned once.
func (u User) TokenPost(w http.ResponseWriter, r *http.Request) {
	if !userTokenAdmin(w, r) {
		return
	}
	name, _ := GetArg(r, "name")
	target, ok := service.SERVICE.Users.Get(name)
	if !ok {
		ErrorJson(w, http.StatusNotFound, "not_found", "user not found")
		return
	}
	body, expires, ok := decodeTokenRequest(w, r, u.Manager)
	if !ok {
		return
	}
	if err := service.ValidateTokenScopesForOwner(target.Type, body.Scopes); err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_token", err.Error())
		return
	}
	_ = createAPIToken(w, body, name, expires)
}

// TokenDelete revokes one token owned by the named user.
func (u User) TokenDelete(w http.ResponseWriter, r *http.Request) {
	if !userTokenAdmin(w, r) {
		return
	}
	name, _ := GetArg(r, "name")
	id, ok := GetArg(r, "id")
	if !ok || id == "" {
		ErrorJson(w, http.StatusBadRequest, "invalid_id", "token id is required")
		return
	}
	if !tokenStoreReady(w) {
		return
	}
	owned := false
	for _, item := range service.SERVICE.Tokens.List(name) {
		if item.Id == id {
			owned = true
			break
		}
	}
	if !owned {
		ErrorJson(w, http.StatusNotFound, "not_found", "token not found")
		return
	}
	deleted, err := service.SERVICE.Tokens.Del(id)
	if err != nil {
		ErrorJson(w, http.StatusInternalServerError, "token_store", err.Error())
		return
	}
	if !deleted {
		ErrorJson(w, http.StatusNotFound, "not_found", "token not found")
		return
	}
	ResponseJson(w, map[string]string{"message": "revoked"})
}
