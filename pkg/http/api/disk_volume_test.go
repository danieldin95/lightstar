package api

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
)

func TestFillInstanceDiskVolumes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "disk.img")
	data := make([]byte, 8192)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	inst := schema.Instance{Disks: []schema.Disk{
		{Source: path, Format: "raw"},
		{Source: filepath.Join(t.TempDir(), "missing.img"), Format: "raw"},
	}}
	fillInstanceDiskVolumes(&inst)
	vol := inst.Disks[0].Volume
	if vol.Capacity != uint64(len(data)) || vol.Allocation == 0 || vol.Type != "file" {
		t.Fatalf("volume = %+v, want capacity %d and a non-zero allocation", vol, len(data))
	}
	if got := inst.Disks[1].Volume; got.Capacity != 0 || got.Allocation != 0 {
		t.Fatalf("missing source volume = %+v, want the zero value", got)
	}
}

func TestFillInstanceInterfaceIPs(t *testing.T) {
	old := listInstanceLeases
	t.Cleanup(func() { listInstanceLeases = old })
	listInstanceLeases = func() (schema.DHCPLeases, error) {
		return schema.DHCPLeases{
			"AA:BB:CC:DD:EE:FF": {Mac: "AA:BB:CC:DD:EE:FF", IPAddr: "192.168.122.10"},
			"11:22:33:44:55:66": {Mac: "11:22:33:44:55:66", IPAddr: "10.0.0.5"},
		}, nil
	}
	inst := schema.Instance{Interfaces: []schema.Interface{
		{Address: "aa:bb:cc:dd:ee:ff"},
		{Address: "11:22:33:44:55:66", IpAddr: "10.9.9.9"},
		{Address: "00:00:00:00:00:01"},
	}}
	fillInstanceInterfaceIPs(&inst)
	if inst.Interfaces[0].IpAddr != "192.168.122.10" {
		t.Fatalf("interface 0 ip = %q, want lease ip", inst.Interfaces[0].IpAddr)
	}
	if inst.Interfaces[1].IpAddr != "10.9.9.9" {
		t.Fatalf("existing ip was overwritten: %q", inst.Interfaces[1].IpAddr)
	}
	if inst.Interfaces[2].IpAddr != "" {
		t.Fatalf("unmatched interface got ip %q", inst.Interfaces[2].IpAddr)
	}
}
