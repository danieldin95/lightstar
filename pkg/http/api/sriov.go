package api

import (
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
}

func (s SRIOV) List(w http.ResponseWriter, r *http.Request) {
	ports, err := network.ListSRIOV()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	used := sriovUsage()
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
func sriovUsage() map[string]sriovGuest {
	used := make(map[string]sriovGuest)
	domains, err := compute.ListDomains()
	if err != nil {
		return used
	}
	for _, dom := range domains {
		xmlObj := compute.NewDomainXMLFromDom(&dom, true)
		if xmlObj == nil {
			continue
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
	return used
}

func formatPCI(addr *compute.AddressXML) string {
	if addr == nil {
		return ""
	}
	return fmt.Sprintf("%04x:%02x:%02x.%x",
		libstar.H2D16(addr.Domain), libstar.H2D16(addr.Bus),
		libstar.H2D16(addr.Slot), libstar.H2D16(addr.Function))
}
