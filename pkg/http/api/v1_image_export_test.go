package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
)

func qcow2Bytes() []byte {
	return append([]byte("QFI\xfb"), make([]byte, 32)...)
}

// exportFixture prepares a catalogue, a datastore root and a source guest
// disk. Tests install their own guestExportSource and copyGuestDisk as needed.
func exportFixture(t *testing.T) (password, root, source string) {
	t.Helper()
	password = automationFixture(t)
	root = t.TempDir()
	sourceDir := t.TempDir()
	source = filepath.Join(sourceDir, "vda")
	if err := os.WriteFile(source, qcow2Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	oldRoot := imageDatastoreRoot
	imageDatastoreRoot = func(string) (string, error) { return root, nil }
	t.Cleanup(func() { imageDatastoreRoot = oldRoot })

	oldSource, oldCopy, oldDatastore := guestExportSource, copyGuestDisk, imageDatastoreForDisk
	imageDatastoreForDisk = func(string) (string, error) { return "ds1", nil }
	copyGuestDisk = func(src, dst string) error {
		data, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0660)
	}
	t.Cleanup(func() {
		guestExportSource, copyGuestDisk, imageDatastoreForDisk = oldSource, oldCopy, oldDatastore
	})
	return password, root, source
}

func exportDisk(device, file string) compute.DiskXML {
	return compute.DiskXML{
		Type:   "file",
		Device: "disk",
		Driver: compute.DiskDriverXML{Name: "qemu", Type: "qcow2"},
		Source: compute.DiskSourceXML{File: file},
		Target: compute.DiskTargetXML{Bus: "virtio", Dev: device},
	}
}

func exportErrorCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("error body %q: %v", w.Body.String(), err)
	}
	return body.Error.Code
}

func TestImageExportFromGuest(t *testing.T) {
	password, root, source := exportFixture(t)
	router := v1Router()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"uuid-1": {Name: "golden-vm", UUID: "uuid-1"},
	})
	guestExportSource = func(*compute.Domain) (compute.DomainState, string, []compute.DiskXML, error) {
		return compute.DOMAIN_SHUTOFF, "aarch64", []compute.DiskXML{
			// A CD-ROM must be skipped even when it comes first in the XML.
			{Type: "file", Device: "cdrom", Source: compute.DiskSourceXML{File: "/tmp/seed.iso"}, Target: compute.DiskTargetXML{Dev: "hdc"}},
			exportDisk("vda", source),
		}, nil
	}
	var copiedFrom, copiedTo string
	copyGuestDisk = func(src, dst string) error {
		copiedFrom, copiedTo = src, dst
		data, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0660)
	}

	w := httptest.NewRecorder()
	req := basicRequest("POST", "http://lightstar/api/v1/instance/uuid-1/export", "admin", password,
		`{"name":"golden","osFamily":"ubuntu","defaultUser":"ubuntu"}`)
	router.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("export = %d: %s", w.Code, w.Body.String())
	}
	var image schema.Image
	if err := json.Unmarshal(w.Body.Bytes(), &image); err != nil {
		t.Fatal(err)
	}
	wantTarget := filepath.Join(root, "golden.qcow2")
	if image.Arch != "aarch64" {
		t.Fatalf("exported architecture = %q", image.Arch)
	}
	if copiedFrom != source || copiedTo != wantTarget {
		t.Fatalf("copy = %q -> %q, want %q -> %q", copiedFrom, copiedTo, source, wantTarget)
	}
	sum := sha256.Sum256(qcow2Bytes())
	if image.Name != "golden" || image.Datastore != "ds1" || image.File != "golden.qcow2" ||
		image.Format != "qcow2" || image.OsFamily != "ubuntu" || image.DefaultUser != "ubuntu" ||
		image.Sha256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("image = %+v", image)
	}
	if _, err := os.Stat(wantTarget); err != nil {
		t.Fatalf("exported file: %v", err)
	}
	stored, ok := service.SERVICE.Images.Get("golden")
	if !ok || stored.Sha256 != image.Sha256 {
		t.Fatalf("registered image = %+v, ok=%v", stored, ok)
	}
}

func TestImageExportDefaultsNameToGuest(t *testing.T) {
	password, root, source := exportFixture(t)
	router := v1Router()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"uuid-1": {Name: "golden-vm", UUID: "uuid-1"},
	})
	guestExportSource = func(*compute.Domain) (compute.DomainState, string, []compute.DiskXML, error) {
		return compute.DOMAIN_SHUTOFF, "aarch64", []compute.DiskXML{exportDisk("vda", source)}, nil
	}

	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/instance/uuid-1/export", "admin", password, `{}`))
	if w.Code != http.StatusCreated {
		t.Fatalf("export = %d: %s", w.Code, w.Body.String())
	}
	var image schema.Image
	if err := json.Unmarshal(w.Body.Bytes(), &image); err != nil {
		t.Fatal(err)
	}
	if image.Name != "golden-vm" || image.File != "golden-vm.qcow2" {
		t.Fatalf("defaults = %+v", image)
	}
	if _, err := os.Stat(filepath.Join(root, "golden-vm.qcow2")); err != nil {
		t.Fatalf("exported file: %v", err)
	}
}

