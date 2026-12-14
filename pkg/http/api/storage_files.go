package api

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/storage"
)

// Serialize changes to guest attachments and datastore files within the daemon.
var storageChanges sync.Mutex

// errImageInUse marks removals rejected because a guest, a snapshot or an image
// backing chain still references the file. Callers map it to a conflict; other
// failures (libvirt, qemu-img) are server errors rather than a busy guest.
var errImageInUse = errors.New("image is in use")

// imageGuardStatus maps an ensureUnused* failure to the HTTP status: a
// reference conflict is 409, while an inspection or libvirt failure is 500.
func imageGuardStatus(err error) int {
	if errors.Is(err, errImageInUse) {
		return http.StatusConflict
	}
	return http.StatusInternalServerError
}

func datastoreForGuest(id string) (*storage.Pool, error) {
	if id == "" {
		id = "datastore@01"
	}
	pool, err := storage.LookupPoolByUUIDOrName(id)
	if err != nil {
		return nil, fmt.Errorf("datastore %q: %w", id, err)
	}
	return pool, nil
}

func guestDiskDir(dom *compute.Domain, name, store string) (string, error) {
	if store != "" {
		pool, err := datastoreForGuest(store)
		if err != nil {
			return "", err
		}
		return pool.GuestDirectory(name, true)
	}
	xml := compute.NewDomainXMLFromDom(dom, false)
	if xml == nil {
		return "", fmt.Errorf("cannot read guest disk paths")
	}
	pools, err := storage.ListPools()
	if err != nil {
		return "", err
	}
	var existing string
	ambiguous := false
	for _, pool := range pools {
		dir, err := pool.GuestDirectory(name, false)
		if err != nil {
			continue
		}
		for _, disk := range xml.Devices.Disks {
			if disk.Device == "disk" && filepath.Dir(disk.Source.File) == dir {
				return dir, nil
			}
		}
		if existing != "" {
			ambiguous = true
		}
		existing = dir
	}
	if ambiguous {
		return "", fmt.Errorf("guest directory is ambiguous; specify a datastore")
	}
	if existing != "" {
		return existing, nil
	}
	pool, err := datastoreForGuest("")
	if err != nil {
		return "", err
	}
	return pool.GuestDirectory(name, true)
}

func ownedDisk(name string, disk compute.DiskXML) bool {
	file := disk.Source.File
	if disk.Type != "file" || disk.Device != "disk" || !storage.ValidFileName(name) ||
		!storage.ValidFileName(filepath.Base(file)) || filepath.Clean(file) != file {
		return false
	}
	dir := filepath.Dir(file)
	root := filepath.Dir(dir)
	if filepath.Base(dir) != name || filepath.Dir(root) != filepath.Clean(storage.PATH.Root()) ||
		!storage.IsStoreID(filepath.Base(root)) {
		return false
	}
	real, err := filepath.EvalSymlinks(dir)
	return err == nil && real == dir
}

func deleteImage(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%q is not a regular disk file", path)
	}
	return os.Remove(path)
}

// ensureUnusedDirectory rejects removing a directory while any file inside it
// is still attached to a guest, backs one of its disks or is captured in one of
// its snapshots. Directories hold the per-guest trees, so the check walks the
// whole tree instead of looking at a single path.
func ensureUnusedDirectory(path string) error {
	if err := ensureUnusedTree(path); err != nil {
		return err
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		child := filepath.Join(path, entry.Name())
		info, err := os.Lstat(child)
		if err != nil {
			return err
		}
		if info.IsDir() {
			if err := ensureUnusedDirectory(child); err != nil {
				return err
			}
			continue
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%q cannot be removed safely", entry.Name())
		}
		if err := ensureUnusedImage(child, "", ""); err != nil {
			return err
		}
	}
	return nil
}

// ensureUnusedTree refuses a directory when any guest keeps a disk below it,
// even if the file itself was not reached by the per-file check (for example a
// bundle whose config or NVRAM lives beside the disks).
func ensureUnusedTree(dir string) error {
	hyper, err := compute.GetHyper()
	if err != nil {
		// Without libvirt the per-file pass below still blocks a folder that
		// holds images; an empty folder is safe to remove either way.
		return nil
	}
	guests, err := hyper.ListAllDomains()
	if err != nil {
		return err
	}
	dir = filepath.Clean(dir)
	for _, dom := range guests {
		active, err := dom.IsActive()
		if err != nil {
			return err
		}
		xml := compute.NewDomainXMLFromDom(&dom, active)
		if xml == nil {
			return fmt.Errorf("cannot verify storage references for a guest")
		}
		for _, disk := range xml.Devices.Disks {
			if disk.Source.File != "" && pathWithin(disk.Source.File, dir) {
				return fmt.Errorf("%w: attached to guest %q", errImageInUse, xml.Name)
			}
		}
	}
	return nil
}

