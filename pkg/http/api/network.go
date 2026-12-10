package api

import (
	"encoding/binary"
	"net"
	"net/http"
	"sort"
	"time"

	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/metrics"
	"github.com/danieldin95/lightstar/pkg/network"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/gorilla/mux"
)

type Network struct {
}

func IsUniCast(address string) bool {
	addr := net.ParseIP(address)
	if addr == nil {
		return false
	}
	if addr.IsMulticast() || addr.IsLoopback() || addr.IsUnspecified() {
		return false
	}
	return true
}

// networkPortStats is the sampled port count of one virtual network.
type networkPortStats struct {
	Total  int `json:"total"`
	Active int `json:"active"`
}

// networkLeaseStats is the DHCP lease usage of one virtual network. Pool is
// the number of addresses in the DHCP range; zero means unknown.
type networkLeaseStats struct {
	Used int `json:"used"`
	Pool int `json:"pool"`
}

// networkStats is the payload of GET /api/network/{id}/stats: the port and
// lease counts plus the last hour of bridge traffic.
type networkStats struct {
	UUID   string            `json:"uuid"`
	Name   string            `json:"name"`
	Bridge string            `json:"bridge"`
	State  string            `json:"state"`
	Ports  networkPortStats  `json:"ports"`
	Leases networkLeaseStats `json:"leases"`
	RX     float64           `json:"rx"`
	TX     float64           `json:"tx"`
	Start  int64             `json:"start"`
	End    int64             `json:"end"`
	Step   int               `json:"step"`
	Points []metrics.Point   `json:"points"`
}

// Stats returns the live statistics of one virtual network. The network page
// polls it while it is open, like the guest usage card.
func (nw Network) Stats(w http.ResponseWriter, r *http.Request) {
	uuid, ok := GetArg(r, "id")
	if !ok {
		http.Error(w, "missing network id", http.StatusBadRequest)
		return
	}
	obj, err := network.LookupNetwork(uuid)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	item := network.NewNetwork(*obj)
	_ = obj.Free()

	user, _ := GetUser(r)
	used := 0
	if leases, err := network.LookupLeases(uuid); err == nil {
		used = len(leases)
	}
	end := time.Now().Unix()
	start := end - int64(time.Hour.Seconds())
	points := metrics.HISTORY.Bridge(item.Bridge, start)
	if points == nil {
		points = []metrics.Point{}
	}
	rx, tx := 0.0, 0.0
	if len(points) > 0 {
		last := points[len(points)-1]
		rx, tx = last.RX, last.TX
	}
	ResponseJson(w, networkStats{
		UUID:   uuid,
		Name:   item.Name,
		Bridge: item.Bridge,
		State:  item.State,
		Ports:  networkPortCount(&user, item.Bridge),
		Leases: networkLeaseStats{Used: used, Pool: leasePoolSize(item.Range)},
		RX:     rx,
		TX:     tx,
		Start:  start,
		End:    end,
		Step:   int(metrics.Interval.Seconds()),
		Points: points,
	})
}

// networkPortCount counts the guest interfaces that use one network. The
// interface source is the bridge name, and a port is active when the guest
// side has a host device attached.
func networkPortCount(user *schema.User, bridge string) networkPortStats {
	ports := networkPortStats{}
	if bridge == "" {
		return ports
	}
	domains := schema.ListInstance{Items: make([]schema.Instance, 0, 32)}
	Instance{}.GetByUser(user, "", &domains)
	for _, dom := range domains.Items {
		for _, port := range dom.Interfaces {
			if port.Source != bridge {
				continue
			}
			ports.Total++
			if port.Device != "" {
				ports.Active++
			}
		}
	}
	return ports
}

// leasePoolSize returns the address count of the first DHCP range.
func leasePoolSize(ranges []schema.Range) int {
	if len(ranges) == 0 {
		return 0
	}
	start := net.ParseIP(ranges[0].Start).To4()
	end := net.ParseIP(ranges[0].End).To4()
	if start == nil || end == nil {
		return 0
	}
	first := binary.BigEndian.Uint32(start)
	last := binary.BigEndian.Uint32(end)
	if last < first {
		return 0
	}
	size := last - first + 1
	if size > 1<<20 { // a huge pool is not useful as a usage denominator
		return 0
	}
	return int(size)
}

func (net Network) Router(router *mux.Router) {
	router.HandleFunc("/api/network", net.Get).Methods("GET")
	router.HandleFunc("/api/network/{id}", net.Get).Methods("GET")
	router.HandleFunc("/api/network/{id}/stats", net.Stats).Methods("GET")
	router.HandleFunc("/api/network", net.Post).Methods("POST")
	router.HandleFunc("/api/network/{id}", net.Put).Methods("PUT")
	router.HandleFunc("/api/network/{id}/start", net.Start).Methods("PUT")
	router.HandleFunc("/api/network/{id}/destroy", net.Destroy).Methods("PUT")
	router.HandleFunc("/api/network/{id}/autostart", net.Autostart).Methods("PUT")
	router.HandleFunc("/api/network/{id}/remove", net.Remove).Methods("PUT")
	router.HandleFunc("/api/network/{id}", net.Delete).Methods("DELETE")
}

