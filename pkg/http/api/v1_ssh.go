package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/portmap"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
)

// publicHost is the address users should dial for port mappings. It only
// changes the returned connect address; the listener uses the mapping's bind
// address (all interfaces by default).
var publicHost string

// SetPublicHost configures the externally reachable host name for SSH and port
// mapping responses (lightstar --public:host).
func SetPublicHost(host string) {
	publicHost = strings.TrimSpace(host)
}

// PublicHost returns the configured public host.
func PublicHost() string {
	return publicHost
}

func mappingHost(mapping portmap.Mapping) string {
	if publicHost != "" {
		return publicHost
	}
	host := mapping.HostAddr
	if host == "" || host == "0.0.0.0" || host == "::" {
		return "127.0.0.1"
	}
	return host
}

// portmapBindAddresses lists the local addresses an operator can bind a port
// mapping to: loopback, the wildcards and every non-loopback host address.
func portmapBindAddresses() []string {
	seen := map[string]bool{"127.0.0.1": true, "0.0.0.0": true}
	out := []string{"127.0.0.1", "0.0.0.0"}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return out
	}
	var extra []string
	for _, addr := range addrs {
		ipnet, ok := addr.(*net.IPNet)
		if !ok {
			continue
		}
		ip := ipnet.IP
		if ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() {
			continue
		}
		text := ip.String()
		if seen[text] {
			continue
		}
		seen[text] = true
		extra = append(extra, text)
	}
	sort.Strings(extra)
	return append(out, extra...)
}

