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
