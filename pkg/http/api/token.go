package api

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
)

// Token manages API tokens. Manager selects PolarStar's scope set and defaults.
type Token struct {
	Manager bool
}

func (t Token) Router(router *mux.Router) {
	router.HandleFunc("/api/v1/token", t.Post).Methods("POST")
	router.HandleFunc("/api/v1/token", t.List).Methods("GET")
	router.HandleFunc("/api/v1/token/self", t.Self).Methods("GET")
	router.HandleFunc("/api/v1/token/{id}", t.Delete).Methods("DELETE")
}

type tokenRequest struct {
	Name    string   `json:"name"`
	User    string   `json:"user"` // optional owner; defaults to the caller
	Scopes  []string `json:"scopes"`
	Expires string   `json:"expires"` // Go duration (168h) or RFC3339
}

func parseTokenExpiry(value string) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, nil
	}
	if duration, err := time.ParseDuration(value); err == nil {
		return time.Now().Add(duration), nil
	}
	if at, err := time.Parse(time.RFC3339, value); err == nil {
		return at, nil
	}
	return time.Time{}, &time.ParseError{Layout: "duration or RFC3339", Value: value}
}

// decodeTokenRequest parses and validates a token creation body. It writes the
// v1 error envelope and reports false when the request is invalid.
func decodeTokenRequest(w http.ResponseWriter, r *http.Request, manager bool) (tokenRequest, time.Time, bool) {
	body := tokenRequest{}
	if err := GetData(r, &body); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return tokenRequest{}, time.Time{}, false
	}
	expires, err := parseTokenExpiry(body.Expires)
	if err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_expires", err.Error())
		return tokenRequest{}, time.Time{}, false
	}
	body.Scopes, err = service.NormalizeScopesForRole(body.Scopes, manager)
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_token", err.Error())
		return tokenRequest{}, time.Time{}, false
	}
	return body, expires, true
}

// tokenStoreReady reports whether the token store is available, writing the v1
// error envelope when it is not.
func tokenStoreReady(w http.ResponseWriter) bool {
	if service.SERVICE.Tokens == nil {
		ErrorJson(w, http.StatusInternalServerError, "token_store", "token store unavailable")
		return false
	}
	return true
}

// tokenCaller classifies the caller's token-management authority. An
// administrator identity (admin session, or an admin-owned token with the admin
// scope) may manage every token. On the PolarStar manager only, a guest account
// (password session or guest-owned token) may manage tokens owned by itself.
// The node listener keeps token management administrator-only. The returned
// bools are admin, guestSelf and ok; ok=false means an error envelope was
// written.
func tokenCaller(w http.ResponseWriter, r *http.Request, manager bool) (user schema.User, admin, guestSelf, ok bool) {
	user, ok = GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return schema.User{}, false, false, false
	}
	if IsAdmin(user) && HasScope(user, service.ScopeAdmin) {
		return user, true, false, true
	}
	if manager && !IsAdmin(user) && user.Type == "guest" {
		return user, false, true, true
	}
	ErrorJson(w, http.StatusForbidden, "forbidden", "administrator role and admin scope required")
	return schema.User{}, false, false, false
}

// validateGuestTokenSubset keeps a guest token from minting a token with scopes
// it does not already hold. A guest password session (user.Token == "") may
// still mint any scope allowed for a guest-owned token; ValidateTokenScopesForOwner
// rejects admin and cluster:rw for the guest account.
func validateGuestTokenSubset(caller schema.User, requested []string) error {
	if caller.Token == "" {
		return nil
	}
	held := make(map[string]struct{}, len(caller.Scopes))
	for _, scope := range caller.Scopes {
		held[scope] = struct{}{}
	}
	for _, scope := range requested {
		if _, ok := held[scope]; !ok {
			return fmt.Errorf("guest tokens may only create tokens whose scopes are a subset of the caller's scopes (missing %s)", scope)
		}
	}
	return nil
}

// createAPIToken creates a token owned by owner and writes the 201 response. The
// plaintext value is returned exactly once; a v1 error envelope is written on
// failure.
func createAPIToken(w http.ResponseWriter, body tokenRequest, owner string, expires time.Time) bool {
	if !tokenStoreReady(w) {
		return false
	}
	token, plain, err := service.SERVICE.Tokens.Create(body.Name, owner, body.Scopes, expires)
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_token", err.Error())
		return false
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	ResponseJson(w, struct {
		Id        string   `json:"id"`
		Name      string   `json:"name"`
		User      string   `json:"user"`
		Token     string   `json:"token"`
		Scopes    []string `json:"scopes"`
		Groups    []string `json:"groups,omitempty"`
		CreatedAt string   `json:"createdAt"`
		Expires   string   `json:"expires,omitempty"`
	}{
		Id:        token.Id,
		Name:      token.Name,
		User:      token.User,
		Token:     plain,
		Scopes:    token.Scopes,
		Groups:    service.GroupsForScopes(token.Scopes),
		CreatedAt: token.CreatedAt,
		Expires:   token.Expires,
	})
	return true
}

