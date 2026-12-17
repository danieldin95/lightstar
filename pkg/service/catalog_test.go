package service

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
)

func catalogFixture(t *testing.T) (*Images, *Templates) {
	t.Helper()
	dir := t.TempDir()
	images := &Images{}
	if err := images.Load(filepath.Join(dir, "images.json")); err != nil {
		t.Fatal(err)
	}
	templates := &Templates{}
	if err := templates.Load(filepath.Join(dir, "templates.json")); err != nil {
		t.Fatal(err)
	}
	return images, templates
}

func TestImageCatalogArchitecture(t *testing.T) {
	images, _ := catalogFixture(t)
	if err := os.WriteFile(images.File, []byte(`{"old":{"name":"old"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := images.Load(images.File); err != nil {
		t.Fatal(err)
	}
	if image, ok := images.Get("old"); !ok || image.Arch != "x86_64" {
		t.Fatalf("legacy image = %+v", image)
	}
	if err := images.Add(schema.Image{Name: "arm", Arch: "arm64"}); err != nil {
		t.Fatal(err)
	}
	if err := images.Load(images.File); err != nil {
		t.Fatal(err)
	}
	if image, ok := images.Get("arm"); !ok || image.Arch != "aarch64" {
		t.Fatalf("reloaded image = %+v", image)
	}
}

func TestImageCatalog(t *testing.T) {
	images, _ := catalogFixture(t)
	image := schema.Image{
		Name: "ubuntu-24.04", Datastore: "datastore@01", File: "ubuntu.qcow2",
		Format: "qcow2", Size: 1024, Sha256: "abc", CreatedAt: time.Now().Format(time.RFC3339),
	}
	if err := images.Add(image); err != nil {
		t.Fatal(err)
	}
	if err := images.Add(image); err == nil {
		t.Fatal("duplicate image accepted")
	}
	if got, ok := images.Get("ubuntu-24.04"); !ok || got.Format != "qcow2" {
		t.Fatalf("Get = %+v, %v", got, ok)
	}
	if got := images.List(); len(got) != 1 || got[0].Name != image.Name {
		t.Fatalf("List = %+v", got)
	}

	reloaded := &Images{}
	if err := reloaded.Load(images.File); err != nil {
		t.Fatal(err)
	}
	if _, ok := reloaded.Get("ubuntu-24.04"); !ok {
		t.Fatal("image lost on reload")
	}
	if deleted, err := reloaded.Del("ubuntu-24.04"); err != nil || !deleted {
		t.Fatalf("Del = %v, %v", deleted, err)
	}
	if deleted, _ := reloaded.Del("ubuntu-24.04"); deleted {
		t.Fatal("second delete reported success")
	}
}

func TestTemplateCatalog(t *testing.T) {
	_, templates := catalogFixture(t)
	template := schema.Template{
		Name: "ubuntu", Version: "v1", Image: "ubuntu-24.04", OsFamily: "ubuntu",
		DefaultUser: "ubuntu", DefaultCpu: 2, DefaultMem: 2048, Protected: true,
	}
	if err := templates.Add(template); err != nil {
		t.Fatal(err)
	}
	if err := templates.Add(template); err == nil {
		t.Fatal("duplicate template accepted")
	}
	if got, ok := templates.Get("ubuntu"); !ok || !got.Protected || got.DefaultMem != 2048 {
		t.Fatalf("Get = %+v, %v", got, ok)
	}
	if got := templates.List(); len(got) != 1 || got[0].Name != "ubuntu" {
		t.Fatalf("List = %+v", got)
	}
	if deleted, err := templates.Del("ubuntu"); err != nil || !deleted {
		t.Fatalf("Del = %v, %v", deleted, err)
	}
}

func TestValidCatalogName(t *testing.T) {
	for _, name := range []string{"ubuntu-24.04", "v1", "a"} {
		if !ValidCatalogName(name) {
			t.Fatalf("%q rejected", name)
		}
	}
	for _, name := range []string{"", "-bad", "a b", "with/slash", ".hidden"} {
		if ValidCatalogName(name) {
			t.Fatalf("%q accepted", name)
		}
	}
}
