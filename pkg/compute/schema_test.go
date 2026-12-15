package compute

import (
	"testing"

	"github.com/danieldin95/lightstar/pkg/schema"
)

func TestNewFromDiskXMLKeepsDeviceKind(t *testing.T) {
	domain := schema.Instance{UUID: "uuid-1", Name: "guest"}
	disk := NewFromDiskXML(DiskXML{
		Type:   "file",
		Device: "cdrom",
		Source: DiskSourceXML{File: "/lightstar/datastore/01/guest/seed.iso"},
		Target: DiskTargetXML{Bus: "ide", Dev: "hdc"},
		Driver: DiskDriverXML{Name: "qemu", Type: "raw"},
	}, domain)
	if disk.Kind != "cdrom" || disk.Device != "hdc" || disk.Bus != "ide" {
		t.Fatalf("disk = %+v, want cdrom on hdc/ide", disk)
	}
}
