package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
	"io/ioutil"
	"net/http"
	"path"
	"strings"
	"text/template"
	"time"
)

// CookieScopeCluster separates the PolarStar manager's browser session cookie
// from the node dashboard's cookie. Both listeners often run on the same host
// under different ports, and cookies ignore ports.
const CookieScopeCluster = "cluster"

type cookieScopeKey struct{}

// WithCookieScope records which listener is handling the request so session
// cookie names can be namespaced per dashboard.
func WithCookieScope(ctx context.Context, scope string) context.Context {
	return context.WithValue(ctx, cookieScopeKey{}, scope)
}

func sessionCookieNames(r *http.Request) (string, string) {
	if r != nil && r.Context().Value(cookieScopeKey{}) == CookieScopeCluster {
		return "polarstar_token", "polarstar_user"
	}
	return "token", "user"
}

func GetArg(r *http.Request, name string) (string, bool) {
	vars := mux.Vars(r)
	value, ok := vars[name]
	return value, ok
}

func GetData(r *http.Request, v interface{}) error {
	defer r.Body.Close()
	body, err := ioutil.ReadAll(r.Body)
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(body), v); err != nil {
		return err
	}
	return nil
}

func GetQueryOne(req *http.Request, name string) string {
	query := req.URL.Query()
	if values, ok := query[name]; ok {
		return values[0]
	}
	return ""
}

func ResponseJson(w http.ResponseWriter, v interface{}) {
	str, err := json.Marshal(v)
	if err == nil {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(str)
	} else {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func ResponseXML(w http.ResponseWriter, v string) {
	w.Header().Set("Content-Type", "application/xml")
	_, _ = w.Write([]byte(v))
}

func ResponseMsg(w http.ResponseWriter, code int, message string) {
	if code == 0 && message == "" {
		message = "success"
	}
	ret := struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}{
		Code:    code,
		Message: message,
	}
	ResponseJson(w, ret)
}

var pubDir = ""

func SetStatic(dir string) {
	pubDir = dir
}

func GetStatic() string {
	return pubDir
}

func GetFile(name string) string {
	return fmt.Sprintf("%s/%s", pubDir, name)
}

func ParseFiles(w http.ResponseWriter, name string, data interface{}) error {
	file := path.Base(name)
	tmpl, err := template.New(file).Funcs(template.FuncMap{
		"prettyBytes":  libstar.PrettyBytes,
		"prettyKBytes": libstar.PrettyKBytes,
		"prettySecs":   libstar.PrettySecs,
		"prettyPCI":    libstar.PrettyPCI,
		"prettyDrive":  libstar.PrettyDrive,
	}).ParseFiles(name)
	if err != nil {
		_, _ = fmt.Fprintf(w, "template.ParseFiles %s", err)
		return err
	}
	if err := tmpl.Execute(w, data); err != nil {
		_, _ = fmt.Fprintf(w, "template.ParseFiles %s", err)
		return err
	}
	return nil
}

// ErrorJson writes the v1 error envelope: {"error":{"code","message"}}.
func ErrorJson(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}{Error: struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}{Code: code, Message: message}})
}

// BearerToken returns the plaintext token from the Authorization header.
func BearerToken(req *http.Request) (string, bool) {
	header := strings.TrimSpace(req.Header.Get("Authorization"))
	if len(header) < len("Bearer ") || !strings.EqualFold(header[:len("Bearer ")], "Bearer ") {
		return "", false
	}
	value := strings.TrimSpace(header[len("Bearer "):])
	return value, value != ""
}