// localBindAddress accepts loopback and wildcard addresses plus any address
// assigned to a host interface; anything else cannot be listened on locally.
func localBindAddress(bind string) bool {
	ip := net.ParseIP(bind)
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsUnspecified() {
		return true
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, addr := range addrs {
		if ipnet, ok := addr.(*net.IPNet); ok && ipnet.IP.Equal(ip) {
			return true
		}
	}
	return false
}

// guestAddress resolves the guest IP, preferring qemu-guest-agent and falling
// back to the NAT DHCP lease.
var guestAddress = func(dom *compute.Domain) (ip string, viaAgent bool, err error) {
	inst := compute.NewInstance(*dom)
	if addr, err := dom.GetAgentIP(); err == nil && addr != "" {
		return addr, true, nil
	}
	if addr := dhcpIP(inst); addr != "" {
		return addr, false, nil
	}
	return "", false, fmt.Errorf("guest has no IP address yet")
}

// guestLoginUser suggests the SSH user from the template that created the guest.
func guestLoginUser(name string) string {
	if service.SERVICE.Meta != nil {
		if meta, ok := service.SERVICE.Meta.Get(name); ok {
			if templateName := meta.Labels[TemplateLabel]; templateName != "" && service.SERVICE.Templates != nil {
				if template, ok := service.SERVICE.Templates.Get(templateName); ok && template.DefaultUser != "" {
					return template.DefaultUser
				}
			}
		}
	}
	return "ubuntu"
}

// sshCommand renders the shell command for a host/port pair.
func sshCommand(user, host string, port int) string {
	if port == 22 || port == 0 {
		return fmt.Sprintf("ssh %s@%s", user, host)
	}
	return fmt.Sprintf("ssh -p %d %s@%s", port, user, host)
}

// sshWebURL builds the WebSSH link. The suggested login user is passed along as
// a hint for the login form; the password or private key never leaves the
// browser.
func sshWebURL(host string, port int, user string) string {
	if port == 0 {
		port = 22
	}
	query := url.Values{}
	query.Set("target", net.JoinHostPort(host, strconv.Itoa(port)))
	if user != "" {
		query.Set("user", user)
	}
	return "/static/sshy/index.html?" + query.Encode()
}

func sshReachableAddr(host string, port int) bool {
	if host == "" {
		return false
	}
	if port == 0 {
		port = 22
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), time.Second)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// SshV1 exposes SSH access information and userspace port mappings.
type SshV1 struct{}

func (SshV1) Router(router *mux.Router) {
	router.HandleFunc("/api/v1/instance/{id}/ssh", SshV1{}.Info).Methods("GET")
	router.HandleFunc("/api/v1/instance/{id}/ssh/address", SshV1{}.SetAddress).Methods("PUT")
	router.HandleFunc("/api/v1/instance/{id}/ssh/address", SshV1{}.ClearAddress).Methods("DELETE")
	router.HandleFunc("/api/v1/instance/{id}/portmap", SshV1{}.PortMapList).Methods("GET")
	router.HandleFunc("/api/v1/instance/{id}/portmap", SshV1{}.PortMapAdd).Methods("POST")
	router.HandleFunc("/api/v1/instance/{id}/portmap/{mapId}", SshV1{}.PortMapDelete).Methods("DELETE")
}

type sshInfo struct {
	Name          string             `json:"name"`
	UUID          string             `json:"uuid"`
	State         string             `json:"state"`
	Ready         bool               `json:"ready"`
	IP            string             `json:"ip,omitempty"`
	User          string             `json:"user"`
	Port          int                `json:"port"`
	Host          string             `json:"host,omitempty"`
	Command       string             `json:"command,omitempty"`
	DirectCommand string             `json:"directCommand,omitempty"`
	ConfigSnippet string             `json:"configSnippet,omitempty"`
	WebSSH        string             `json:"webssh,omitempty"`
	Manual        bool               `json:"manual,omitempty"`
	Address       *schema.SSHAddress `json:"address,omitempty"`
	Portmaps      []portmap.Mapping  `json:"portmaps"`
	// BindAddresses lists the local addresses a port mapping can listen on;
	// DefaultBind is what a mapping binds to when the client sends no choice.
	BindAddresses []string `json:"bindAddresses"`
	DefaultBind   string   `json:"defaultBind"`
}

// Info returns the connection bundle for one guest.
func (SshV1) Info(w http.ResponseWriter, r *http.Request) {
	if _, ok := GetUser(r); !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	id, _ := GetArg(r, "id")
	dom := AccessInstance(w, r, id)
	if dom == nil {
		return
	}
	defer dom.Free()
	ResponseJson(w, sshInfoFor(dom))
}

// sshInfoFor builds the SSH access bundle for a guest handle.
func sshInfoFor(dom *compute.Domain) sshInfo {
	inst := compute.NewInstance(*dom)
	info := sshInfo{
		Name:          inst.Name,
		UUID:          inst.UUID,
		State:         inst.State,
		User:          guestLoginUser(inst.Name),
		Port:          22,
		Portmaps:      portmap.MGR.List(inst.UUID),
		BindAddresses: portmapBindAddresses(),
		DefaultBind:   portmap.MGR.DefaultBind(),
	}
	// A manually recorded address wins: images without cloud-init or guests
	// reached through a different address/port can still be accessed.
	var manual *schema.SSHAddress
	if service.SERVICE.Meta != nil {
		if meta, ok := service.SERVICE.Meta.Get(inst.Name); ok {
			manual = meta.SSHAddress
		}
	}
	if manual != nil && manual.Host != "" {
		port := manual.Port
		if port <= 0 || port > 65535 {
			port = 22
		}
		user := info.User
		if manual.User != "" {
			user = manual.User
		}
		info.IP = manual.Host
		info.Port = port
		info.User = user
		info.Manual = true
		info.Address = manual
		info.DirectCommand = sshCommand(user, manual.Host, port)
		info.Command = info.DirectCommand
		info.WebSSH = sshWebURL(manual.Host, port, user)
		info.Ready = inst.State == "running" && sshReachableAddr(manual.Host, port)
		return info
	}
	ip, _, err := guestAddress(dom)
	if err == nil && ip != "" {
		info.IP = ip
		info.DirectCommand = fmt.Sprintf("ssh %s@%s", info.User, ip)
		info.WebSSH = sshWebURL(ip, 22, info.User)
	}
	// Prefer an existing forward for SSH when one is configured.
	for _, mapping := range info.Portmaps {
		if mapping.GuestPort != 22 {
			continue
		}
		info.Host = mappingHost(mapping)
		info.Port = mapping.HostPort
		info.Command = fmt.Sprintf("ssh -p %d %s@%s", mapping.HostPort, info.User, info.Host)
		info.ConfigSnippet = fmt.Sprintf("Host %s\n  HostName %s\n  Port %d\n  User %s\n",
			inst.Name, info.Host, mapping.HostPort, info.User)
		break
	}
	if info.Command == "" && info.DirectCommand != "" {
		info.Command = info.DirectCommand
	}
	info.Ready = inst.State == "running" && info.IP != "" && sshReachableAddr(info.IP, 22)
	return info
}

// canManageSSHAddress keeps address overrides with the guest owner or an
// administrator; an assigned guest user cannot point the tunnel elsewhere.
func canManageSSHAddress(user schema.User, inst schema.Instance) bool {
	if IsAdmin(user) {
		return true
	}
	if service.SERVICE.Meta == nil {
		return false
	}
	meta, ok := service.SERVICE.Meta.Get(inst.Name)
	return ok && meta.Owner != "" && meta.Owner == user.Name
}

type sshAddressRequest struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	User string `json:"user"`
}

