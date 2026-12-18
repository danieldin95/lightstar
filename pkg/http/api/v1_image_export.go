package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/storage"
)

// imageExportRequest is the JSON body of POST /api/v1/instance/{id}/export.
type imageExportRequest struct {
	Name        string `json:"name"`
	Datastore   string `json:"datastore"`
	File        string `json:"file"`
	OsFamily    string `json:"osFamily"`
	DefaultUser string `json:"defaultUser"`
	Disk        string `json:"disk"`
}

// guestExportSource reads the state, architecture and disks of a guest. It is a variable so
// handler tests can run without libvirt.
var guestExportSource = func(dom *compute.Domain) (compute.DomainState, string, []compute.DiskXML, error) {
	info, err := dom.GetInfo()
	if err != nil {
		return compute.DOMAIN_NOSTATE, "", nil, err
	}
	xml := compute.NewDomainXMLFromDom(dom, false)
	if xml == nil {
		return info.State, "", nil, fmt.Errorf("cannot read guest disk paths")
	}
	return info.State, xml.OS.Type.Arch, xml.Devices.Disks, nil
}

// copyGuestDisk flattens a guest disk into a standalone qcow2 image. qemu-img
// convert follows the backing chain, so exported linked clones no longer
// depend on a template image. It is a variable so tests can avoid qemu-img.
var copyGuestDisk = storage.CopyImage

// imageDatastoreForDisk returns the registered directory datastore that holds
// path, so an export defaults to the datastore the guest already lives in.
var imageDatastoreForDisk = func(path string) (string, error) {
	pools, err := storage.ListPools()
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		real = filepath.Clean(path)
	}
	for _, pool := range pools {
		if !pool.IsDirectory() {
			continue
		}
		root, err := pool.TargetPath()
		if err != nil {
			continue
		}
		if pathWithin(real, root) {
			return storage.DataStore + pool.Name, nil
		}
	}
	return "", fmt.Errorf("no directory datastore contains the guest disk")
}

// selectGuestExportDisk picks the disk to export. With an explicit device it
// must name a hard disk; otherwise the first hard disk with a file source is
// used. CD-ROMs and other media are never exported.
func selectGuestExportDisk(disks []compute.DiskXML, device string) (compute.DiskXML, error) {
	device = strings.TrimSpace(device)
	for _, disk := range disks {
		if disk.Type != "file" || disk.Device != "disk" || strings.TrimSpace(disk.Source.File) == "" {
			continue
		}
		if device == "" || disk.Target.Dev == device {
			return disk, nil
		}
	}
	if device != "" {
		return compute.DiskXML{}, fmt.Errorf("guest has no hard disk %q", device)
	}
	return compute.DiskXML{}, fmt.Errorf("guest has no disk to export")
}

// ExportImage flattens one disk of a shut-off guest into a standalone qcow2
// file in a datastore and registers it in the image catalogue. The guest is
// never modified: linked clones remain linked to their template image, and the
// export is a full copy. An active guest is refused because reading a live
// qcow2 can capture an inconsistent filesystem.
func (InstanceV1) ExportImage(w http.ResponseWriter, r *http.Request) {
	user, ok := requireScope(w, r, service.ScopeImageRW)
	if !ok {
		return
	}
	if !HasScope(user, service.ScopeInstanceRW) && !HasScope(user, service.ScopeNodeInstancesRW) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "instance:rw or node:instances:rw scope required")
		return
	}
	req := imageExportRequest{}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		ErrorJson(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Datastore = strings.TrimSpace(req.Datastore)
	req.File = strings.TrimSpace(req.File)
	req.OsFamily = strings.TrimSpace(req.OsFamily)
	req.DefaultUser = strings.TrimSpace(req.DefaultUser)
	req.Disk = strings.TrimSpace(req.Disk)

	id, _ := GetArg(r, "id")
	if strings.TrimSpace(id) == "" {
		ErrorJson(w, http.StatusBadRequest, "invalid_id", "guest id is required")
		return
	}
	if service.SERVICE.Images == nil {
		ErrorJson(w, http.StatusServiceUnavailable, "metadata_unavailable", "image catalogue is not available")
		return
	}

	// Start/finish and storage mutations take the same lock, so a guest cannot
	// boot or lose its disk while this request converts it.
	storageChanges.Lock()
	defer storageChanges.Unlock()

	dom, err := lookupGuest(id)
	if err != nil {
		ErrorJson(w, http.StatusNotFound, "not_found", "guest not found")
		return
	}
	defer dom.Free()
	if !CanAccessInstance(&user, dom.UUID, dom.Name) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "access to instance denied")
		return
	}

	state, arch, disks, err := guestExportSource(dom)
	if err != nil {
		ErrorJson(w, http.StatusInternalServerError, "export_failed", err.Error())
		return
	}
	if state != compute.DOMAIN_SHUTOFF {
		ErrorJson(w, http.StatusConflict, "guest_active",
			"guest must be shut off before exporting an image (state is "+compute.DomainState2Str(state)+")")
		return
	}
	disk, err := selectGuestExportDisk(disks, req.Disk)
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_disk", err.Error())
		return
	}
	source := filepath.Clean(disk.Source.File)
	info, err := os.Stat(source)
	if err != nil {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_disk", "guest disk is not available: "+err.Error())
		return
	}
	if !info.Mode().IsRegular() {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_disk", fmt.Sprintf("%q is not a regular disk file", source))
		return
	}

	if req.Name == "" {
		req.Name = dom.Name
	}
	if !service.ValidCatalogName(req.Name) {
		ErrorJson(w, http.StatusUnprocessableEntity, "invalid_name", "a valid image name is required")
		return
	}
	if _, exists := service.SERVICE.Images.Get(req.Name); exists {
		ErrorJson(w, http.StatusConflict, "already_exists", "image "+req.Name+" already exists")
		return
	}
	if req.Datastore == "" {
		datastore, err := imageDatastoreForDisk(source)
		if err != nil {
			ErrorJson(w, http.StatusUnprocessableEntity, "invalid_datastore", err.Error())
			return
		}
		req.Datastore = datastore
	}
	if req.File == "" {
		req.File = req.Name + ".qcow2"
	}
	target, err := imageNewFilePath(req.Datastore, req.File)
	if errors.Is(err, errImageFileExists) {
		ErrorJson(w, http.StatusConflict, "already_exists", "file "+req.File+" already exists in the datastore")
		return
	}
	if err != nil {
		ErrorJson(w, http.StatusBadRequest, "invalid_file", err.Error())
		return
	}

	if err := copyGuestDisk(source, target); err != nil {
		removeUnusedImageFile(req.Datastore, req.File, target)
		ErrorJson(w, http.StatusInternalServerError, "export_failed", err.Error())
		return
	}
	image, status, code, err := registerImage(imageRequest{
		Name:        req.Name,
		Arch:        arch,
		Datastore:   req.Datastore,
		File:        req.File,
		OsFamily:    req.OsFamily,
		DefaultUser: req.DefaultUser,
	}, target, "")
	if err != nil {
		removeUnusedImageFile(req.Datastore, req.File, target)
		ErrorJson(w, status, code, err.Error())
		return
	}
	_ = service.SERVICE.Images.SetOwner(image.Name, user.Name)
	image.Owner = user.Name
	writeJSON(w, http.StatusCreated, image)
}
