// Package portmap forwards a host port to a guest TCP port with a userspace
// proxy. It is intentionally local-only: the proxy runs in the LightStar
// process and dials the guest address directly.
package portmap

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strings"
	"sync"
	"time"
)

// Mapping is one live host-port to guest-port forward.
type Mapping struct {
	Id        string `json:"id"`
	Instance  string `json:"instance"` // guest UUID (or name for legacy)
	Name      string `json:"name"`
	Protocol  string `json:"protocol"`
	GuestIP   string `json:"guestIp"`
	GuestPort int    `json:"guestPort"`
	HostAddr  string `json:"host"`
	HostPort  int    `json:"hostPort"`
	CreatedAt string `json:"createdAt"`
}

// Target returns the guest dial address.
func (m Mapping) Target() string {
	return net.JoinHostPort(m.GuestIP, fmt.Sprintf("%d", m.GuestPort))
}

type entry struct {
	mapping  Mapping
	listener net.Listener
	conns    map[net.Conn]struct{}
}

// Manager owns the live mappings. It is safe for concurrent use.
type Manager struct {
	Lock     sync.Mutex
	Bind     string
	PortLow  int
	PortHigh int
	entries  map[string]*entry
}

// MGR is the process-wide manager. New mappings listen on every interface by
// default; callers may still choose loopback or one host address per mapping.
var MGR = NewManager("0.0.0.0", 9000, 9999)

// NewManager creates a manager. The bind address is the default for mappings
// that do not choose one; pass "127.0.0.1" for loopback-only forwards.
func NewManager(bind string, low, high int) *Manager {
	if low <= 0 || high < low || high > 65535 {
		low, high = 9000, 9999
	}
	if bind == "" {
		bind = "0.0.0.0"
	}
	return &Manager{Bind: bind, PortLow: low, PortHigh: high, entries: make(map[string]*entry)}
}

func newID() string {
	var data [6]byte
	if _, err := rand.Read(data[:]); err != nil {
		return "pm-" + time.Now().Format("150405.000000")
	}
	return "pm-" + hex.EncodeToString(data[:])
}

func listenOn(bind string, low, high int) (net.Listener, int, error) {
	for port := low; port <= high; port++ {
		addr := net.JoinHostPort(bind, fmt.Sprintf("%d", port))
		listener, err := net.Listen("tcp", addr)
		if err == nil {
			return listener, port, nil
		}
	}
	return nil, 0, fmt.Errorf("no free port in %s:%d-%d", bind, low, high)
}

// Add starts a forward to guestIP:guestPort using the manager's default bind
// address and returns the new mapping.
func (m *Manager) Add(name, instance, guestIP string, guestPort int, protocol string) (Mapping, error) {
	return m.AddBind(name, instance, guestIP, guestPort, protocol, "")
}

// AddBind starts a forward listening on bind, which may be a loopback address,
// a wildcard (0.0.0.0/::) or one of the host's interface addresses. An empty
// bind uses the manager default so existing callers keep the configured
// behaviour.
func (m *Manager) AddBind(name, instance, guestIP string, guestPort int, protocol, bind string) (Mapping, error) {
	if instance == "" {
		return Mapping{}, errors.New("instance is required")
	}
	if ip := net.ParseIP(guestIP); ip == nil || ip.IsUnspecified() {
		return Mapping{}, fmt.Errorf("invalid guest address %q", guestIP)
	}
	if guestPort < 1 || guestPort > 65535 {
		return Mapping{}, fmt.Errorf("invalid guest port %d", guestPort)
	}
	if protocol == "" {
		protocol = "tcp"
	}
	if protocol != "tcp" {
		return Mapping{}, fmt.Errorf("unsupported protocol %q", protocol)
	}
	bind = strings.TrimSpace(bind)
	if bind != "" && net.ParseIP(bind) == nil {
		return Mapping{}, fmt.Errorf("invalid bind address %q", bind)
	}

	m.Lock.Lock()
	defer m.Lock.Unlock()
	m.ensureLocked()
	if bind == "" {
		bind = m.Bind
	}
	if bind == "" {
		bind = "0.0.0.0"
	}
	for _, item := range m.entries {
		if item.mapping.Instance == instance && item.mapping.GuestPort == guestPort &&
			item.mapping.Protocol == protocol && item.mapping.HostAddr == bind {
			// Idempotent: return the existing forward for the same guest port
			// and bind address.
			return item.mapping, nil
		}
	}
	listener, port, err := listenOn(bind, m.PortLow, m.PortHigh)
	if err != nil {
		return Mapping{}, err
	}
	mapping := Mapping{
		Id:        newID(),
		Instance:  instance,
		Name:      name,
		Protocol:  protocol,
		GuestIP:   guestIP,
		GuestPort: guestPort,
		HostAddr:  bind,
		HostPort:  port,
		CreatedAt: time.Now().Format(time.RFC3339),
	}
	item := &entry{mapping: mapping, listener: listener, conns: make(map[net.Conn]struct{})}
	m.entries[mapping.Id] = item
	go m.serve(item)
	return mapping, nil
}

