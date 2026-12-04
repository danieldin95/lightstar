package api

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/network"
	"github.com/gorilla/mux"
)

type Bridger struct{}

func (br Bridger) Router(router *mux.Router) {
	router.HandleFunc("/api/bridge", br.Get).Methods("GET")
	router.HandleFunc("/api/bridge", br.Post).Methods("POST")
	router.HandleFunc("/api/bridge/{name}", br.Get).Methods("GET")
	router.HandleFunc("/api/bridge/{name}", br.Delete).Methods("DELETE")
	router.HandleFunc("/api/bridge/{name}/member/{member}", br.Put).Methods("PUT")
	router.HandleFunc("/api/bridge/{name}/member/{member}", br.Delete).Methods("DELETE")
	router.HandleFunc("/api/bridge/{name}/vlan", br.PostVlan).Methods("POST")
	router.HandleFunc("/api/bridge/{name}/vxlan", br.PostVxlan).Methods("POST")
	router.HandleFunc("/api/bridge/{name}/stp", br.PutSTP).Methods("PUT")
}

func bridgeResult(w http.ResponseWriter, err error) {
	switch {
	case err == nil:
		ResponseMsg(w, 0, "success")
	case errors.Is(err, network.ErrLinkName):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, network.ErrVlanID):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, network.ErrVxlan):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, network.ErrBridgeNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.Is(err, network.ErrBridgeConflict):
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func bridgeAdmin(w http.ResponseWriter, r *http.Request) bool {
	user, _ := GetUser(r)
	if user.Type == "admin" {
		return true
	}
	http.Error(w, "administrator access required", http.StatusForbidden)
	return false
}

func (br Bridger) Get(w http.ResponseWriter, r *http.Request) {
	name, ok := GetArg(r, "name")
	if !ok {
		ResponseJson(w, network.BRIDGE.List())
		return
	}
	result, err := network.NodeBridge(name)
	if err != nil {
		bridgeResult(w, err)
		return
	}
	ResponseJson(w, result)
}

func (br Bridger) Post(w http.ResponseWriter, r *http.Request) {
	if !bridgeAdmin(w, r) {
		return
	}
	var request struct {
		Name string `json:"name"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := GetData(r, &request); err != nil {
		http.Error(w, "invalid bridge request", http.StatusBadRequest)
		return
	}
	bridgeResult(w, network.CreateNodeBridge(request.Name))
}

func (br Bridger) PostVlan(w http.ResponseWriter, r *http.Request) {
	if !bridgeAdmin(w, r) {
		return
	}
	name, _ := GetArg(r, "name")
	var request struct {
		Parent string `json:"parent"`
		Vlan   int    `json:"vlan"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := GetData(r, &request); err != nil {
		http.Error(w, "invalid vlan request", http.StatusBadRequest)
		return
	}
	bridgeResult(w, network.CreateNodeBridgeVlan(name, request.Parent, request.Vlan))
}

func (br Bridger) PostVxlan(w http.ResponseWriter, r *http.Request) {
	if !bridgeAdmin(w, r) {
		return
	}
	name, _ := GetArg(r, "name")
	var request network.VxlanConfig
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := GetData(r, &request); err != nil {
		http.Error(w, "invalid vxlan request", http.StatusBadRequest)
		return
	}
	bridgeResult(w, network.CreateNodeBridgeVxlan(name, request))
}

func (br Bridger) PutSTP(w http.ResponseWriter, r *http.Request) {
	if !bridgeAdmin(w, r) {
		return
	}
	name, _ := GetArg(r, "name")
	var request struct {
		Enabled bool `json:"enabled"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := GetData(r, &request); err != nil {
		http.Error(w, "invalid stp request", http.StatusBadRequest)
		return
	}
	bridgeResult(w, network.SetNodeBridgeSTP(name, request.Enabled))
}

func (br Bridger) Put(w http.ResponseWriter, r *http.Request) {
	if !bridgeAdmin(w, r) {
		return
	}
	name, _ := GetArg(r, "name")
	member, _ := GetArg(r, "member")
	bridgeResult(w, network.SetNodeBridgeMember(name, member, true))
}

func (br Bridger) Delete(w http.ResponseWriter, r *http.Request) {
	if !bridgeAdmin(w, r) {
		return
	}
	name, _ := GetArg(r, "name")
	if member, ok := GetArg(r, "member"); ok {
		bridgeResult(w, network.SetNodeBridgeMember(name, member, false))
		return
	}
	bridgeResult(w, network.DeleteNodeBridge(name, ensureUnusedBridge))
}

func ensureUnusedBridge(name string) error {
	networks, err := network.ListNetworks()
	if err != nil {
		return err
	}
	for _, net := range networks {
		desc := network.NewNetworkXMLFromNet(&net)
		if desc == nil {
			return fmt.Errorf("cannot check libvirt network definitions")
		}
		if desc.Bridge.Name == name {
			return fmt.Errorf("%w: bridge belongs to virtual network %q", network.ErrBridgeConflict, desc.Name)
		}
	}
	domains, err := compute.ListDomains()
	if err != nil {
		return err
	}
	for _, dom := range domains {
		active, err := dom.IsActive()
		if err != nil {
			return err
		}
		states := []bool{false}
		if active {
			states = append(states, true)
		}
		for _, live := range states {
			desc := compute.NewDomainXMLFromDom(&dom, live)
			if desc == nil {
				return fmt.Errorf("cannot check libvirt guest interfaces")
			}
			for _, port := range desc.Devices.Interfaces {
				if port.Source.Bridge == name {
					return fmt.Errorf("%w: bridge is used by guest %q", network.ErrBridgeConflict, desc.Name)
				}
			}
		}
	}
	return nil
}
