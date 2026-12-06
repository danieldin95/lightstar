package service

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"

	"github.com/danieldin95/lightstar/pkg/schema"
)

// LocalZoneName identifies the node that hosts the Dashboard itself.
const LocalZoneName = "localhost"

var zoneNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)

// zoneConfig is the on-disk form of a remote node. Hostname, schema and port
// are derived from url and must not be persisted.
type zoneConfig struct {
	Url      string `json:"url"`
	Username string `json:"username"`
	Password string `json:"password"`
}

type Zone struct {
	Lock sync.RWMutex
	Name string
	Host map[string]*schema.Host
	File string
}

func (l *Zone) Load(file string) error {
	l.Lock.Lock()
	defer l.Lock.Unlock()
	l.File = file
	// A missing zone.json only means no remote nodes are configured.
	l.Host = make(map[string]*schema.Host, 32)
	l.Host[LocalZoneName] = &schema.Host{Name: LocalZoneName}
	data, err := os.ReadFile(file)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var hosts map[string]*schema.Host
	if err := json.Unmarshal(data, &hosts); err != nil {
		return err
	}
	// The file contains node credentials.
	_ = os.Chmod(file, 0600)
	for name, host := range hosts {
		if host == nil || strings.TrimSpace(host.Url) == "" {
			continue
		}
		host.Name = name
		host.Url = strings.TrimRight(strings.TrimSpace(host.Url), "/")
		host.Initialize()
		l.Host[name] = host
	}
	return nil
}

// saveLocked writes only remote nodes; the built-in local node is recreated on
// every load.
func (l *Zone) saveLocked() error {
	if l.File == "" {
		return fmt.Errorf("zone config is not loaded")
	}
	hosts := make(map[string]zoneConfig, len(l.Host))
	for name, host := range l.Host {
		if host == nil || name == LocalZoneName || strings.TrimSpace(host.Url) == "" {
			continue
		}
		hosts[name] = zoneConfig{
			Url:      host.Url,
			Username: host.Username,
			Password: host.Password,
		}
	}
	return savePrivateJSON(l.File, hosts)
}

func (l *Zone) Get(name string) *schema.Host {
	l.Lock.RLock()
	defer l.Lock.RUnlock()
	return l.Host[name]
}

// Set adds a remote node. The local node is reserved and cannot be added.
func (l *Zone) Set(h *schema.Host) error {
	if h == nil {
		return fmt.Errorf("zone is required")
	}
	candidate := *h
	candidate.Name = strings.TrimSpace(candidate.Name)
	if err := validateZoneHost(&candidate); err != nil {
		return err
	}
	candidate.Initialize()

	l.Lock.Lock()
	defer l.Lock.Unlock()
	if l.Host == nil {
		l.Host = make(map[string]*schema.Host, 32)
	}
	if _, ok := l.Host[candidate.Name]; ok {
		return fmt.Errorf("zone %q already exists", candidate.Name)
	}
	l.Host[candidate.Name] = &candidate
	if err := l.saveLocked(); err != nil {
		delete(l.Host, candidate.Name)
		return err
	}
	return nil
}

// Update changes an existing remote node. An empty password keeps the stored
// one; the node name is immutable.
func (l *Zone) Update(name string, h *schema.Host) error {
	name = strings.TrimSpace(name)
	if name == LocalZoneName {
		return fmt.Errorf("the local node cannot be modified")
	}
	if h == nil {
		return fmt.Errorf("zone is required")
	}
	l.Lock.Lock()
	defer l.Lock.Unlock()
	old := l.Host[name]
	if old == nil {
		return fmt.Errorf("zone %q not found", name)
	}
	candidate := *h
	candidate.Name = name
	if strings.TrimSpace(candidate.Password) == "" {
		candidate.Password = old.Password
	}
	if err := validateZoneHost(&candidate); err != nil {
		return err
	}
	candidate.Initialize()
	l.Host[name] = &candidate
	if err := l.saveLocked(); err != nil {
		l.Host[name] = old
		return err
	}
	return nil
}

// Del removes a remote node. Deleting a missing node is not an error.
func (l *Zone) Del(name string) error {
	name = strings.TrimSpace(name)
	if name == LocalZoneName {
		return fmt.Errorf("the local node cannot be removed")
	}
	l.Lock.Lock()
	defer l.Lock.Unlock()
	old, ok := l.Host[name]
	if !ok {
		return nil
	}
	delete(l.Host, name)
	if err := l.saveLocked(); err != nil {
		l.Host[name] = old
		return err
	}
	return nil
}

func (l *Zone) List() <-chan *schema.Host {
	c := make(chan *schema.Host, 128)
	go func() {
		l.Lock.RLock()
		defer l.Lock.RUnlock()

		for _, h := range l.Host {
			c <- h
		}
		c <- nil //Finish channel by nil.
	}()
	return c
}

func validateZoneHost(h *schema.Host) error {
	if !zoneNamePattern.MatchString(h.Name) {
		return fmt.Errorf("zone name must be 1-64 letters, digits, dots, underscores or hyphens, starting with a letter or digit")
	}
	if h.Name == LocalZoneName {
		return fmt.Errorf("%q is reserved for the local node", LocalZoneName)
	}
	raw := strings.TrimSpace(h.Url)
	if raw == "" {
		return fmt.Errorf("zone url is required")
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("zone url must be http(s)://host[:port]")
	}
	h.Url = strings.TrimRight(raw, "/")
	h.Username = strings.TrimSpace(h.Username)
	if h.Username == "" {
		return fmt.Errorf("zone username is required")
	}
	if strings.TrimSpace(h.Password) == "" {
		return fmt.Errorf("zone password is required")
	}
	return nil
}
