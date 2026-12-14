package api

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeHyperWithSnapshots installs a virsh stand-in that describes four
// guests. "guest" and "other" own one disk each and captured it in an internal
// snapshot, as bundle capture does. "archived" lost the disk it captured, so
// only its snapshot still references the image. "broken" points at a qcow2
// disk that no longer exists, like a guest whose directory was removed from
// the datastore browser. The snapshot XML mirrors what libvirt emits: the
// captured domain XML carries the disk source.
func fakeHyperWithSnapshots(t *testing.T) (root string) {
	t.Helper()
	root = t.TempDir()
	script := fmt.Sprintf(`#!/bin/sh
if [ "$1" = "--connect" ]; then shift 2; fi
case "$1" in
uri) echo 'qemu:///system' ;;
list) printf 'guest\nother\narchived\nbroken\n' ;;
domuuid)
  case "$2" in
  guest) echo guest-uuid ;;
  other) echo other-uuid ;;
  archived) echo archived-uuid ;;
  broken) echo broken-uuid ;;
  *) exit 1 ;;
  esac
  ;;
domstate) echo 'shut off' ;;
dumpxml)
  case "$2" in
  guest) echo '<domain><name>guest</name><uuid>guest-uuid</uuid><devices><disk type="file" device="disk"><driver type="raw"/><source file="%[1]s/guest/vda"/><target dev="vda"/></disk></devices></domain>' ;;
  other) echo '<domain><name>other</name><uuid>other-uuid</uuid><devices><disk type="file" device="disk"><driver type="raw"/><source file="%[1]s/other/vda"/><target dev="vda"/></disk></devices></domain>' ;;
  archived) echo '<domain><name>archived</name><uuid>archived-uuid</uuid><devices></devices></domain>' ;;
  broken) echo '<domain><name>broken</name><uuid>broken-uuid</uuid><devices><disk type="file" device="disk"><driver type="qcow2"/><source file="%[1]s/broken/missing.img"/><target dev="vda"/></disk></devices></domain>' ;;
  *) exit 1 ;;
  esac
  ;;
snapshot-list)
  case "$2" in
  guest) echo 'lightstar-bnd-abc' ;;
  other) echo 'snap-other' ;;
  archived) echo 'snap-archived' ;;
  broken) ;;
  *) exit 1 ;;
  esac
  ;;
snapshot-dumpxml)
  case "$2/$3" in
  guest/lightstar-bnd-abc) echo '<domainsnapshot><name>lightstar-bnd-abc</name><domain><devices><disk type="file" device="disk"><source file="%[1]s/guest/vda"/></disk></devices></domain><disks><disk name="vda" snapshot="internal"/></disks></domainsnapshot>' ;;
  other/snap-other) echo '<domainsnapshot><name>snap-other</name><domain><devices><disk type="file" device="disk"><source file="%[1]s/other/vda"/></disk></devices></domain><disks><disk name="vda" snapshot="internal"/></disks></domainsnapshot>' ;;
  archived/snap-archived) echo '<domainsnapshot><name>snap-archived</name><domain><devices><disk type="file" device="disk"><source file="%[1]s/archived/vda"/></disk></devices></domain><disks><disk name="vda" snapshot="internal"/></disks></domainsnapshot>' ;;
  *) exit 1 ;;
  esac
  ;;
*) exit 1 ;;
esac
`, root)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "virsh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return root
}

func TestEnsureUnusedImageSnapshotReferences(t *testing.T) {
	root := fakeHyperWithSnapshots(t)
	guestDisk := filepath.Join(root, "guest", "vda")
	archivedDisk := filepath.Join(root, "archived", "vda")

	cases := []struct {
		name         string
		path         string
		ignoreGuest  string
		ignoreDevice string
		want         string
	}{
		{
			// Deleting the guest removes its disk together with the snapshot
			// that captured it, so its own snapshot must not block the guest.
			name:        "whole guest removal ignores its own snapshot",
			path:        guestDisk,
			ignoreGuest: "guest-uuid",
			want:        "",
		},
		{
			// The volume browser still refuses an image a snapshot depends on.
			name: "volume removal still sees a snapshot",
			path: archivedDisk,
			want: `snapshot "snap-archived"`,
		},
		{
			// Another guest's snapshot is not given up by this removal.
			name:        "another guest snapshot still blocks",
			path:        archivedDisk,
			ignoreGuest: "guest-uuid",
			want:        `snapshot "snap-archived"`,
		},
		{
			// Detaching one disk keeps the guest and its snapshots.
			name:         "disk detach keeps snapshots",
			path:         guestDisk,
			ignoreGuest:  "guest-uuid",
			ignoreDevice: "vda",
			want:         `snapshot "lightstar-bnd-abc"`,
		},
		{
			name:        "a guest disk still blocks other removals",
			path:        guestDisk,
			ignoreGuest: "other-uuid",
			want:        `attached to guest "guest"`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := ensureUnusedImage(c.path, c.ignoreGuest, c.ignoreDevice)
			if c.want == "" {
				if err != nil {
					t.Fatalf("ensureUnusedImage(%q, %q, %q) = %v, want success",
						c.path, c.ignoreGuest, c.ignoreDevice, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("ensureUnusedImage(%q, %q, %q) = %v, want error containing %q",
					c.path, c.ignoreGuest, c.ignoreDevice, err, c.want)
			}
		})
	}
}

// A guest whose disk is already gone must not make qemu-img fail and block
// removing unrelated guests, but a real attachment is still a conflict.
func TestEnsureUnusedImageReportsInUseOnlyForReferences(t *testing.T) {
	root := fakeHyperWithSnapshots(t)
	if err := ensureUnusedImage(filepath.Join(root, "free.img"), "broken-uuid", ""); err != nil {
		t.Fatalf("missing disk of another guest blocked removal: %v", err)
	}
	err := ensureUnusedImage(filepath.Join(root, "guest", "vda"), "other-uuid", "")
	if !errors.Is(err, errImageInUse) {
		t.Fatalf("attached image error = %v, want errImageInUse", err)
	}
}
