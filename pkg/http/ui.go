package http

import (
	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/http/api"
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
	"io/ioutil"
	"net/http"
	"strings"
	"time"
)

type UI struct {
}

func (ui UI) Router(router *mux.Router) {
	router.HandleFunc("/", ui.Index)
	router.HandleFunc("/ui", ui.Home)
	router.HandleFunc("/ui/", ui.Index)
	router.HandleFunc("/ui/index", ui.Index)
	router.HandleFunc("/ui/console", ui.Console)
	router.HandleFunc("/ui/lite", ui.Lite)
}

func (ui UI) Index(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/ui", http.StatusTemporaryRedirect)
}

func (ui UI) Home(w http.ResponseWriter, r *http.Request) {
	// The page loads the module graph from /static; revalidate it so a
	// Dashboard upgrade is visible on the next load.
	w.Header().Set("Cache-Control", "no-cache")
	index := schema.Index{}
	index.User, _ = api.GetUser(r)
	index.User = service.PublicUser(index.User)
	index.Version = schema.NewVersion()
	index.Hyper = compute.NewHyper()
	file := api.GetFile("ui/index.html")
	if err := api.ParseFiles(w, file, index); err != nil {
		libstar.Error("UI.Home %s", err)
	}
}

func (ui UI) Console(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-cache")
	uuid := api.GetQueryOne(r, "id")
	if uuid == "" {
		http.Error(w, "Not found instance", http.StatusNotFound)
		return
	}
	file := api.GetFile("ui/console.html")
	// The console page uses the same noVNC shell on both listeners; the flag
	// keeps the node's brand (title and favicon) when the node serves it.
	data := struct{ PolarStar bool }{PolarStar: false}
	if err := api.ParseFiles(w, file, data); err != nil {
		libstar.Error("UI.Console %s", err)
	}
}

func (ui UI) Lite(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-cache")
	uuid := api.GetQueryOne(r, "id")
	if uuid == "" {
		http.Error(w, "Not found instance", http.StatusNotFound)
		return
	}
	file := api.GetFile("ui/lite.html")
	if err := api.ParseFiles(w, file, nil); err != nil {
		libstar.Error("UI.Lite %s", err)
	}
}

func (ui UI) Hi(w http.ResponseWriter, r *http.Request) {
	id, _ := api.GetArg(r, "id")

	defer r.Body.Close()
	body, err := ioutil.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	libstar.Info("UI.Hi id: %s, body: %s", id, body)
	api.ResponseJson(w, nil)
}

type Login struct {
}

func (l Login) Router(router *mux.Router) {
	router.HandleFunc("/ui/login", l.Login)
}

func (l Login) Login(w http.ResponseWriter, r *http.Request) {
	loginPage(w, r, false)
}

// PolarStarLogin is the cluster manager's login page: same session handling,
// its own brand and shell.
func (l PolarStarLogin) Login(w http.ResponseWriter, r *http.Request) {
	loginPage(w, r, true)
}

func loginPage(w http.ResponseWriter, r *http.Request, manager bool) {
	w.Header().Set("Cache-Control", "no-cache")
	data := struct {
		Error string
	}{}
	if r.Method == "POST" {
		name := r.FormValue("name")
		pass := r.FormValue("password")
		next := r.FormValue("next")
		// An API token may be posted in the dedicated field used by the token
		// login mode, or as a password that carries the token prefix.
		value := strings.TrimSpace(r.FormValue("token"))
		tokenLogin := value != "" || strings.HasPrefix(pass, service.TokenPlainPrefix)
		if tokenLogin && value == "" {
			value = pass
		}
		var (
			user  schema.User
			ident schema.Token
			ok    bool
		)
		if tokenLogin {
			user, ident, ok = api.AuthenticateTokenValue(value)
			ok = ok && service.ValidateTokenScopesForRole(ident.Scopes, manager) == nil
		} else {
			user, ok = service.SERVICE.Users.Authenticate(name, pass)
		}
		if ok {
			token, err := service.NewToken()
			if err != nil {
				http.Error(w, "cannot create session", http.StatusInternalServerError)
				return
			}
			if err := api.ClearSession(w, r); err != nil {
				http.Error(w, "cannot revoke session", http.StatusInternalServerError)
				return
			}
			auditUser := user.Name
			if ident.Name != "" {
				// Never put the plaintext token in the audit trail.
				auditUser = "token:" + ident.Name
			}
			his := &schema.History{
				User:   auditUser,
				Date:   time.Now().Format(time.RFC3339),
				Method: r.Method,
				Url:    r.URL.Path,
				Client: r.RemoteAddr,
				Result: "success",
				Status: http.StatusOK,
				Action: "auth.login",
				Target: user.Name,
			}
			service.SERVICE.History.Add(his)
			sess := &schema.Session{
				Uuid:        token,
				User:        user.Name,
				AuthVersion: user.AuthVersion,
				Expires:     time.Now().Add(8 * time.Hour).Format(time.RFC3339),
				Token:       ident.Name,
			}
			if ident.Name != "" {
				sess.TokenId = ident.Id
				sess.Scopes = append([]string{}, ident.Scopes...)
			}
			user.Session = sess.Uuid // using newer session
			service.SERVICE.Session.Add(sess)
			if err := service.SERVICE.Session.Save(); err != nil {
				service.SERVICE.Session.Del(sess.Uuid)
				http.Error(w, "cannot save session", http.StatusInternalServerError)
				return
			}
			api.UpdateCookie(w, r, user)
			http.Redirect(w, r, "/ui#"+next, http.StatusMovedPermanently)
			return
		}
		if tokenLogin {
			data.Error = "Invalid access token."
		} else {
			data.Error = "Invalid username or password."
		}
		service.SERVICE.History.Add(&schema.History{
			User:   name,
			Date:   time.Now().Format(time.RFC3339),
			Method: r.Method,
			Url:    r.URL.Path,
			Client: r.RemoteAddr,
			Result: "invalid credentials",
			Status: http.StatusUnauthorized,
			Action: "auth.login",
			Target: name,
		})
	}
	if r.Method == http.MethodGet {
		if user, ok := api.GetUser(r); ok {
			service.SERVICE.History.Add(&schema.History{
				User:   user.Name,
				Date:   time.Now().Format(time.RFC3339),
				Method: r.Method,
				Url:    r.URL.Path,
				Client: r.RemoteAddr,
				Result: "success",
				Status: http.StatusOK,
				Action: "auth.logout",
				Target: user.Name,
			})
		}
		if err := api.ClearSession(w, r); err != nil {
			http.Error(w, "cannot revoke session", http.StatusInternalServerError)
			return
		}
	}
	templateFile := "ui/login.html"
	if manager {
		templateFile = "ui/polarstar-login.html"
	}
	file := api.GetFile(templateFile)
	if err := api.ParseFiles(w, file, data); err != nil {
		libstar.Error("Login.Instance %s", err)
	}
}
