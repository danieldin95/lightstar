package api

import (
	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/metrics"
	"github.com/danieldin95/lightstar/pkg/network"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/storage"
	"github.com/gorilla/mux"
	"net/http"
)

type Hyper struct {
}

func (h Hyper) Router(router *mux.Router) {
	router.HandleFunc("/api/hyper", h.Get).Methods("GET")
	router.HandleFunc("/api/hyper/statics", h.Statics).Methods("GET")
	router.HandleFunc("/api/hyper/history", h.History).Methods("GET")
}

// History returns the CPU and physical NIC series used by the dashboard
// charts. range is 2h or 24h; nic selects one interface, empty sums all.
func (h Hyper) History(w http.ResponseWriter, r *http.Request) {
	result, err := metrics.HISTORY.Query(GetQueryOne(r, "range"), GetQueryOne(r, "nic"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ResponseJson(w, result)
}

func (h Hyper) Get(w http.ResponseWriter, r *http.Request) {
	index := schema.Index{}
	index.Version = schema.NewVersion()
	index.Hyper = compute.NewHyper()
	index.User, _ = GetUser(r)
	index.User = service.PublicUser(index.User)
	ResponseJson(w, index)
}

func (h Hyper) Statics(w http.ResponseWriter, r *http.Request) {
	sts := schema.Statics{}
	list := schema.ListInstance{
		Items: make([]schema.Instance, 0, 32),
	}
	user, _ := GetUser(r)
	Instance{}.GetByUser(&user, "", &list)
	for _, obj := range list.Items {
		switch obj.State {
		case "running":
			sts.Instance.Active++
		case "shutdown":
			sts.Instance.Inactive++
		default:
			sts.Instance.Unknown++
		}
		for _, port := range obj.Interfaces {
			if port.Device == "" {
				sts.Ports.Inactive++
			} else {
				sts.Ports.Active++
			}
		}
		sts.Ports.Total += len(obj.Interfaces)
	}
	sts.Instance.Total = len(list.Items)
	if user.Type == "admin" {
		h.countHostResources(&sts)
	}
	ResponseJson(w, sts)
}

func (h Hyper) countHostResources(sts *schema.Statics) {
	if objs, err := network.ListNetworks(); err == nil {
		for _, obj := range objs {
			if ok, err := obj.IsActive(); err == nil {
				if ok {
					sts.Network.Active++
				}
			} else {
				sts.Network.Unknown++
			}
		}
		sts.Network.Total = len(objs)
	}
	if objs, err := storage.ListPools(); err == nil {
		for _, obj := range objs {
			if ok, err := obj.IsActive(); err == nil {
				if ok {
					sts.DataStore.Active++
				}
			} else {
				sts.DataStore.Unknown++
			}
		}
		sts.DataStore.Total = len(objs)
	}
}