func pathWithin(path, dir string) bool {
	rel, err := filepath.Rel(dir, filepath.Clean(path))
	if err != nil || rel == "." || rel == ".." {
		return false
	}
	return !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// removeDirectoryVolume deletes a datastore directory together with its unused
// contents. The guest reference check runs first so a folder can never take a
// disk that is still in use with it.
func removeDirectoryVolume(path string) error {
	if err := ensureUnusedDirectory(path); err != nil {
		return err
	}
	return storage.RemoveDirectoryAll(path)
}

func ensureUnusedImage(path, ignoreGuest, ignoreDevice string) error {
	hyper, err := compute.GetHyper()
	if err != nil {
		return err
	}
	guests, err := hyper.ListAllDomains()
	if err != nil {
		return err
	}
	path = filepath.Clean(path)
	for _, dom := range guests {
		active, err := dom.IsActive()
		if err != nil {
			return err
		}
		if err := checkGuestImages(&dom, active, path, ignoreGuest, ignoreDevice); err != nil {
			return err
		}
		if active {
			if err := checkGuestImages(&dom, false, path, ignoreGuest, ignoreDevice); err != nil {
				return err
			}
		}
		// A guest removed as a whole takes its snapshots with it: undefine
		// drops their metadata and internal snapshot data lives inside the
		// images this removal deletes. Ignoring those references is what lets
		// a guest with bundle or operator snapshots be deleted at all. A single
		// disk detach keeps the guest and its snapshots, so their images must
		// still stay.
		if ignoreGuest != "" && ignoreDevice == "" && dom.UUID == ignoreGuest {
			continue
		}
		snapshots, err := dom.ListAllSnapshots(0)
		if err != nil {
			return err
		}
		for _, snapshot := range snapshots {
			desc, err := snapshot.GetXMLDesc(0)
			if err != nil {
				return err
			}
			var xml struct {
				Domain compute.DomainXML `xml:"domain"`
				Disks  []compute.DiskXML `xml:"disks>disk"`
			}
			if err := libstar.XML.Decode(&xml, desc); err != nil {
				return err
			}
			for _, disk := range append(xml.Domain.Devices.Disks, xml.Disks...) {
				if disk.Source.File != "" && sameImage(disk.Source.File, path) {
					return fmt.Errorf("%w: referenced by snapshot %q", errImageInUse, snapshot.Name)
				}
			}
		}
	}
	return nil
}

func checkGuestImages(dom *compute.Domain, live bool, path, ignoreGuest, ignoreDevice string) error {
	xml := compute.NewDomainXMLFromDom(dom, live)
	if xml == nil {
		return fmt.Errorf("cannot verify storage references for a guest")
	}
	for _, disk := range xml.Devices.Disks {
		if xml.UUID == ignoreGuest && (ignoreDevice == "" || disk.Target.Dev == ignoreDevice) {
			continue
		}
		source := disk.Source.File
		if source == "" {
			continue
		}
		if sameImage(source, path) {
			return fmt.Errorf("%w: attached to guest %q", errImageInUse, xml.Name)
		}
		format := disk.Driver.Type
		// A guest whose own disk is already gone cannot keep a backing
		// reference that this removal would lose. Skip qemu-img for it so one
		// stale domain (for example an old guest directory removed from the
		// datastore browser) does not block removing every other guest.
		if format == "qcow2" || format == "qcow" || format == "vmdk" {
			if _, statErr := os.Stat(source); errors.Is(statErr, os.ErrNotExist) {
				continue
			}
		}
		seen := make(map[string]bool)
		for format == "qcow2" || format == "qcow" || format == "vmdk" {
			if seen[source] {
				return fmt.Errorf("cyclic image chain for guest %q", xml.Name)
			}
			seen[source] = true
			info, err := storage.InspectImage(source, format)
			if err != nil {
				return err
			}
			if info.Backing == "" {
				break
			}
			if sameImage(info.Backing, path) {
				return fmt.Errorf("%w: backs a disk of guest %q", errImageInUse, xml.Name)
			}
			source, format = info.Backing, info.BackingFormat
		}
	}
	return nil
}

func sameImage(a, b string) bool {
	if filepath.Clean(a) == b {
		return true
	}
	real, err := filepath.EvalSymlinks(a)
	if err == nil && real == b {
		return true
	}
	aInfo, aErr := os.Stat(a)
	bInfo, bErr := os.Stat(b)
	return aErr == nil && bErr == nil && os.SameFile(aInfo, bInfo)
}

func datastoreImage(source string) (string, error) {
	file := filepath.Clean(storage.PATH.Unix(source))
	if !filepath.IsAbs(file) {
		return "", fmt.Errorf("invalid image path %q", source)
	}
	real, err := filepath.EvalSymlinks(file)
	if err != nil {
		return "", err
	}
	if real != file {
		return "", fmt.Errorf("unexpected symbolic link in image path %q", file)
	}
	info, err := os.Stat(file)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%q is not a regular image", file)
	}
	pools, err := storage.ListPools()
	if err != nil {
		return "", err
	}
	for _, pool := range pools {
		root, err := pool.TargetPath()
		if err != nil {
			continue
		}
		relative, err := filepath.Rel(root, file)
		if err == nil && relative != "." && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return file, nil
		}
	}
	return "", fmt.Errorf("image %q is outside active datastores", source)
}
