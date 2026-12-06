package api

import (
	"net/http"
	"sort"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
)

type User struct {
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
}

func userAdmin(w http.ResponseWriter, r *http.Request) bool {
	user, ok := GetUser(r)
	if !ok || user.Type != "admin" {
		http.Error(w, "administrator access required", http.StatusForbidden)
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
	ResponseMsg(w, 0, "success")
}