func (m *Manager) ensureLocked() {
	if m.entries == nil {
		m.entries = make(map[string]*entry)
	}
}

func (m *Manager) serve(item *entry) {
	for {
		conn, err := item.listener.Accept()
		if err != nil {
			return
		}
		go m.forward(item, conn)
	}
}

func (m *Manager) forward(item *entry, from net.Conn) {
	target, err := net.DialTimeout("tcp", item.mapping.Target(), 10*time.Second)
	if err != nil {
		_ = from.Close()
		return
	}
	m.Lock.Lock()
	if _, ok := m.entries[item.mapping.Id]; !ok {
		m.Lock.Unlock()
		_ = target.Close()
		_ = from.Close()
		return
	}
	item.conns[from] = struct{}{}
	item.conns[target] = struct{}{}
	m.Lock.Unlock()

	done := make(chan struct{}, 2)
	copyOne := func(dst, src net.Conn) {
		_, _ = io.Copy(dst, src)
		done <- struct{}{}
	}
	go copyOne(target, from)
	go copyOne(from, target)
	<-done
	_ = from.Close()
	_ = target.Close()
	<-done

	m.Lock.Lock()
	delete(item.conns, from)
	delete(item.conns, target)
	m.Lock.Unlock()
}

// Del stops one mapping. It reports whether the mapping existed.
func (m *Manager) Del(id string) bool {
	m.Lock.Lock()
	defer m.Lock.Unlock()
	item, ok := m.entries[id]
	if !ok {
		return false
	}
	delete(m.entries, id)
	_ = item.listener.Close()
	for conn := range item.conns {
		_ = conn.Close()
	}
	return true
}

// DropInstance removes every mapping of one guest. It is called when a guest
// is removed so no forward outlives it.
func (m *Manager) DropInstance(instance string) int {
	m.Lock.Lock()
	defer m.Lock.Unlock()
	removed := 0
	for id, item := range m.entries {
		if item.mapping.Instance != instance {
			continue
		}
		delete(m.entries, id)
		_ = item.listener.Close()
		for conn := range item.conns {
			_ = conn.Close()
		}
		removed++
	}
	return removed
}

// Get returns one mapping.
func (m *Manager) Get(id string) (Mapping, bool) {
	m.Lock.Lock()
	defer m.Lock.Unlock()
	item, ok := m.entries[id]
	if !ok {
		return Mapping{}, false
	}
	return item.mapping, true
}

// List returns mappings, optionally for one instance, sorted by host port.
func (m *Manager) List(instance string) []Mapping {
	m.Lock.Lock()
	defer m.Lock.Unlock()
	out := make([]Mapping, 0, len(m.entries))
	for _, item := range m.entries {
		if instance != "" && item.mapping.Instance != instance {
			continue
		}
		out = append(out, item.mapping)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].HostPort < out[j].HostPort })
	return out
}

// SetBind changes the address new forwards listen on. Existing forwards keep
// their address until they are recreated.
func (m *Manager) SetBind(bind string) {
	m.Lock.Lock()
	defer m.Lock.Unlock()
	if bind == "" {
		bind = "0.0.0.0"
	}
	m.Bind = bind
}

// DefaultBind returns the address new forwards listen on when a call does not
// choose one. It is never empty.
func (m *Manager) DefaultBind() string {
	m.Lock.Lock()
	defer m.Lock.Unlock()
	if m.Bind == "" {
		return "0.0.0.0"
	}
	return m.Bind
}

// Close stops every mapping (used by tests and shutdown).
func (m *Manager) Close() {
	m.Lock.Lock()
	defer m.Lock.Unlock()
	for id, item := range m.entries {
		_ = item.listener.Close()
		for conn := range item.conns {
			_ = conn.Close()
		}
		delete(m.entries, id)
	}
}
