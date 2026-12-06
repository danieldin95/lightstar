package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/danieldin95/lightstar/pkg/cloudinit"
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
)

func TestInstance2XMLCloudInit(t *testing.T) {
	old := writeCloudInitSeed
	defer func() { writeCloudInitSeed = old }()
	var got cloudinit.Config
	writeCloudInitSeed = func(cfg cloudinit.Config, dir string) (string, error) {
		got = cfg
		path := filepath.Join(dir, "seed.iso")
		if err := os.WriteFile(path, []byte("seed"), 0600); err != nil {
			return "", err
		}
		return path, nil
	}

	conf := &schema.Instance{
		Name: "ci-1", Family: "linux", MaxCpu: 1, MaxMem: 1024,
		CloudInit: &schema.CloudInit{
			Hostname: "ci-1", User: "ubuntu",
			SSHKeys: []string{"ssh-ed25519 AAAA user@host"},
		},
	}
	dir := t.TempDir()
	created := make([]string, 0, 2)
	dom, err := Instance2XML(conf, dir, &created)
	if err != nil {
		t.Fatal(err)
	}
	if got.Hostname != "ci-1" || got.User != "ubuntu" || len(got.SSHKeys) != 1 {
		t.Fatalf("seed config = %+v", got)
	}
	seed := filepath.Join(dir, "seed.iso")
	foundSeed := false
	for _, disk := range dom.Devices.Disks {
		if disk.Source.File == seed && disk.Device == "cdrom" {
			foundSeed = true
		}
	}
	if !foundSeed {
		t.Fatalf("seed cdrom missing: %+v", dom.Devices.Disks)
	}
	found := false
	for _, path := range created {
		if path == seed {
			found = true
		}
	}
	if !found {
		t.Fatalf("seed not registered for cleanup: %v", created)
	}
	agent := false
	for _, channel := range dom.Devices.Channels {
		if channel.Type == "unix" && channel.Target.Name == "org.qemu.guest_agent.0" {
			agent = true
		}
	}
	if !agent {
		t.Fatalf("guest agent channel missing: %+v", dom.Devices.Channels)
	}
	xmlData := libstar.XML.Encode(dom)
	for _, want := range []string{`device="cdrom"`, `name="org.qemu.guest_agent.0"`} {
		if !strings.Contains(xmlData, want) {
			t.Fatalf("domain XML missing %q:\n%s", want, xmlData)
		}
	}
}
