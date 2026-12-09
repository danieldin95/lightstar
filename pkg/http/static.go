package http

import (
	"fmt"
	"github.com/danieldin95/lightstar/pkg/http/api"
	"github.com/gorilla/mux"
	"io/ioutil"
	"net/http"
	"os"
)

type Static struct {
}

// noCache asks the browser to revalidate on every load. Dashboard modules are
// served from stable URLs, and without this a browser's heuristic caching keeps
// running the bundle from before an upgrade. Unchanged files still answer 304
// from the Last-Modified time the file server sets.
func noCache(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		next.ServeHTTP(w, r)
	})
}

func (s Static) Router(router *mux.Router) {
	dir := http.Dir(api.GetStatic())
	staticFile := http.StripPrefix("/static/", noCache(http.FileServer(dir)))
	router.PathPrefix("/static/").Handler(staticFile)
	router.HandleFunc("/favicon.ico", s.Favicon)
}

func (s Static) Files(w http.ResponseWriter, r *http.Request) {
	realpath := api.GetFile(r.URL.Path)
	if _, err := os.Stat(realpath); !os.IsExist(err) {
		realpath = realpath + ".html"
	}
	contents, err := ioutil.ReadFile(realpath)
	if err != nil {
		_, _ = fmt.Fprintf(w, "404")
		return
	}
	_, _ = fmt.Fprintf(w, "%s\n", contents)
}

func (s Static) Favicon(w http.ResponseWriter, r *http.Request) {
	realpath := api.GetFile("images/favicon.ico")
	contents, err := ioutil.ReadFile(realpath)
	if err == nil {
		_, _ = fmt.Fprintf(w, "%s\n", contents)
	}
}
