package api

import (
	"net/http"
	"time"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
)

// Health reports liveness and dependency status for orchestrators and CI.
type Health struct{}

type libvirtHealth struct {
	Uri     string `json:"uri"`
	Ok      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
	Version string `json:"version"`
}

func (Health) Router(router *mux.Router) {
	router.HandleFunc("/api/v1/health", Health{}.Detail).Methods("GET")
}

// Liveness is served without authentication: it only says the process is up.
func (Health) Liveness(w http.ResponseWriter, r *http.Request) {
	ResponseJson(w, struct {
		Status  string `json:"status"`
		Version string `json:"version"`
		Commit  string `json:"commit"`
		Time    string `json:"time"`
	}{
		Status:  "ok",
		Version: libstar.Version,
		Commit:  libstar.Commit,
		Time:    time.Now().Format(time.RFC3339),
	})
}

// Detail is the authenticated health report: it includes dependency state.
func (Health) Detail(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	libvirt := libvirtHealth{}
	hyper, err := compute.GetHyper()
	if hyper != nil {
		libvirt.Uri = hyper.Url
	}
	if err != nil {
		libvirt.Error = err.Error()
	} else {
		libvirt.Ok = true
	}
	tokenCount := 0
	if service.SERVICE.Tokens != nil {
		tokenCount = service.SERVICE.Tokens.Count()
	}
	ResponseJson(w, struct {
		Status  string        `json:"status"`
		Version string        `json:"version"`
		Commit  string        `json:"commit"`
		User    string        `json:"user"`
		Libvirt libvirtHealth `json:"libvirt"`
		Tokens  int           `json:"tokens"`
		Time    string        `json:"time"`
	}{
		Status:  "ok",
		Version: libstar.Version,
		Commit:  libstar.Commit,
		User:    user.Name,
		Libvirt: libvirt,
		Tokens:  tokenCount,
		Time:    time.Now().Format(time.RFC3339),
	})
}
