package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
)

// Token manages API tokens used by automation.
type Token struct{}

func (Token) Router(router *mux.Router) {
	router.HandleFunc("/api/v1/token", Token{}.Post).Methods("POST")
	router.HandleFunc("/api/v1/token", Token{}.List).Methods("GET")
	router.HandleFunc("/api/v1/token/self", Token{}.Self).Methods("GET")
	router.HandleFunc("/api/v1/token/{id}", Token{}.Delete).Methods("DELETE")
}

type tokenRequest struct {
	Name    string   `json:"name"`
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

// Post creates a token. The plaintext value is returned exactly once.
func (Token) Post(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	if !IsAdmin(user) || !HasScope(user, service.ScopeAdmin) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "administrator role and admin scope required")
		return
	}
	body := tokenRequest{}
	if err := GetData(r, &body); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	expires, err := parseTokenExpiry(body.Expires)
	if err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_expires", err.Error())
		return
	}
	token, plain, err := service.SERVICE.Tokens.Create(body.Name, user.Name, body.Scopes, expires)
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_token", err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	ResponseJson(w, struct {
		Id        string   `json:"id"`
		Name      string   `json:"name"`
		User      string   `json:"user"`
		Token     string   `json:"token"`
		Scopes    []string `json:"scopes"`
		CreatedAt string   `json:"createdAt"`
		Expires   string   `json:"expires,omitempty"`
	}{
		Id:        token.Id,
		Name:      token.Name,
		User:      token.User,
		Token:     plain,
		Scopes:    token.Scopes,
		CreatedAt: token.CreatedAt,
		Expires:   token.Expires,
	})
}

// List returns token metadata. Administrators see every token, other users
// only their own.
func (Token) List(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	if !IsAdmin(user) || !HasScope(user, service.ScopeAdmin) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "administrator role and admin scope required")
		return
	}
	items := service.SERVICE.Tokens.List("")
	ResponseJson(w, struct {
		Items []schema.ListToken `json:"items"`
		Total int                `json:"total"`
	}{Items: items, Total: len(items)})
}

// Self describes the calling API token: name, owner, scopes and expiry. It is
// the only token endpoint a non-admin token can read, so a CI job can check
// what it is allowed to do without an administrator round trip.
func (Token) Self(w http.ResponseWriter, r *http.Request) {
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
	token := schema.ListToken{Name: user.Token, User: user.Name, Scopes: append([]string{}, user.Scopes...)}
	if service.SERVICE.Tokens != nil {
		for _, item := range service.SERVICE.Tokens.List(user.Name) {
			if item.Name == user.Token {
				token = item
				break
			}
		}
	}
	ResponseJson(w, token)
}

// Delete revokes a token by id.
func (Token) Delete(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	id, ok := GetArg(r, "id")
	if !ok || id == "" {
		ErrorJson(w, http.StatusBadRequest, "invalid_id", "token id is required")
		return
	}
	if !IsAdmin(user) || !HasScope(user, service.ScopeAdmin) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "administrator role and admin scope required")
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
