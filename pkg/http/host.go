package http

import (
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/danieldin95/lightstar/pkg/http/api"
	"github.com/danieldin95/lightstar/pkg/http/client"
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
)

type Host struct {
}

// hostFilter carries the signed-in user and the zone name to the response
// filter, which runs after the request has been rewritten to the remote path.
type hostFilter struct {
	user schema.User
	host string
}

func (h Host) Router(router *mux.Router) {
	router.PathPrefix("/host/{name}/api/").HandlerFunc(h.Handle).Methods("GET")
	router.PathPrefix("/host/{name}/api/").HandlerFunc(h.Handle).Methods("POST")
	router.PathPrefix("/host/{name}/api/").HandlerFunc(h.Handle).Methods("PUT")
	router.PathPrefix("/host/{name}/api/").HandlerFunc(h.Handle).Methods("DELETE")
	router.PathPrefix("/host/{name}/ext/").HandlerFunc(h.Handle).Methods("GET")
}

func (h Host) filterInstance(r *http.Response, w http.ResponseWriter, data *hostFilter) {
	all := schema.ListInstance{
		Items: make([]schema.Instance, 0, 32),
	}
	if err := libstar.GetJSON(r.Body, &all); err != nil {
		libstar.Warn("Host.Filter %s", r.Request.URL)
		return
	}
	list := schema.ListInstance{
		Items: make([]schema.Instance, 0, 32),
	}
	for _, item := range all.Items {
		if api.CanAccessInstance(&data.user, data.host, item.UUID, item.Name) {
			list.Items = append(list.Items, item)
		}
	}
	sort.SliceStable(list.Items, func(i, j int) bool {
		return list.Items[i].Name < list.Items[j].Name
	})
	list.Metadata.Size = len(list.Items)
	list.Metadata.Total = len(list.Items)
	api.ResponseJson(w, list)
}

func (h Host) filterPort(r *http.Response, w http.ResponseWriter, data *hostFilter) {
	all := schema.ListInterface{
		Items: make([]schema.Interface, 0, 32),
	}
	if err := libstar.GetJSON(r.Body, &all); err != nil {
		libstar.Warn("Host.Filter %s", r.Request.URL)
		return
	}
	list := schema.ListInterface{
		Items: make([]schema.Interface, 0, 32),
	}
	for _, item := range all.Items {
		if api.CanAccessInstance(&data.user, data.host, item.Domain.UUID, item.Domain.Name) {
			list.Items = append(list.Items, item)
		}
	}
	list.Metadata.Size = len(list.Items)
	list.Metadata.Total = len(list.Items)
	api.ResponseJson(w, list)
}

func (h Host) Filter(r *http.Response, w http.ResponseWriter, data interface{}) bool {
	req := r.Request
	filter, ok := data.(*hostFilter)
	if !ok || filter == nil || req == nil || req.Method != "GET" {
		return false
	}
	libstar.Debug("Host.Filter %s %s %s", filter.user.Name, req.Method, req.URL.Path)
	if r.StatusCode != http.StatusOK {
		return false
	}
	u := strings.Split(req.URL.Path, "/")
	switch {
	case len(u) == 3 && u[1] == "api" && u[2] == "instance":
		h.filterInstance(r, w, filter)
		return true
	case len(u) == 4 && u[1] == "api" && u[2] == "instance" && u[3] == "stats":
		h.filterInstanceStats(r, w, filter)
		return true
	case len(u) == 3 && u[1] == "api" && u[2] == "hyper":
		h.filterHyper(r, w, filter)
		return true
	case len(u) == 4 && u[1] == "api" && u[2] == "hyper" && u[3] == "statics":
		if filter.user.Type != "admin" {
			h.filterStatics(r, w, filter)
			return true
		}
	case len(u) == 5 && u[1] == "api" && u[2] == "network" && u[4] == "interface":
		h.filterPort(r, w, filter)
		return true
	}
	return false
}

// filterHyper keeps the remote host facts but replaces the identity the zone
// reported. The zone answers with its own administrator credentials, so the
// response would otherwise expose the zone account and turn a guest UI into an
// administrator UI.
func (h Host) filterHyper(r *http.Response, w http.ResponseWriter, data *hostFilter) {
	index := schema.Index{}
	if err := libstar.GetJSON(r.Body, &index); err != nil {
		libstar.Warn("Host.filterHyper %s", r.Request.URL)
		return
	}
	index.User = service.PublicUser(data.user)
	api.ResponseJson(w, index)
}

// filterInstances returns the guest list visible to the requesting user.
func (h Host) filterInstances(data *hostFilter) []schema.Instance {
	node := service.SERVICE.Zone.Get(data.host)
	if node == nil {
		return nil
	}
	items, err := remoteInstances(node)
	if err != nil {
		libstar.Warn("Host.filterInstances %s: %s", data.host, err)
		return nil
	}
	list := make([]schema.Instance, 0, len(items))
	for _, item := range items {
		if api.CanAccessInstance(&data.user, data.host, item.UUID, item.Name) {
			list = append(list, item)
		}
	}
	return list
}