// HasScope reports whether the authenticated identity may use a v1 scope.
// Non-token identities (session or Basic) keep their existing role-based
// permissions, so they are not scope limited here. A write scope also covers
// its read counterpart (for example image:rw grants image:r).
func HasScope(user schema.User, scope string) bool {
	if user.Token == "" {
		return true
	}
	// A guest-owned token never gains the administrator or cluster-writer
	// capabilities, even if an older token in the store carries those scopes;
	// the admin scope grants nothing at all to a guest token.
	guestToken := user.Type == "guest"
	if guestToken && (scope == service.ScopeAdmin || scope == service.ScopeClusterRW) {
		return false
	}
	readCounterpart := ""
	if strings.HasSuffix(scope, ":r") {
		readCounterpart = strings.TrimSuffix(scope, ":r") + ":rw"
	}
	for _, granted := range user.Scopes {
		if granted == service.ScopeAdmin {
			if guestToken {
				continue
			}
			return true
		}
		if granted == scope || (readCounterpart != "" && granted == readCounterpart) {
			return true
		}
	}
	return false
}

// HasAnyScope reports whether the identity may use at least one of scopes.
func HasAnyScope(user schema.User, scopes ...string) bool {
	for _, scope := range scopes {
		if HasScope(user, scope) {
			return true
		}
	}
	return false
}

// IsAdmin reports whether the identity is an administrator.
func IsAdmin(user schema.User) bool {
	return user.Type == "admin"
}

// normalizeResourceOwner treats an empty legacy owner as the administrator
// account, matching the default owner used for records written before owner
// metadata existed.
func normalizeResourceOwner(owner string) string {
	return schema.NormalizeOwner(owner)
}

// AuthenticateTokenValue resolves a plaintext API token to its owner user and
// returns the matching token metadata. The returned user carries the transient
// Token/TokenId/Scopes identity used by scope checks and audit logging.
func AuthenticateTokenValue(plain string) (schema.User, schema.Token, bool) {
	if service.SERVICE.Tokens == nil {
		return schema.User{}, schema.Token{}, false
	}
	token, ok := service.SERVICE.Tokens.Get(plain)
	if !ok {
		return schema.User{}, schema.Token{}, false
	}
	user, ok := service.SERVICE.Users.Get(token.User)
	if !ok {
		return schema.User{}, schema.Token{}, false
	}
	// Guest-owned tokens may not carry cluster:rw or admin; a token issued
	// before that rule (or after a role change) is rejected at authentication.
	if err := service.ValidateTokenScopesForOwner(user.Type, token.Scopes); err != nil {
		return schema.User{}, schema.Token{}, false
	}
	user.Password, user.PasswordHash = "", ""
	user.Token, user.TokenId = token.Name, token.Id
	user.Scopes = append([]string{}, token.Scopes...)
	user.Groups = service.GroupsForScopes(user.Scopes)
	return user, token, true
}

// AuthenticateToken resolves a Bearer token to its owner user.
func AuthenticateToken(plain string) (schema.User, bool) {
	user, _, ok := AuthenticateTokenValue(plain)
	return user, ok
}

// applySessionToken revalidates the API token a session was created from. A
// revoked or expired token must invalidate every session derived from it.
func applySessionToken(user *schema.User, sess *schema.Session) bool {
	if service.SERVICE.Tokens == nil {
		return false
	}
	token, ok := service.SERVICE.Tokens.GetByID(sess.TokenId)
	if !ok || token.User != user.Name {
		return false
	}
	if err := service.ValidateTokenScopesForOwner(user.Type, token.Scopes); err != nil {
		return false
	}
	user.Token, user.TokenId = token.Name, token.Id
	user.Scopes = append([]string{}, token.Scopes...)
	user.Groups = service.GroupsForScopes(user.Scopes)
	return true
}

