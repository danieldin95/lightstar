package api

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/network"
	"github.com/gorilla/mux"
)

type SRIOV struct {
}

func (s SRIOV) Router(router *mux.Router) {
	router.HandleFunc("/api/sriov", s.List).Methods("GET")
	router.HandleFunc("/api/sriov/{pf}", s.Put).Methods("PUT")
}

func (s SRIOV) List(w http.ResponseWriter, r *http.Request) {
	ports, err := network.ListSRIOV()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	used, err := sriovUsage()
	if err != nil {
		http.Error(w, "cannot determine VF usage: "+err.Error(), http.StatusServiceUnavailable)
		return
	}
	for i := range ports {
		for j := range ports[i].VFs {
			if guest, ok := used[ports[i].VFs[j].PCI]; ok {
				ports[i].VFs[j].Guest = guest.Name
				ports[i].VFs[j].GuestUUID = guest.UUID
			}
		}
	}
	ResponseJson(w, map[string]interface{}{"ports": ports})
}

type sriovGuest struct {
	Name string
	UUID string
}

// sriovUsage maps a VF PCI address to the domain that owns it.
func sriovUsage() (map[string]sriovGuest, error) {
	used := make(map[string]sriovGuest)
	domains, err := compute.ListDomains()
	if err != nil {
		return nil, err
	}
	for _, dom := range domains {
		xmlObj := compute.NewDomainXMLFromDom(&dom, true)
		if xmlObj == nil {
			return nil, fmt.Errorf("cannot read devices for guest %s", dom.Name)
		}
		for _, iface := range xmlObj.Devices.Interfaces {
			if iface.Type != "hostdev" || iface.Source.Address == nil {
				continue
			}
			pci := formatPCI(iface.Source.Address)
			if pci == "" {
				continue
			}
			used[pci] = sriovGuest{Name: dom.Name, UUID: dom.UUID}
		}
		for _, hostdev := range xmlObj.Devices.HostDevs {
			if hostdev.Type != "pci" || hostdev.Source.Address == nil {
				continue
			}
			pci := formatPCI(hostdev.Source.Address)
			if pci == "" {
				continue
			}
			used[pci] = sriovGuest{Name: dom.Name, UUID: dom.UUID}
		}
	}
	return used, nil
}

func formatPCI(addr *compute.AddressXML) string {
	if addr == nil {
		return ""
	}
	return fmt.Sprintf("%04x:%02x:%02x.%x",
		libstar.H2D16(addr.Domain), libstar.H2D16(addr.Bus),
		libstar.H2D16(addr.Slot), libstar.H2D16(addr.Function))
}

func (s SRIOV) Put(w http.ResponseWriter, r *http.Request) {
	if !bridgeAdmin(w, r) {
		return
	}
	name, _ := GetArg(r, "pf")
	var request struct {
		NumVFs int `json:"numVfs"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := GetData(r, &request); err != nil {
		http.Error(w, "invalid sriov request", http.StatusBadRequest)
		return
	}
	ports, err := network.ListSRIOV()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var port *network.SRIOVPF
	for i := range ports {
		if ports[i].Name == name {
			port = &ports[i]
			break
		}
	}
	if port == nil {
		http.Error(w, "SR-IOV physical function not found", http.StatusNotFound)
		return
	}
	if request.NumVFs < 0 || request.NumVFs > port.TotalVFs {
		http.Error(w, "invalid VF count", http.StatusBadRequest)
		return
	}
	if request.NumVFs != port.NumVFs {
		used, err := sriovUsage()
		if err != nil {
			http.Error(w, "cannot determine VF usage: "+err.Error(), http.StatusServiceUnavailable)
			return
		}
		for _, vf := range port.VFs {
			if guest, ok := used[vf.PCI]; ok {
				http.Error(w, fmt.Sprintf("VF %d is assigned to guest %s; detach it before changing the VF count",
					vf.Index, guest.Name), http.StatusConflict)
				return
			}
		}
	}
	err = network.SetSRIOVNumVFs(name, request.NumVFs)
	if errors.Is(err, network.ErrSRIOVBusy) {
		http.Error(w, "SR-IOV physical function is busy: detach its VFs from guests and try again",
			http.StatusConflict)
		return
	}
	if errors.Is(err, network.ErrSRIOVNotFound) || errors.Is(err, network.ErrSRIOVCount) ||
		errors.Is(err, network.ErrLinkName) {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := network.HOST.SetSRIOV(name, request.NumVFs); err != nil {
		libstar.Warn("SRIOV.Put: persist %s: %v", name, err)
	}
	ResponseMsg(w, 0, "success")
}

type Physical struct {
}

func (p Physical) Router(router *mux.Router) {
	router.HandleFunc("/api/physical", p.List).Methods("GET")
}

func (p Physical) List(w http.ResponseWriter, r *http.Request) {
	items, err := network.ListPhysical()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	used, err := sriovUsage()
	if err != nil {
		http.Error(w, "cannot determine VF usage: "+err.Error(), http.StatusServiceUnavailable)
		return
	}
	for i := range items {
		for j := range items[i].VFs {
			if guest, ok := used[items[i].VFs[j].PCI]; ok {
				items[i].VFs[j].Guest = guest.Name
				items[i].VFs[j].GuestUUID = guest.UUID
			}
		}
	}
	ResponseJson(w, map[string]interface{}{"interfaces": items})
}
