package api

import (
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

func accessFixture(t *testing.T) {
	t.Helper()
	oldUsers := service.SERVICE.Users
	t.Cleanup(func() {
		service.SERVICE.Users = oldUsers
	})
	path := filepath.Join(t.TempDir(), "auth.json")
	data := `{
		"admin": {"type":"admin", "password":"admin-pw"},
		"alice": {"type":"guest", "password":"alice-pw", "instances":["uuid-1"]},
		"bob":   {"type":"guest", "password":"bob-pw",   "instances":[]}
	}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	service.SERVICE.Users = &service.Users{}
	if err := service.SERVICE.Users.Load(path); err != nil {
		t.Fatal(err)
	}
}

func fakeGuestLookup(t *testing.T) {
	t.Helper()
	old := lookupGuest
	t.Cleanup(func() { lookupGuest = old })
	lookupGuest = func(id string) (*compute.Domain, error) {
		switch id {
		case "uuid-1", "web.1":
			return &compute.Domain{Name: "web.1", UUID: "uuid-1"}, nil
		case "uuid-2", "other.web":
			return &compute.Domain{Name: "other.web", UUID: "uuid-2"}, nil
		default:
			return nil, fmt.Errorf("domain not found")
		}
	}
}

func TestAccessInstanceOwnership(t *testing.T) {
	accessFixture(t)
	fakeGuestLookup(t)
	cases := []struct {
		name   string
		user   string
		pass   string
		id     string
		status int
	}{
		{"administrator", "admin", "admin-pw", "uuid-2", 200},
		{"owner by uuid", "alice", "alice-pw", "uuid-1", 200},
		{"owner by name", "alice", "alice-pw", "web.1", 200},
		{"guest denied", "bob", "bob-pw", "uuid-1", 403},
		{"guest denied by name", "alice", "alice-pw", "other.web", 403},
		{"unknown guest", "alice", "alice-pw", "missing", 404},
		{"anonymous", "", "", "uuid-1", 401},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest("PUT", "https://lightstar/api/instance/"+c.id+"/start", nil)
			if c.user != "" {
				req.SetBasicAuth(c.user, c.pass)
			}
			w := httptest.NewRecorder()
			dom := AccessInstance(w, req, c.id)
			if w.Code != c.status {
				t.Fatalf("status = %d (%s), want %d", w.Code, strings.TrimSpace(w.Body.String()), c.status)
			}
			if c.status == 200 {
				if dom == nil {
					t.Fatal("allowed request returned no domain")
				}
			} else if dom != nil {
				t.Fatal("denied request returned a domain")
			}
		})
	}
}

// A guest that creates an instance (through the v1 API, a template or an
// environment) becomes its metadata owner; that must grant the same access as an
// explicit assignment, even before an administrator edits the account.
func TestGuestOwnsInstanceFromMetadata(t *testing.T) {
	oldMeta := service.SERVICE.Meta
	t.Cleanup(func() { service.SERVICE.Meta = oldMeta })
	service.SERVICE.Meta = &service.InstanceMetas{Instances: map[string]*service.InstanceMeta{
		"self-created": {Name: "self-created", Owner: "alice"},
	}}

	alice := schema.User{Name: "alice", Type: "guest", Instances: []string{}}
	if !CanAccessInstance(&alice, "", "uuid-self", "self-created") {
		t.Fatal("metadata owner cannot reach the created instance")
	}
	if !CanAccessInstance(&alice, "localhost", "uuid-self", "self-created") {
		t.Fatal("metadata owner cannot reach the created instance via localhost")
	}
	// A local metadata owner must not leak access to a remote zone's instance.
	if CanAccessInstance(&alice, "edge", "uuid-self", "self-created") {
		t.Fatal("metadata owner reached a remote instance")
	}
	bob := schema.User{Name: "bob", Type: "guest", Instances: []string{}}
	if CanAccessInstance(&bob, "", "uuid-self", "self-created") {
		t.Fatal("another guest reached the created instance")
	}
	admin := schema.User{Name: "admin", Type: "admin"}
	if !CanAccessInstance(&admin, "", "uuid-self", "self-created") {
		t.Fatal("administrator denied by metadata owner check")
	}
}
