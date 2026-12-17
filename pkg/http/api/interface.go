package api

import (
	"fmt"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/network"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/gorilla/mux"
	"net/http"
	"sort"
)

type Interface struct {
}

func (in Interface) Router(router *mux.Router) {
	router.HandleFunc("/api/network/{id}/interface", in.List).Methods("GET")
	router.HandleFunc("/api/instance/{id}/interface", in.Get).Methods("GET")
	router.HandleFunc("/api/instance/{id}/interface", in.Post).Methods("POST")
	router.HandleFunc("/api/instance/{id}/interface/{dev}", in.Get).Methods("GET")
	router.HandleFunc("/api/instance/{id}/interface/{dev}", in.Delete).Methods("DELETE")
}

func (in Interface) List(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	user, _ := GetUser(r)
	list := schema.ListInterface{
		Items: make([]schema.Interface, 0, 32),
	}
	domains := schema.ListInstance{
		Items: make([]schema.Instance, 0, 32),
	}
	// domains all instances.
	Instance{}.GetByUser(&user, &domains)
	for _, dom := range domains.Items {
		for _, port := range dom.Interfaces {
			if port.Source != uuid {
				continue
			}
			list.Items = append(list.Items, port)
		}
	}

	address := make(map[string]string, 2)
	name := GetQueryOne(r, "uuid")
	if leases, err := network.LookupLeases(name); err == nil {
		for _, l := range leases {
			address[l.Mac] = l.IPAddr
		}
	}
	libstar.Info("%v", address)
	for i, port := range list.Items {
		if ip, ok := address[port.Address]; ok {
			list.Items[i].IpAddr = ip
		}
	}

	sort.SliceStable(list.Items, func(i, j int) bool {
		return list.Items[i].Address < list.Items[j].Address
	})
	list.Metadata.Size = len(list.Items)
	list.Metadata.Total = len(list.Items)
	ResponseJson(w, list)
}

func (in Interface) Get(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	dev, ok := GetArg(r, "dev")
	if !ok {
		dom := AccessInstance(w, r, uuid)
		if dom == nil {
			return
		}
		defer dom.Free()
		instance := compute.NewInstance(*dom)
		fillInstanceInterfaceIPs(&instance)
		list := schema.ListInterface{
			Items: make([]schema.Interface, 0, 32),
		}
		for _, inf := range instance.Interfaces {
			list.Items = append(list.Items, inf)
		}
		sort.SliceStable(list.Items, func(i, j int) bool {
			return list.Items[i].HostDev < list.Items[j].HostDev
		})
		list.Metadata.Size = len(list.Items)
		list.Metadata.Total = len(list.Items)
		ResponseJson(w, list)
		return
	}
	ResponseMsg(w, 0, dev)
}

func (in Interface) Post(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	conf := &schema.Interface{}
	if err := GetData(r, conf); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	dom := AccessInstance(w, r, uuid)
	if dom == nil {
		return
	}
	defer dom.Free()

	var xmlObj *compute.InterfaceXML
	if conf.Type == "hostdev" {
		vf, err := network.ResolveSRIOVVF(conf.Source)
		if err != nil {
			http.Error(w, "SR-IOV VF not found: "+err.Error(), http.StatusBadRequest)
			return
		}
		used, err := sriovUsage()
		if err != nil {
			http.Error(w, "cannot determine VF usage: "+err.Error(), http.StatusServiceUnavailable)
			return
		}
		if guest, ok := used[vf.PCI]; ok {
			http.Error(w, fmt.Sprintf("VF is already used by guest %s", guest.Name), http.StatusConflict)
			return
		}
		xmlObj, err = Interface2HostdevXML(vf, conf.Address, int(conf.Vlan))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	} else {
		if conf.Type == "" {
			bridge, _ := network.BRIDGE.Get(conf.Source)
			conf.Type = bridge.Type
		}
		xmlObj = Interface2XML(conf.Source, conf.Model, conf.Seq, conf.Type, "", "")
		domain := compute.NewDomainXMLFromDom(dom, false)
		if domain == nil {
			http.Error(w, "cannot read guest architecture", http.StatusInternalServerError)
			return
		}
		if domain.OS.Type.Arch == schema.ArchARM {
			xmlObj.Address, xmlObj.Driver = nil, nil
			xmlObj.Model.Type = "virtio"
		}
	}
	libstar.Debug("Interface.Post: %s", libstar.XML.Encode(xmlObj))

	flags := compute.DomainDeviceModifyPersistent
	if active, _ := dom.IsActive(); !active {
		flags = compute.DomainDeviceModifyConfig
	}
	if err := dom.AttachDeviceFlags(libstar.XML.Encode(xmlObj), flags); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	ResponseMsg(w, 0, "success")
}

func (in Interface) Put(w http.ResponseWriter, r *http.Request) {
	ResponseMsg(w, 0, "")
}

func (in Interface) Delete(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	dom := AccessInstance(w, r, uuid)
	if dom == nil {
		return
	}
	defer dom.Free()

	address, _ := GetArg(r, "dev")
	xml := compute.NewDomainXMLFromDom(dom, true)
	if xml == nil {
		http.Error(w, "Cannot get domain's descXML", http.StatusNotFound)
		return
	}
	if xml.Devices.Interfaces == nil {
		http.Error(w, "Cannot get domain's interface", http.StatusNotFound)
		return
	}
	for _, port := range xml.Devices.Interfaces {
		if port.Mac.Address != address {
			continue
		}
		// found device
		flags := compute.DomainDeviceModifyPersistent
		if active, _ := dom.IsActive(); !active {
			flags = compute.DomainDeviceModifyConfig
		}
		if err := dom.DetachDeviceFlags(libstar.XML.Encode(&port), flags); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	ResponseMsg(w, 0, "success")
}