func TestImageExportSelectsDisk(t *testing.T) {
	password, _, source := exportFixture(t)
	other := filepath.Join(filepath.Dir(source), "vdb")
	if err := os.WriteFile(other, append([]byte("QFI\xfb"), 1), 0600); err != nil {
		t.Fatal(err)
	}
	router := v1Router()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"uuid-1": {Name: "golden-vm", UUID: "uuid-1"},
	})
	guestExportSource = func(*compute.Domain) (compute.DomainState, string, []compute.DiskXML, error) {
		return compute.DOMAIN_SHUTOFF, "aarch64", []compute.DiskXML{
			exportDisk("vda", source),
			exportDisk("vdb", other),
		}, nil
	}
	var copiedFrom string
	copyGuestDisk = func(src, dst string) error {
		copiedFrom = src
		return os.WriteFile(dst, qcow2Bytes(), 0660)
	}

	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/instance/uuid-1/export", "admin", password,
		`{"name":"data","disk":"vdb"}`))
	if w.Code != http.StatusCreated {
		t.Fatalf("export = %d: %s", w.Code, w.Body.String())
	}
	if copiedFrom != other {
		t.Fatalf("exported disk = %q, want %q", copiedFrom, other)
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/instance/uuid-1/export", "admin", password,
		`{"name":"missing","disk":"vdz"}`))
	if w.Code != http.StatusUnprocessableEntity || exportErrorCode(t, w) != "invalid_disk" {
		t.Fatalf("missing disk = %d: %s", w.Code, w.Body.String())
	}
}

func TestImageExportRefusesActiveGuest(t *testing.T) {
	password, _, source := exportFixture(t)
	router := v1Router()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"uuid-1": {Name: "golden-vm", UUID: "uuid-1"},
	})
	guestExportSource = func(*compute.Domain) (compute.DomainState, string, []compute.DiskXML, error) {
		return compute.DOMAIN_RUNNING, "aarch64", []compute.DiskXML{exportDisk("vda", source)}, nil
	}
	copied := false
	copyGuestDisk = func(src, dst string) error {
		copied = true
		return nil
	}

	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/instance/uuid-1/export", "admin", password,
		`{"name":"golden"}`))
	if w.Code != http.StatusConflict || exportErrorCode(t, w) != "guest_active" {
		t.Fatalf("active guest = %d: %s", w.Code, w.Body.String())
	}
	if copied {
		t.Fatal("active guest disk was copied")
	}
	if _, ok := service.SERVICE.Images.Get("golden"); ok {
		t.Fatal("active guest was registered as an image")
	}
}

func TestImageExportRejectsExistingNameAndFile(t *testing.T) {
	password, root, source := exportFixture(t)
	router := v1Router()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"uuid-1": {Name: "golden-vm", UUID: "uuid-1"},
	})
	guestExportSource = func(*compute.Domain) (compute.DomainState, string, []compute.DiskXML, error) {
		return compute.DOMAIN_SHUTOFF, "aarch64", []compute.DiskXML{exportDisk("vda", source)}, nil
	}
	copied := false
	copyGuestDisk = func(src, dst string) error {
		copied = true
		return os.WriteFile(dst, qcow2Bytes(), 0660)
	}

	if err := service.SERVICE.Images.Add(schema.Image{Name: "golden"}); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/instance/uuid-1/export", "admin", password,
		`{"name":"golden"}`))
	if w.Code != http.StatusConflict || exportErrorCode(t, w) != "already_exists" {
		t.Fatalf("existing name = %d: %s", w.Code, w.Body.String())
	}
	if copied {
		t.Fatal("disk was copied for an existing image name")
	}

	if err := os.WriteFile(filepath.Join(root, "taken.qcow2"), qcow2Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/instance/uuid-1/export", "admin", password,
		`{"name":"fresh","file":"taken.qcow2"}`))
	if w.Code != http.StatusConflict || exportErrorCode(t, w) != "already_exists" {
		t.Fatalf("existing file = %d: %s", w.Code, w.Body.String())
	}
	if copied {
		t.Fatal("disk was copied over an existing datastore file")
	}
}