// SetAddress stores a manual SSH endpoint for a guest.
func (SshV1) SetAddress(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	id, _ := GetArg(r, "id")
	dom := AccessInstance(w, r, id)
	if dom == nil {
		return
	}
	defer dom.Free()
	inst := compute.NewInstance(*dom)
	if !canManageSSHAddress(user, inst) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "only the owner or an administrator can set the SSH address")
		return
	}
	req := sshAddressRequest{}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	host := strings.TrimSpace(req.Host)
	if net.ParseIP(host) == nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_host", "host must be an IP address")
		return
	}
	port := req.Port
	if port == 0 {
		port = 22
	}
	if port < 1 || port > 65535 {
		ErrorJson(w, http.StatusBadRequest, "invalid_port", "port must be between 1 and 65535")
		return
	}
	loginUser := strings.TrimSpace(req.User)
	if loginUser != "" && (len(loginUser) > 64 || strings.ContainsAny(loginUser, " \t\r\n:/")) {
		ErrorJson(w, http.StatusBadRequest, "invalid_user", "invalid SSH user")
		return
	}
	if service.SERVICE.Meta == nil {
		ErrorJson(w, http.StatusServiceUnavailable, "meta_store", "instance metadata is not available")
		return
	}
	meta := service.InstanceMeta{Name: inst.Name}
	if old, ok := service.SERVICE.Meta.Get(inst.Name); ok {
		meta = old
	}
	meta.Name = inst.Name
	meta.SSHAddress = &schema.SSHAddress{Host: host, Port: port, User: loginUser}
	if err := service.SERVICE.Meta.Set(meta); err != nil {
		ErrorJson(w, http.StatusInternalServerError, "meta_store", err.Error())
		return
	}
	ResponseJson(w, sshInfoFor(dom))
}

// ClearAddress removes the manual SSH endpoint and falls back to detection.
func (SshV1) ClearAddress(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	id, _ := GetArg(r, "id")
	dom := AccessInstance(w, r, id)
	if dom == nil {
		return
	}
	defer dom.Free()
	inst := compute.NewInstance(*dom)
	if !canManageSSHAddress(user, inst) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "only the owner or an administrator can clear the SSH address")
		return
	}
	if service.SERVICE.Meta != nil {
		if meta, ok := service.SERVICE.Meta.Get(inst.Name); ok && meta.SSHAddress != nil {
			meta.SSHAddress = nil
			if err := service.SERVICE.Meta.Set(meta); err != nil {
				ErrorJson(w, http.StatusInternalServerError, "meta_store", err.Error())
				return
			}
		}
	}
	ResponseJson(w, sshInfoFor(dom))
}

func (SshV1) PortMapList(w http.ResponseWriter, r *http.Request) {
	if _, ok := GetUser(r); !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	id, _ := GetArg(r, "id")
	dom := AccessInstance(w, r, id)
	if dom == nil {
		return
	}
	defer dom.Free()
	inst := compute.NewInstance(*dom)
	items := portmap.MGR.List(inst.UUID)
	out := make([]portMapResponse, 0, len(items))
	for _, item := range items {
		out = append(out, newPortMapResponse(item))
	}
	ResponseJson(w, struct {
		Items []portMapResponse `json:"items"`
		Total int               `json:"total"`
	}{Items: out, Total: len(out)})
}

type portMapRequest struct {
	GuestPort int    `json:"guestPort"`
	Protocol  string `json:"protocol"`
	// Bind is the local address the forward listens on. Empty keeps the
	// configured default (all interfaces unless changed).
	Bind string `json:"bind"`
}

type portMapResponse struct {
	portmap.Mapping
	ConnectHost string `json:"connectHost"`
	Command     string `json:"command,omitempty"`
	URL         string `json:"url,omitempty"`
}

