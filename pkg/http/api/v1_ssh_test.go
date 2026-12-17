package api

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/portmap"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

func withGuestAddress(t *testing.T, fn func(*compute.Domain) (string, bool, error)) {
	t.Helper()
	old := guestAddress
	guestAddress = fn
	t.Cleanup(func() { guestAddress = old })
}

func echoTCP(t *testing.T) (int, func()) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = io.Copy(c, c)
			}(conn)
		}
	}()
	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	value, _ := strconv.Atoi(port)
	return value, func() { _ = listener.Close() }
}

func TestV1SSHInfo(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"uuid-1": {Name: "ci-1", UUID: "uuid-1"},
	})
	withGuestAddress(t, func(*compute.Domain) (string, bool, error) {
		return "10.0.0.12", true, nil
	})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/uuid-1/ssh", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("ssh info = %d: %s", w.Code, w.Body.String())
	}
	var info struct {
		User          string   `json:"user"`
		IP            string   `json:"ip"`
		Command       string   `json:"command"`
		DirectCommand string   `json:"directCommand"`
		WebSSH        string   `json:"webssh"`
		Port          int      `json:"port"`
		BindAddresses []string `json:"bindAddresses"`
		DefaultBind   string   `json:"defaultBind"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.User != "ubuntu" || info.IP != "10.0.0.12" || info.Port != 22 {
		t.Fatalf("info = %+v", info)
	}
	if info.DefaultBind != "0.0.0.0" || len(info.BindAddresses) < 2 ||
		info.BindAddresses[0] != "127.0.0.1" || info.BindAddresses[1] != "0.0.0.0" {
		t.Fatalf("bind choices = %q %v", info.DefaultBind, info.BindAddresses)
	}
	if info.Command != "ssh ubuntu@10.0.0.12" || info.DirectCommand != info.Command {
		t.Fatalf("command = %q direct = %q", info.Command, info.DirectCommand)
	}
	if !strings.Contains(info.WebSSH, "target=10.0.0.12%3A22") {
		t.Fatalf("webssh = %q", info.WebSSH)
	}
	if !strings.Contains(info.WebSSH, "user=ubuntu") {
		t.Fatalf("webssh misses the suggested user = %q", info.WebSSH)
	}
}

func TestV1PortMapLifecycle(t *testing.T) {
	password := automationFixture(t)
	portmap.MGR.Close()
	t.Cleanup(portmap.MGR.Close)
	router := v1Router()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"uuid-1": {Name: "ci-1", UUID: "uuid-1"},
	})
	withGuestAddress(t, func(*compute.Domain) (string, bool, error) {
		return "127.0.0.1", true, nil
	})
	guestPort, stopEcho := echoTCP(t)
	defer stopEcho()

	body := `{"guestPort":` + strconv.Itoa(guestPort) + `,"protocol":"tcp","bind":"127.0.0.1"}`
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/instance/uuid-1/portmap", "admin", password, body))
	if w.Code != http.StatusCreated {
		t.Fatalf("add portmap = %d: %s", w.Code, w.Body.String())
	}
	var mapping struct {
		Id          string `json:"id"`
		Host        string `json:"host"`
		HostPort    int    `json:"hostPort"`
		ConnectHost string `json:"connectHost"`
		GuestPort   int    `json:"guestPort"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &mapping); err != nil {
		t.Fatal(err)
	}
	if mapping.Id == "" || mapping.HostPort == 0 || mapping.Host != "127.0.0.1" ||
		mapping.ConnectHost != "127.0.0.1" {
		t.Fatalf("mapping = %+v", mapping)
	}

	// A bind address that is not local is rejected before any forward starts.
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/instance/uuid-1/portmap", "admin", password,
		`{"guestPort":`+strconv.Itoa(guestPort)+`,"bind":"203.0.113.7"}`))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid_bind") {
		t.Fatalf("non-local bind = %d: %s", w.Code, w.Body.String())
	}

	// The forward actually carries bytes.
	conn, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(mapping.HostPort)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte("ssh")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 3)
	if _, err := io.ReadFull(conn, buf); err != nil || string(buf) != "ssh" {
		t.Fatalf("forward = %q, %v", buf, err)
	}
	_ = conn.Close()

	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/uuid-1/portmap", "admin", password, ""))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), mapping.Id) {
		t.Fatalf("list portmap = %d: %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("DELETE", "http://lightstar/api/v1/instance/uuid-1/portmap/"+mapping.Id, "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("delete portmap = %d: %s", w.Code, w.Body.String())
	}
	if _, ok := portmap.MGR.Get(mapping.Id); ok {
		t.Fatal("mapping still registered")
	}
}

func TestV1PortMapNeedsIP(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"uuid-1": {Name: "ci-1", UUID: "uuid-1"},
	})
	withGuestAddress(t, func(*compute.Domain) (string, bool, error) {
		return "", false, io.EOF
	})
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/instance/uuid-1/portmap", "admin", password, `{"guestPort":22}`))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("no-IP add = %d: %s", w.Code, w.Body.String())
	}
}