func TestImageExportCleansUpAfterFailure(t *testing.T) {
	password, root, source := exportFixture(t)
	router := v1Router()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"uuid-1": {Name: "golden-vm", UUID: "uuid-1"},
	})
	guestExportSource = func(*compute.Domain) (compute.DomainState, string, []compute.DiskXML, error) {
		return compute.DOMAIN_SHUTOFF, "aarch64", []compute.DiskXML{exportDisk("vda", source)}, nil
	}
	copyGuestDisk = func(src, dst string) error {
		// A broken conversion must not leave a half-written image behind.
		if err := os.WriteFile(dst, []byte("partial"), 0660); err != nil {
			return err
		}
		return os.ErrInvalid
	}

	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/instance/uuid-1/export", "admin", password,
		`{"name":"broken"}`))
	if w.Code != http.StatusInternalServerError || exportErrorCode(t, w) != "export_failed" {
		t.Fatalf("failed conversion = %d: %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(filepath.Join(root, "broken.qcow2")); !os.IsNotExist(err) {
		t.Fatalf("partial export left behind: %v", err)
	}
	if _, ok := service.SERVICE.Images.Get("broken"); ok {
		t.Fatal("failed export was registered")
	}
}

func TestImageExportRequiresBothScopes(t *testing.T) {
	password, _, source := exportFixture(t)
	router := v1Router()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"uuid-1": {Name: "golden-vm", UUID: "uuid-1"},
	})
	guestExportSource = func(*compute.Domain) (compute.DomainState, string, []compute.DiskXML, error) {
		return compute.DOMAIN_SHUTOFF, "aarch64", []compute.DiskXML{exportDisk("vda", source)}, nil
	}

	_, imageOnly, err := service.SERVICE.Tokens.Create("image-only", "admin",
		[]string{service.ScopeImageRW}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "http://lightstar/api/v1/instance/uuid-1/export",
		strings.NewReader(`{"name":"token-image"}`))
	req.Header.Set("Authorization", "Bearer "+imageOnly)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("image-only token = %d: %s", w.Code, w.Body.String())
	}

	_, both, err := service.SERVICE.Tokens.Create("ci", "admin",
		[]string{service.ScopeInstanceRW, service.ScopeImageRW}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest("POST", "http://lightstar/api/v1/instance/uuid-1/export",
		strings.NewReader(`{"name":"token-image"}`))
	req.Header.Set("Authorization", "Bearer "+both)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("instance+image token = %d: %s (admin=%q)", w.Code, w.Body.String(), password)
	}

	// The cluster manager reaches this endpoint with its node-service token,
	// which carries node:instances:rw rather than the node-local instance:rw.
	_, nodeToken, err := service.SERVICE.Tokens.Create("node-ci", "admin",
		[]string{service.ScopeNodeInstancesRW, service.ScopeImageRW}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest("POST", "http://lightstar/api/v1/instance/uuid-1/export",
		strings.NewReader(`{"name":"token-node"}`))
	req.Header.Set("Authorization", "Bearer "+nodeToken)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("node-instance+image token = %d: %s", w.Code, w.Body.String())
	}
}

func TestImageExportDeniesOtherOwner(t *testing.T) {
	password, _, source := exportFixture(t)
	router := v1Router()
	fakeV1Lookup(t, map[string]*compute.Domain{
		"uuid-1": {Name: "golden-vm", UUID: "uuid-1"},
	})
	guestExportSource = func(*compute.Domain) (compute.DomainState, string, []compute.DiskXML, error) {
		return compute.DOMAIN_SHUTOFF, "aarch64", []compute.DiskXML{exportDisk("vda", source)}, nil
	}
	// bob is a guest and not the owner; sessions also need the admin role.
	w := httptest.NewRecorder()
	router.ServeHTTP(w, basicRequest("POST", "http://lightstar/api/v1/instance/uuid-1/export", "bob", "bob-secret",
		`{"name":"steal"}`))
	if w.Code != http.StatusForbidden {
		t.Fatalf("other owner = %d: %s", w.Code, w.Body.String())
	}
	if _, ok := service.SERVICE.Images.Get("steal"); ok {
		t.Fatal("denied export registered an image")
	}
	_ = password
}

func TestSelectGuestExportDisk(t *testing.T) {
	disks := []compute.DiskXML{
		{Type: "block", Device: "disk", Source: compute.DiskSourceXML{Device: "/dev/sda"}, Target: compute.DiskTargetXML{Dev: "vda"}},
		{Type: "file", Device: "cdrom", Source: compute.DiskSourceXML{File: "/iso"}, Target: compute.DiskTargetXML{Dev: "hdc"}},
		exportDisk("vdb", "/guest/vdb"),
		exportDisk("vdc", "/guest/vdc"),
	}
	if disk, err := selectGuestExportDisk(disks, ""); err != nil || disk.Target.Dev != "vdb" {
		t.Fatalf("default = %+v, %v", disk, err)
	}
	if disk, err := selectGuestExportDisk(disks, "vdc"); err != nil || disk.Target.Dev != "vdc" {
		t.Fatalf("explicit = %+v, %v", disk, err)
	}
	if _, err := selectGuestExportDisk(disks, "hdc"); err == nil {
		t.Fatal("cdrom was selected for export")
	}
	if _, err := selectGuestExportDisk(nil, ""); err == nil {
		t.Fatal("guest without disks was accepted")
	}
}
