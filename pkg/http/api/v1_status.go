package api

import (
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/event"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
)

// StatusV1 reports aggregated readiness for automation polling.
type StatusV1 struct{}

func (StatusV1) Router(router *mux.Router) {
	router.HandleFunc("/api/v1/instance/{id}/status", StatusV1{}.Get).Methods("GET")
}

type instanceStatus struct {
	State      string `json:"state"`
	Ready      bool   `json:"ready"`
	IP         string `json:"ip,omitempty"`
	GuestAgent string `json:"guestAgent"` // ok | unavailable | error
	SSH        struct {
		Port      int  `json:"port"`
		Reachable bool `json:"reachable"`
	} `json:"ssh"`
	// Labels, Environment and AgeSeconds let a read-only facts consumer map a
	// guest to its environment and decide whether a readiness check is still
	// inside its grace window.
	Labels      map[string]string `json:"labels,omitempty"`
	Environment string            `json:"environment,omitempty"`
	AgeSeconds  int64             `json:"ageSeconds"`
	CheckedAt   string            `json:"checkedAt"`
}

var readySeen = struct {
	sync.Mutex
	seen map[string]struct{}
}{seen: make(map[string]struct{})}

// markReady reports true the first time a guest becomes ready in this process.
func markReady(uuid string) bool {
	if uuid == "" {
		return false
	}
	readySeen.Lock()
	defer readySeen.Unlock()
	if _, ok := readySeen.seen[uuid]; ok {
		return false
	}
	readySeen.seen[uuid] = struct{}{}
	return true
}

func resetReady() {
	readySeen.Lock()
	defer readySeen.Unlock()
	readySeen.seen = make(map[string]struct{})
}

// dhcpIP falls back to DHCP leases for NAT networks when the guest agent is
// not available.
func dhcpIP(inst schema.Instance) string {
	leases := make(schema.DHCPLeases, 64)
	if err := (DHCPLease{}).Getx(leases); err != nil {
		return ""
	}
	for _, inf := range inst.Interfaces {
		if lease, ok := leases[inf.Address]; ok && lease.IPAddr != "" {
			return lease.IPAddr
		}
	}
	return ""
}

// Get returns state, IP, guest-agent and SSH reachability in one response.
func (StatusV1) Get(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	uuid, _ := GetArg(r, "id")
	dom := AccessInstance(w, r, uuid)
	if dom == nil {
		return
	}
	defer dom.Free()

	inst := compute.NewInstance(*dom)
	loadInstanceMeta(&inst)
	status := instanceStatus{
		State:       inst.State,
		GuestAgent:  "unavailable",
		Labels:      inst.Labels,
		Environment: inst.Labels[EnvironmentLabel],
	}
	if service.SERVICE.Meta != nil {
		if meta, ok := service.SERVICE.Meta.Get(inst.Name); ok {
			status.AgeSeconds = secondsSince(meta.CreatedAt)
		}
	}
	status.SSH.Port = 22

	if addr, err := dom.GetAgentIP(); err == nil {
		status.IP = addr
		status.GuestAgent = "ok"
	} else if dom.GuestPing() == nil {
		status.GuestAgent = "ok"
	}
	if status.IP == "" {
		status.IP = dhcpIP(inst)
	}
	if status.IP != "" {
		conn, err := net.DialTimeout("tcp", net.JoinHostPort(status.IP, "22"), time.Second)
		if err == nil {
			status.SSH.Reachable = true
			_ = conn.Close()
		}
	}
	status.Ready = inst.State == "running" && status.IP != "" && status.SSH.Reachable
	status.CheckedAt = time.Now().Format(time.RFC3339)

	if status.Ready && markReady(inst.UUID) {
		event.Publish(event.Event{
			Type: "instance.ready",
			User: automationUser(user),
			Node: "localhost",
			Data: map[string]interface{}{
				"name":   inst.Name,
				"uuid":   inst.UUID,
				"ip":     status.IP,
				"labels": inst.Labels,
			},
		})
	}
	ResponseJson(w, status)
}
