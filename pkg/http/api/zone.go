package api

import (
	"net/http"
	"sort"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
)

type Zone struct {
}

func (z Zone) Router(router *mux.Router) {
	router.HandleFunc("/api/zone", z.Get).Methods("GET")
	router.HandleFunc("/api/zone", z.Post).Methods("POST")
	router.HandleFunc("/api/zone/{name}", z.Put).Methods("PUT")
	router.HandleFunc("/api/zone/{name}", z.Delete).Methods("DELETE")
}

func (z Zone) Get(w http.ResponseWriter, r *http.Request) {
	user, _ := GetUser(r)
	hosts := make([]schema.Host, 0, 32)
	for h := range service.SERVICE.Zone.List() {
		if h == nil {
			break
		}
		public := *h
		public.Password = ""
		if user.Type != "admin" {
			// Node credentials are administrator-only; guests only need the
			// zone name to select a host.
			public.Username = ""
		}
		hosts = append(hosts, public)
	}
	sort.SliceStable(hosts, func(i, j int) bool {
		return hosts[i].Name < hosts[j].Name
	})
	ResponseJson(w, hosts)
}

func (z Zone) Post(w http.ResponseWriter, r *http.Request) {
	if !userAdmin(w, r) {
		return
	}
	data := &schema.Host{}
	r.Body = http.MaxBytesReader(w, r.Body, 65536)
	if err := GetData(r, data); err != nil {
		http.Error(w, "invalid zone request", http.StatusBadRequest)
		return
	}
	if err := service.SERVICE.Zone.Set(data); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ResponseMsg(w, 0, "success")
}

func (z Zone) Put(w http.ResponseWriter, r *http.Request) {
	if !userAdmin(w, r) {
		return
	}
	name, _ := GetArg(r, "name")
	data := &schema.Host{}
	r.Body = http.MaxBytesReader(w, r.Body, 65536)
	if err := GetData(r, data); err != nil {
		http.Error(w, "invalid zone request", http.StatusBadRequest)
		return
	}
	data.Name = name
	if err := service.SERVICE.Zone.Update(name, data); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ResponseMsg(w, 0, "success")
}

func (z Zone) Delete(w http.ResponseWriter, r *http.Request) {
	if !userAdmin(w, r) {
		return
	}
	name, _ := GetArg(r, "name")
	if err := service.SERVICE.Zone.Del(name); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ResponseMsg(w, 0, "success")
}