// filterInstanceStats recomputes the aggregate counters from the filtered
// guests only; the zone's response was produced with administrator rights.
func (h Host) filterInstanceStats(r *http.Response, w http.ResponseWriter, data *hostFilter) {
	stats := schema.InstancesStats{}
	for _, obj := range h.filterInstances(data) {
		stats.AllocMem += obj.MaxMem
		stats.AllocCpu += obj.MaxCpu
		switch obj.State {
		case "running":
			stats.Running++
			stats.OccupiedMem += obj.MaxMem
			stats.OccupiedCpu += obj.MaxCpu
		case "shutoff":
			stats.Shutdown++
		default:
			stats.Others++
		}
		for _, disk := range obj.Disks {
			stats.AllocStorage += disk.Volume.Capacity
		}
	}
	api.ResponseJson(w, stats)
}

// filterStatics keeps only the guest and port counters of the assigned guests;
// datastore and network counters are host-wide administrator data.
func (h Host) filterStatics(r *http.Response, w http.ResponseWriter, data *hostFilter) {
	stats := schema.Statics{}
	for _, obj := range h.filterInstances(data) {
		switch obj.State {
		case "running":
			stats.Instance.Active++
		case "shutdown":
			stats.Instance.Inactive++
		default:
			stats.Instance.Unknown++
		}
		for _, port := range obj.Interfaces {
			if port.Device == "" {
				stats.Ports.Inactive++
			} else {
				stats.Ports.Active++
			}
			stats.Ports.Total++
		}
		stats.Instance.Total++
	}
	api.ResponseJson(w, stats)
}

// instanceID extracts the guest id from a proxied API path. Collection paths
// such as /api/instance and /api/instance/stats return false.
func instanceID(path string) (string, bool) {
	const prefix = "/api/instance/"
	if !strings.HasPrefix(path, prefix) {
		return "", false
	}
	id := strings.SplitN(strings.TrimPrefix(path, prefix), "/", 2)[0]
	if id == "" || id == "stats" {
		return "", false
	}
	return id, true
}

// remoteInstances lists every guest on a configured zone. The manager calls
// the zone with its stored credentials, so the response is not filtered for the
// end user.
func remoteInstances(node *schema.Host) ([]schema.Instance, error) {
	cl := client.Client{
		Auth: libstar.Auth{
			Type:     "basic",
			Username: node.Username,
			Password: node.Password,
		},
		Host: node.Url,
	}
	list := schema.ListInstance{}
	if err := (client.Instance{Client: cl}).Get(&list); err != nil {
		return nil, err
	}
	return list.Items, nil
}

// remoteInstance resolves a guest on a configured zone by UUID or name.
func remoteInstance(node *schema.Host, id string) (*schema.Instance, error) {
	items, err := remoteInstances(node)
	if err != nil {
		return nil, err
	}
	for i := range items {
		if items[i].UUID == id || items[i].Name == id {
			return &items[i], nil
		}
	}
	return nil, fmt.Errorf("instance not found")
}

// allowInstance verifies a non-admin may act on a guest through the manager.
func (h Host) allowInstance(user schema.User, host, id string) bool {
	if user.Type == "admin" {
		return true
	}
	node := service.SERVICE.Zone.Get(host)
	if node == nil {
		return false
	}
	inst, err := remoteInstance(node, id)
	if err != nil {
		libstar.Warn("Host.allowInstance %s/%s: %s", host, id, err)
		return false
	}
	return api.CanAccessInstance(&user, host, inst.UUID, inst.Name)
}

func (h Host) Handle(w http.ResponseWriter, r *http.Request) {
	user, ok := api.GetUser(r)
	if !ok {
		http.Error(w, "Authorization Required", http.StatusUnauthorized)
		return
	}
	name, _ := api.GetArg(r, "name")
	path := strings.TrimPrefix(r.URL.Path, "/host/"+name)
	if r.Method != http.MethodGet && (path == "/api/bridge" || strings.HasPrefix(path, "/api/bridge/")) && user.Type != "admin" {
		http.Error(w, "administrator access required", http.StatusForbidden)
		return
	}
	// The zone is called with its own administrator credentials, so ownership
	// for direct guest reads and actions has to be enforced here.
	if user.Type != "admin" {
		if id, ok := instanceID(path); ok && !h.allowInstance(user, name, id) {
			http.Error(w, "access to instance denied", http.StatusForbidden)
			return
		}
	}
	node := service.SERVICE.Zone.Get(name)
	if node == nil {
		http.Error(w, "host not found", http.StatusNotFound)
		return
	}

	r.Header.Del("cookie")
	pri := &libstar.ProxyUrl{
		Proxy: libstar.Proxy{
			Prefix: "/host/" + name,
			Server: node.Url,
			Auth: libstar.Auth{
				Type:     "basic",
				Username: node.Username,
				Password: node.Password,
			},
		},
		Filter: h.Filter,
		Data:   &hostFilter{user: user, host: name},
	}
	pri.Initialize()
	pri.Handler(w, r)
}