func TestAuthorizeSSHHost(t *testing.T) {
	oldList := listAccessibleDomains
	defer func() { listAccessibleDomains = oldList }()
	listAccessibleDomains = func(*schema.User) []compute.Domain {
		return []compute.Domain{{Name: "ci-1", UUID: "uuid-1"}}
	}
	oldAddr := guestAddress
	defer func() { guestAddress = oldAddr }()
	guestAddress = func(*compute.Domain) (string, bool, error) {
		return "10.0.0.12", true, nil
	}

	admin := schema.User{Type: "admin", Name: "admin"}
	if !AuthorizeSSHHost(admin, "10.0.0.12") {
		t.Fatal("guest address rejected")
	}
	if AuthorizeSSHHost(admin, "10.0.0.13") {
		t.Fatal("unknown host accepted")
	}
	if AuthorizeSSHHost(admin, "") {
		t.Fatal("empty host accepted")
	}
	guest := schema.User{Type: "guest", Name: "bob"}
	if AuthorizeSSHHost(guest, "10.0.0.12") {
		t.Fatal("unassigned guest accepted")
	}
}

func TestManualSSHAddress(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"uuid-1": {Name: "ci-1", UUID: "uuid-1"},
	})
	if err := service.SERVICE.Meta.Set(service.InstanceMeta{Name: "ci-1", Owner: "admin"}); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("PUT", "http://lightstar/api/v1/instance/uuid-1/ssh/address",
		"admin", password, `{"host":"192.168.50.10","port":2222,"user":"dev"}`))
	if w.Code != http.StatusOK {
		t.Fatalf("set address = %d: %s", w.Code, w.Body.String())
	}
	var info struct {
		Manual  bool   `json:"manual"`
		IP      string `json:"ip"`
		Port    int    `json:"port"`
		User    string `json:"user"`
		Command string `json:"command"`
		WebSSH  string `json:"webssh"`
		Address *struct {
			Host string `json:"host"`
			Port int    `json:"port"`
			User string `json:"user"`
		} `json:"address"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if !info.Manual || info.IP != "192.168.50.10" || info.Port != 2222 || info.User != "dev" {
		t.Fatalf("info = %+v", info)
	}
	if info.Command != "ssh -p 2222 dev@192.168.50.10" {
		t.Fatalf("command = %q", info.Command)
	}
	if !strings.Contains(info.WebSSH, "192.168.50.10%3A2222") {
		t.Fatalf("webssh = %q", info.WebSSH)
	}
	if info.Address == nil || info.Address.Host != "192.168.50.10" || info.Address.Port != 2222 {
		t.Fatalf("address = %+v", info.Address)
	}

	// Non-IP hosts are rejected to keep the WS tunnel target explicit.
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("PUT", "http://lightstar/api/v1/instance/uuid-1/ssh/address",
		"admin", password, `{"host":"example.com","port":22}`))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid host = %d: %s", w.Code, w.Body.String())
	}

	// Clearing falls back to automatic detection.
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("DELETE", "http://lightstar/api/v1/instance/uuid-1/ssh/address", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("clear address = %d: %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/uuid-1/ssh", "admin", password, ""))
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), `"manual":true`) {
		t.Fatalf("ssh after clear = %d: %s", w.Code, w.Body.String())
	}
}

func TestManualSSHAddressAllowedForWebSocket(t *testing.T) {
	password := automationFixture(t)
	_ = password
	oldList := listAccessibleDomains
	defer func() { listAccessibleDomains = oldList }()
	listAccessibleDomains = func(*schema.User) []compute.Domain {
		return []compute.Domain{{Name: "ci-1", UUID: "uuid-1"}}
	}
	oldAddr := guestAddress
	defer func() { guestAddress = oldAddr }()
	guestAddress = func(*compute.Domain) (string, bool, error) {
		return "10.0.0.12", true, nil
	}
	if err := service.SERVICE.Meta.Set(service.InstanceMeta{
		Name:       "ci-1",
		Owner:      "admin",
		SSHAddress: &schema.SSHAddress{Host: "192.168.50.10", Port: 2222},
	}); err != nil {
		t.Fatal(err)
	}
	admin := schema.User{Type: "admin", Name: "admin"}
	if !AuthorizeSSHHost(admin, "192.168.50.10") {
		t.Fatal("manual address rejected by WS authorization")
	}
	if AuthorizeSSHHost(admin, "192.168.50.11") {
		t.Fatal("unknown address accepted by WS authorization")
	}
}

func TestSSHWebURL(t *testing.T) {
	cases := []struct {
		host string
		port int
		user string
		want string
	}{
		{"10.0.0.12", 0, "ubuntu", "/static/sshy/index.html?target=10.0.0.12%3A22&user=ubuntu"},
		{"10.0.0.12", 2222, "", "/static/sshy/index.html?target=10.0.0.12%3A2222"},
		{"guest.example", 22, "dev user", "/static/sshy/index.html?target=guest.example%3A22&user=dev+user"},
	}
	for _, tc := range cases {
		if got := sshWebURL(tc.host, tc.port, tc.user); got != tc.want {
			t.Fatalf("sshWebURL(%q, %d, %q) = %q, want %q", tc.host, tc.port, tc.user, got, tc.want)
		}
	}
}

func TestParseSSHHostKeys(t *testing.T) {
	out := []byte("# 10.0.0.12:22 SSH-2.0-OpenSSH_9.9\n" +
		"10.0.0.12 ssh-ed25519 AAAAC3Nza\n" +
		"10.0.0.12 ssh-ed25519 AAAAC3Nza\n" +
		"10.0.0.12 ecdsa-sha2-nistp256 AAAAE2Vj\n" +
		"10.0.0.12 garbage AAAA\n" +
		"not a host key line\n")
	got := parseSSHHostKeys(out)
	want := "ssh-ed25519 AAAAC3Nza|ecdsa-sha2-nistp256 AAAAE2Vj"
	if strings.Join(got, "|") != want {
		t.Fatalf("parseSSHHostKeys = %v, want %s", got, want)
	}
}

func TestKnownHostsLines(t *testing.T) {
	cases := []struct {
		host string
		port int
		want string
	}{
		{"10.0.0.12", 22, "10.0.0.12 ssh-ed25519 AAAA\n"},
		{"10.0.0.12", 0, "10.0.0.12 ssh-ed25519 AAAA\n"},
		{"10.0.0.12", 2222, "[10.0.0.12]:2222 ssh-ed25519 AAAA\n"},
		{"2001:db8::1", 22, "2001:db8::1 ssh-ed25519 AAAA\n"},
		{"2001:db8::1", 2200, "[2001:db8::1]:2200 ssh-ed25519 AAAA\n"},
	}
	for _, tc := range cases {
		if got := knownHostsLines(tc.host, tc.port, []string{"ssh-ed25519 AAAA"}); got != tc.want {
			t.Fatalf("knownHostsLines(%q, %d) = %q, want %q", tc.host, tc.port, got, tc.want)
		}
	}
	if got := knownHostsLines("10.0.0.12", 22, nil); got != "" {
		t.Fatalf("knownHostsLines with no keys = %q", got)
	}
}

func TestSSHKnownHostsForEndpoint(t *testing.T) {
	old := scanSSHHostKeys
	t.Cleanup(func() { scanSSHHostKeys = old })
	scanned := ""
	scanSSHHostKeys = func(host string, port int) []string {
		scanned = host + ":" + strconv.Itoa(port)
		return []string{"ssh-ed25519 AAAA"}
	}
	got := sshKnownHostsFor("10.0.0.12", 22, "192.0.2.10", 2222)
	if scanned != "10.0.0.12:22" {
		t.Fatalf("scan target = %q", scanned)
	}
	if got != "[192.0.2.10]:2222 ssh-ed25519 AAAA\n" {
		t.Fatalf("known hosts = %q", got)
	}
}

func TestSSHBundleKnownHosts(t *testing.T) {
	automationFixture(t)
	oldState, oldReach, oldScan, oldAddr := guestInstanceState, sshReachableAddr, scanSSHHostKeys, guestAddress
	t.Cleanup(func() {
		guestInstanceState, sshReachableAddr, scanSSHHostKeys, guestAddress = oldState, oldReach, oldScan, oldAddr
	})
	guestInstanceState = func(dom *compute.Domain) schema.Instance {
		return schema.Instance{Name: dom.Name, UUID: dom.UUID, State: "running"}
	}
	guestAddress = func(*compute.Domain) (string, bool, error) { return "10.0.0.12", true, nil }
	sshReachableAddr = func(host string, port int) bool {
		return (host == "10.0.0.12" && port == 22) || (host == "192.168.50.10" && port == 2222)
	}
	scanned := ""
	scanSSHHostKeys = func(host string, port int) []string {
		scanned = host + ":" + strconv.Itoa(port)
		return []string{"ssh-ed25519 AAAA"}
	}

	info := sshInfoFor(&compute.Domain{Name: "ci-1", UUID: "uuid-1"})
	if info.KnownHosts != "10.0.0.12 ssh-ed25519 AAAA\n" || scanned != "10.0.0.12:22" {
		t.Fatalf("bundle known hosts = %q (scanned %q)", info.KnownHosts, scanned)
	}

	// A manual endpoint is scanned at the address the client dials and gets a
	// bracketed known_hosts entry when the port is not 22.
	if err := service.SERVICE.Meta.Set(service.InstanceMeta{
		Name:       "ci-1",
		Owner:      "admin",
		SSHAddress: &schema.SSHAddress{Host: "192.168.50.10", Port: 2222},
	}); err != nil {
		t.Fatal(err)
	}
	info = sshInfoFor(&compute.Domain{Name: "ci-1", UUID: "uuid-1"})
	if info.KnownHosts != "[192.168.50.10]:2222 ssh-ed25519 AAAA\n" || scanned != "192.168.50.10:2222" {
		t.Fatalf("manual known hosts = %q (scanned %q)", info.KnownHosts, scanned)
	}
}