// writeTokenList writes the token metadata list response.
func writeTokenList(w http.ResponseWriter, items []schema.ListToken) {
	ResponseJson(w, struct {
		Items []schema.ListToken `json:"items"`
		Total int                `json:"total"`
	}{Items: items, Total: len(items)})
}

// Post creates a token. The plaintext value is returned exactly once.
func (t Token) Post(w http.ResponseWriter, r *http.Request) {
	user, admin, guestSelf, ok := tokenCaller(w, r, t.Manager)
	if !ok {
		return
	}
	body, expires, ok := decodeTokenRequest(w, r, t.Manager)
	if !ok {
		return
	}
	owner := user.Name
	ownerType := user.Type
	if requested := strings.TrimSpace(body.User); requested != "" {
		if !admin {
			if requested != user.Name {
				ErrorJson(w, http.StatusForbidden, "forbidden",
					"guests may only create tokens for their own account")
				return
			}
		} else {
			target, exists := service.SERVICE.Users.Get(requested)
			if !exists {
				ErrorJson(w, http.StatusUnprocessableEntity, "unknown_user", "token owner does not exist")
				return
			}
			owner = requested
			ownerType = target.Type
		}
	}
	if err := service.ValidateTokenScopesForOwner(ownerType, body.Scopes); err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_token", err.Error())
		return
	}
	if guestSelf {
		if err := validateGuestTokenSubset(user, body.Scopes); err != nil {
			ErrorJson(w, http.StatusForbidden, "forbidden", err.Error())
			return
		}
	}
	_ = createAPIToken(w, body, owner, expires)
}

// List returns token metadata. Administrators see every token (an optional
// ?user= filter narrows the result to one owner). On the PolarStar manager a
// guest password session or guest-owned token sees only its own tokens; a guest
// cannot select another account with ?user=.
func (t Token) List(w http.ResponseWriter, r *http.Request) {
	user, admin, guestSelf, ok := tokenCaller(w, r, t.Manager)
	if !ok {
		return
	}
	if !tokenStoreReady(w) {
		return
	}
	requested := strings.TrimSpace(GetQueryOne(r, "user"))
	if !admin && guestSelf {
		if requested != "" && requested != user.Name {
			ErrorJson(w, http.StatusForbidden, "forbidden",
				"guests may only list tokens for their own account")
			return
		}
		writeTokenList(w, service.SERVICE.Tokens.List(user.Name))
		return
	}
	writeTokenList(w, service.SERVICE.Tokens.List(requested))
}

// Self describes the calling API token: name, owner, scopes and expiry. It is
// the only token endpoint a non-admin token can read, so a CI job can check
// what it is allowed to do without an administrator round trip.
func (t Token) Self(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	if user.Token == "" {
		ErrorJson(w, http.StatusBadRequest, "not_a_token",
			"this endpoint needs bearer token authentication")
		return
	}
	// Prefer the groups attached during authentication and let the stored token
	// metadata (whose listing derives groups) win when it is available.
	token := schema.ListToken{
		Name:   user.Token,
		User:   user.Name,
		Scopes: append([]string{}, user.Scopes...),
		Groups: append([]string{}, user.Groups...),
	}
	if service.SERVICE.Tokens != nil {
		// Match the authenticated token by id first: names are not unique (a
		// rotated service token can share its predecessor's name), and matching
		// by name alone would report the old scopes of the wrong token.
		for _, item := range service.SERVICE.Tokens.List(user.Name) {
			if user.TokenId != "" && item.Id == user.TokenId {
				token = item
				break
			}
			if user.TokenId == "" && item.Name == user.Token {
				token = item
				break
			}
		}
	}
	if len(token.Groups) == 0 {
		token.Groups = service.GroupsForScopes(token.Scopes)
	}
	ResponseJson(w, token)
}

// Delete revokes a token by id. A guest self-service caller may only revoke a
// token owned by its own account.
func (t Token) Delete(w http.ResponseWriter, r *http.Request) {
	user, admin, guestSelf, ok := tokenCaller(w, r, t.Manager)
	if !ok {
		return
	}
	id, ok := GetArg(r, "id")
	if !ok || id == "" {
		ErrorJson(w, http.StatusBadRequest, "invalid_id", "token id is required")
		return
	}
	if !tokenStoreReady(w) {
		return
	}
	if !admin && guestSelf {
		owned := false
		for _, item := range service.SERVICE.Tokens.List("") {
			if item.Id != id {
				continue
			}
			if item.User != user.Name {
				ErrorJson(w, http.StatusForbidden, "forbidden",
					"guests may only revoke tokens for their own account")
				return
			}
			owned = true
			break
		}
		if !owned {
			ErrorJson(w, http.StatusNotFound, "not_found", "token not found")
			return
		}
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