// GetUser authenticates a Bearer token, an opaque session or HTTP Basic.
func GetUser(req *http.Request) (schema.User, bool) {
	if plain, ok := BearerToken(req); ok {
		// A malformed or revoked Bearer token must not fall through to
		// cookie/Basic authentication: the caller asked for token auth.
		return AuthenticateToken(plain)
	}
	tokenName, _ := sessionCookieNames(req)
	if token, err := req.Cookie(tokenName); err == nil {
		sess := service.SERVICE.Session.Get(token.Value)
		if sess == nil || sess.Value != "" || sess.User == "" || sess.AuthVersion == "" {
			return schema.User{}, false
		}
		expires, err := time.Parse(time.RFC3339, sess.Expires)
		if err != nil || !time.Now().Before(expires) {
			return schema.User{}, false
		}
		user, ok := service.SERVICE.Users.Get(sess.User)
		if !ok || user.AuthVersion != sess.AuthVersion {
			return schema.User{}, false
		}
		// Sessions created by a token login are only valid while that token
		// still exists; a revoked or expired token drops the session.
		if sess.TokenId != "" && !applySessionToken(&user, sess) {
			return schema.User{}, false
		}
		user.Password, user.PasswordHash = "", ""
		user.Session = token.Value
		return user, true
	}
	name, pass, ok := req.BasicAuth()
	if !ok {
		return schema.User{}, false
	}
	user, ok := service.SERVICE.Users.Authenticate(name, pass)
	if ok {
		user.Password, user.PasswordHash = "", ""
		return user, true
	}
	// A password that looks like an API token may also be used as the second
	// half of HTTP Basic credentials; the username is optional but must match
	// the token owner when given.
	if !strings.HasPrefix(pass, service.TokenPlainPrefix) {
		return schema.User{}, false
	}
	tokenUser, _, tok := AuthenticateTokenValue(pass)
	if !tok || (name != "" && name != tokenUser.Name) {
		return schema.User{}, false
	}
	return tokenUser, true
}

func Base64Decode(value string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(value)
}

func ParseBasicAuth(auth string) (username, password string, ok bool) {
	c, err := Base64Decode(auth)
	if err != nil {
		return
	}
	cs := string(c)
	s := strings.IndexByte(cs, ':')
	if s < 0 {
		return
	}
	return cs[:s], cs[s+1:], true
}

func Base64Encode(value string) string {
	return base64.StdEncoding.EncodeToString([]byte(value))
}

func UpdateCookie(w http.ResponseWriter, req *http.Request, user schema.User) {
	if user.Session == "" {
		return
	}
	expired := time.Now().Add(time.Minute * 480)
	sess := &schema.Session{
		Uuid:        user.Session,
		Client:      req.RemoteAddr,
		User:        user.Name,
		AuthVersion: user.AuthVersion,
		Expires:     expired.Format(time.RFC3339),
		Token:       user.Token,
		TokenId:     user.TokenId,
	}
	if len(user.Scopes) > 0 {
		sess.Scopes = append([]string{}, user.Scopes...)
	}
	service.SERVICE.Session.Mod(sess)
	tokenName, userName := sessionCookieNames(req)
	http.SetCookie(w, &http.Cookie{
		Name:     tokenName,
		Value:    sess.Uuid,
		Path:     "/",
		Expires:  expired,
		Secure:   req.TLS != nil,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	http.SetCookie(w, &http.Cookie{
		Name:     userName,
		Value:    user.Name,
		Path:     "/",
		Expires:  expired,
		Secure:   req.TLS != nil,
		SameSite: http.SameSiteLaxMode,
	})
}

// ClearSession is used by the login page as server-side logout. JavaScript
// cannot remove the HttpOnly token cookie.
func ClearSession(w http.ResponseWriter, req *http.Request) error {
	tokenName, userName := sessionCookieNames(req)
	if token, err := req.Cookie(tokenName); err == nil {
		service.SERVICE.Session.Del(token.Value)
		if err := service.SERVICE.Session.Save(); err != nil {
			return err
		}
	}
	for _, name := range []string{tokenName, userName} {
		http.SetCookie(w, &http.Cookie{Name: name, Path: "/", MaxAge: -1,
			Expires: time.Unix(1, 0), HttpOnly: name == "token", Secure: req.TLS != nil, SameSite: http.SameSiteLaxMode})
	}
	return nil
}
