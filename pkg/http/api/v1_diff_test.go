package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/schema"
)

func domainXML(memory string, extraDisk bool) string {
	disks := `<disk type="file" device="disk"><driver type="qcow2"/><source file="/lightstar/datastore/01/ci-1/disk0.qcow2"/><target dev="vda" bus="virtio"/></disk>
	<disk type="file" device="cdrom"><source file="/lightstar/datastore/01/ci-1/seed.iso"/><target dev="sda" bus="sata"/></disk>`
	if extraDisk {
		disks += `<disk type="file" device="disk"><driver type="qcow2"/><source file="/lightstar/datastore/01/ci-1/disk1.qcow2"/><target dev="vdb" bus="virtio"/></disk>`
	}
	return `<domain type="kvm">
  <name>ci-1</name><uuid>uuid-1</uuid>
  <memory unit="KiB">` + memory + `</memory><vcpu>2</vcpu>
  <devices>` + disks + `
    <interface type="network"><mac address="52:54:00:00:00:01"/><source network="default"/><model type="virtio"/></interface>
    <serial type="pty"><log file="/lightstar/datastore/01/ci-1/console.log" append="on"/><target port="0"/></serial>
    <channel type="unix"><source mode="bind"/><target type="virtio" name="org.qemu.guest_agent.0"/></channel>
  </devices>
</domain>`
}

func TestV1InstanceDiff(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"uuid-1": {Name: "ci-1", UUID: "uuid-1"},
	})
	oldPersistent, oldLive := guestPersistentXML, guestLiveXML
	t.Cleanup(func() { guestPersistentXML, guestLiveXML = oldPersistent, oldLive })
	guestPersistentXML = func(*compute.Domain) (string, error) {
		return domainXML("2097152", false), nil
	}
	guestLiveXML = func(*compute.Domain) (string, error) {
		return domainXML("4194304", true), nil
	}

	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/uuid-1/diff", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("diff = %d: %s", w.Code, w.Body.String())
	}
	var payload diffResponse
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Equal || payload.Instance != "ci-1" || payload.UUID != "uuid-1" || payload.GeneratedAt == "" {
		t.Fatalf("diff = %+v", payload)
	}
	foundMemory, foundDisk := false, false
	for _, change := range payload.Changes {
		if change.Path == "memory" && change.Desired == "2097152" && change.Actual == "4194304" {
			foundMemory = true
		}
		if change.Path == "devices/disk[vdb]" && change.Kind == "added" {
			foundDisk = true
		}
	}
	if !foundMemory || !foundDisk {
		t.Fatalf("changes = %+v", payload.Changes)
	}
	if len(payload.Checks) != 3 {
		t.Fatalf("checks = %+v", payload.Checks)
	}
	for _, check := range payload.Checks {
		if !check.OK {
			t.Fatalf("check %s not ok: %+v", check.Name, check)
		}
	}

	// Identical configurations compare equal.
	guestLiveXML = func(*compute.Domain) (string, error) {
		return domainXML("2097152", false), nil
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/uuid-1/diff", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("equal diff = %d: %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if !payload.Equal || len(payload.Changes) != 0 {
		t.Fatalf("equal diff = %+v", payload)
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/instance/uuid-1/diff", "bob", "bob-secret", ""))
	if w.Code != http.StatusForbidden {
		t.Fatalf("foreign diff = %d", w.Code)
	}
}

func TestV1EnvironmentDiff(t *testing.T) {
	password := automationFixture(t)
	router := v1Router()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"uuid-1": {Name: "app-1", UUID: "uuid-1"},
		"app-1":  {Name: "app-1", UUID: "uuid-1"},
	})
	seedEnvironment(t, schema.Environment{
		Name: "app", Owner: "admin", Instance: "uuid-1", InstanceName: "app-1",
	})
	oldPersistent, oldLive := guestPersistentXML, guestLiveXML
	t.Cleanup(func() { guestPersistentXML, guestLiveXML = oldPersistent, oldLive })
	guestPersistentXML = func(*compute.Domain) (string, error) { return domainXML("2097152", false), nil }
	guestLiveXML = func(*compute.Domain) (string, error) { return domainXML("2097152", false), nil }

	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("GET", "http://lightstar/api/v1/environment/app/diff", "admin", password, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("env diff = %d: %s", w.Code, w.Body.String())
	}
	var payload diffResponse
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Environment != "app" || !payload.Equal {
		t.Fatalf("env diff = %+v", payload)
	}
}