func newPortMapResponse(mapping portmap.Mapping) portMapResponse {
	host := mappingHost(mapping)
	out := portMapResponse{Mapping: mapping, ConnectHost: host}
	if mapping.GuestPort == 22 {
		out.Command = fmt.Sprintf("ssh -p %d <user>@%s", mapping.HostPort, host)
	}
	out.URL = fmt.Sprintf("tcp://%s:%d", host, mapping.HostPort)
	return out
}

// PortMapAdd forwards one guest TCP port to a host port.
func (SshV1) PortMapAdd(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	if !HasScope(user, service.ScopeInstanceRW) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "instance:rw scope required")
		return
	}
	req := portMapRequest{}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	if req.GuestPort < 1 || req.GuestPort > 65535 {
		ErrorJson(w, http.StatusBadRequest, "invalid_port", "guestPort must be between 1 and 65535")
		return
	}
	bind := strings.TrimSpace(req.Bind)
	if bind != "" && !localBindAddress(bind) {
		ErrorJson(w, http.StatusBadRequest, "invalid_bind",
			"bind must be a loopback, wildcard or local address")
		return
	}
	id, _ := GetArg(r, "id")
	dom := AccessInstance(w, r, id)
	if dom == nil {
		return
	}
	defer dom.Free()
	inst := compute.NewInstance(*dom)
	ip, _, err := guestAddress(dom)
	if err != nil || ip == "" {
		ErrorJson(w, http.StatusUnprocessableEntity, "guest_not_ready",
			"the guest has no IP address yet; wait until it is SSH-ready")
		return
	}
	// Restarting a guest can change its IP; drop forwards pointing at the old
	// address before adding the new one.
	for _, mapping := range portmap.MGR.List(inst.UUID) {
		if mapping.GuestIP != ip {
			portmap.MGR.Del(mapping.Id)
		}
	}
	mapping, err := portmap.MGR.AddBind(inst.Name, inst.UUID, ip, req.GuestPort, req.Protocol, bind)
	if err != nil {
		ErrorJson(w, http.StatusConflict, "portmap_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, newPortMapResponse(mapping))
}

// PortMapDelete removes one forward, ensuring it belongs to the guest.
func (SshV1) PortMapDelete(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	if !HasScope(user, service.ScopeInstanceRW) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "instance:rw scope required")
		return
	}
	id, _ := GetArg(r, "id")
	dom := AccessInstance(w, r, id)
	if dom == nil {
		return
	}
	defer dom.Free()
	inst := compute.NewInstance(*dom)
	mapId, _ := GetArg(r, "mapId")
	mapping, ok := portmap.MGR.Get(mapId)
	if !ok || mapping.Instance != inst.UUID {
		ErrorJson(w, http.StatusNotFound, "not_found", "port mapping not found")
		return
	}
	portmap.MGR.Del(mapId)
	ResponseJson(w, map[string]string{"message": "deleted"})
}

// AuthorizeSSHHost reports whether the user may open a raw TCP tunnel to host
// through /ext/ws/proxy. Only addresses of guests the user can access are
// allowed, so an authenticated session cannot reach arbitrary hosts.
func AuthorizeSSHHost(user schema.User, host string) bool {
	host = strings.TrimSpace(host)
	if host == "" {
		return false
	}
	for _, dom := range listAccessibleDomains(&user) {
		domain := dom
		if !CanAccessInstance(&user, "", domain.UUID, domain.Name) {
			continue
		}
		if service.SERVICE.Meta != nil {
			if meta, ok := service.SERVICE.Meta.Get(domain.Name); ok &&
				meta.SSHAddress != nil && meta.SSHAddress.Host == host {
				return true
			}
		}
		if ip, _, err := guestAddress(&domain); err == nil && ip == host {
			return true
		}
	}
	return false
}

// listAccessibleDomains is a variable so authorization tests can inject data.
var listAccessibleDomains = func(user *schema.User) []compute.Domain {
	domains, err := compute.ListDomains()
	if err != nil {
		return nil
	}
	out := make([]compute.Domain, 0, len(domains))
	for _, dom := range domains {
		if CanAccessInstance(user, "", dom.UUID, dom.Name) {
			out = append(out, dom)
		}
	}
	return out
}