func (net Network) Get(w http.ResponseWriter, r *http.Request) {
	uuid, ok := GetArg(r, "id")
	if !ok {
		// list all instances.
		list := schema.ListNetwork{
			Items: make([]schema.Network, 0, 32),
		}
		if obj, err := network.ListNetworks(); err == nil {
			for _, n := range obj {
				sn := network.NewNetwork(n)
				list.Items = append(list.Items, sn)
				_ = n.Free()
			}
			sort.SliceStable(list.Items, func(i, j int) bool {
				return list.Items[i].Name < list.Items[j].Name
			})
			list.Metadata.Size = len(list.Items)
			list.Metadata.Total = len(list.Items)
		}
		ResponseJson(w, list)
	} else {
		if n, err := network.LookupNetwork(uuid); err == nil {

			format := GetQueryOne(r, "format")
			if format == "xml" {
				obj := network.NewNetworkXMLFromNet(n)
				ResponseXML(w, libstar.XML.Encode(obj))
			} else {
				obj := network.NewNetwork(*n)
				ResponseJson(w, obj)
			}
			_ = n.Free()
		} else {
			http.Error(w, err.Error(), http.StatusNotFound)
		}
	}
}

func (net Network) Post(w http.ResponseWriter, r *http.Request) {
	conf := schema.Network{}
	if err := GetData(r, &conf); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if conf.Name == "" {
		http.Error(w, "network name is required", http.StatusBadRequest)
		return
	}
	xmlObj, err := Network2XML(conf)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	libstar.Debug("Network.Post %s", libstar.XML.Encode(xmlObj))
	hyper, err := network.GetHyper()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	netVir, err := hyper.NetworkDefineXML(libstar.XML.Encode(xmlObj))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer netVir.Free()
	if err := netVir.Create(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := netVir.SetAutostart(true); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	ResponseMsg(w, 0, conf.Name+" success")
}

// Put updates the configurable part of an existing network: address, prefix,
// DHCP ranges, DNS servers and the DNS domain. The bridge, name and mode are
// structural and stay as they are. libvirt only applies a changed definition
// on the next start, so an active network is restarted (and rolled back to the
// previous definition when the restart fails).
func (net Network) Put(w http.ResponseWriter, r *http.Request) {
	id, _ := GetArg(r, "id")
	conf := schema.Network{}
	if err := GetData(r, &conf); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	hyper, err := network.GetHyper()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	netVir, err := hyper.LookupNetwork(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	defer netVir.Free()
	desc, err := netVir.GetXMLDesc(0)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	current := &network.NetworkXML{}
	if err := libstar.XML.Decode(current, desc); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if current.Forward != nil && current.Forward.Mode == "bridge" {
		http.Error(w, "a bridge network has no address to configure", http.StatusBadRequest)
		return
	}
	next, err := updateNetworkXML(desc, conf)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	active, _ := netVir.IsActive()
	if _, err := hyper.NetworkDefineXML(next); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if active {
		if err := netVir.Destroy(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if err := netVir.Create(); err != nil {
			// The new definition did not start: put the old one back so the
			// network is not left down with a definition nobody verified.
			if _, restoreErr := hyper.NetworkDefineXML(desc); restoreErr == nil {
				if restored, lookupErr := hyper.LookupNetwork(id); lookupErr == nil {
					_ = restored.Create()
					_ = restored.Free()
				}
			}
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	ResponseMsg(w, 0, "success")
}

func (net Network) execute(w http.ResponseWriter, uuid, action string) {
	hyper, err := network.GetHyper()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	netvir, err := hyper.LookupNetwork(uuid)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	defer netvir.Free()

	switch action {
	case "start":
		if err := netvir.Create(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	case "destroy":
		if err := netvir.Destroy(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	case "remove":
		if err := netvir.Destroy(); err != nil {
			libstar.Warn("Network.Remove destroy %s", err)
		}
		if err := netvir.Undefine(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if err := schema.AUTOSTART.Remove(schema.AutostartNetwork, netvir.Name); err != nil {
			libstar.Warn("Network.Remove autostart %s", err)
		}
	default:
		http.Error(w, "unsupported action", http.StatusBadRequest)
		return
	}
	ResponseMsg(w, 0, "success")
}

func (net Network) Start(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	net.execute(w, uuid, "start")
}

func (net Network) Destroy(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	net.execute(w, uuid, "destroy")
}

func (net Network) Autostart(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	enable := GetQueryOne(r, "enable")
	on := !(enable == "false" || enable == "0" || enable == "no" || enable == "off")
	hyper, err := network.GetHyper()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	netvir, err := hyper.LookupNetwork(uuid)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	defer netvir.Free()
	if err := netvir.SetAutostart(on); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	ResponseMsg(w, 0, "success")
}

func (net Network) Remove(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	net.execute(w, uuid, "remove")
}

func (net Network) Delete(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	hyper, err := network.GetHyper()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	netvir, err := hyper.LookupNetwork(uuid)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer netvir.Free()
	if err := netvir.Destroy(); err != nil {
		libstar.Warn("Network.Delete %s", err)
	}
	if err := netvir.Undefine(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	ResponseMsg(w, 0, "success")
}
