package storage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

type ImageInfo struct {
	Format        string `json:"format"`
	Capacity      uint64 `json:"virtual-size"`
	Backing       string `json:"full-backing-filename"`
	BackingFormat string `json:"backing-filename-format"`
}

func InspectImage(path string, format string) (ImageInfo, error) {
	return inspectImage(path, format)
}

// inspectImage is the shared implementation behind InspectImage and
// ResizeImage; it uses the substitutable qemuImg command so tests can run
// without qemu installed.
func inspectImage(path string, format string) (ImageInfo, error) {
	args := []string{"info", "--output=json", "-U"}
	if format != "" {
		args = append(args, "-f", format)
	}
	cmd := qemuImg("qemu-img", append(args, path)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return ImageInfo{}, fmt.Errorf("inspect image %q: %w: %s", path, err, msg)
		}
		return ImageInfo{}, fmt.Errorf("inspect image %q: %w", path, err)
	}
	var info ImageInfo
	err = json.Unmarshal(data, &info)
	return info, err
}

func CreateImage(root, name string, size uint64, backing string) (string, error) {
	return createImageFile(root, name, size, backing, "")
}

func FileVolumeInfo(path, format string) (VolumeInfo, error) {
	stat, err := os.Lstat(path)
	if err != nil {
		return VolumeInfo{}, err
	}
	info := VolumeInfo{Name: stat.Name(), ModifiedAt: stat.ModTime()}
	if stat.IsDir() {
		info.Type = "dir"
		return info, nil
	}
	if !stat.Mode().IsRegular() {
		return VolumeInfo{}, fmt.Errorf("%q is not a regular file", path)
	}
	info.Type = "file"
	info.Capacity = uint64(stat.Size())
	info.Allocation = uint64(stat.Sys().(*syscall.Stat_t).Blocks) * 512
	if format != "raw" && (format != "" || isDiskImage(path)) {
		if img, err := InspectImage(path, format); err == nil {
			info.Capacity = img.Capacity
		}
	}
	return info, nil
}

func isDiskImage(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".img", ".qcow", ".qcow2", ".raw", ".vmdk":
		return true
	}
	return false
}

func (p *Pool) listFiles() (map[string]VolumeInfo, error) {
	return p.ListDirectory("")
}

// DirectoryPath resolves a relative directory without following symlinks.
func (p *Pool) DirectoryPath(relative string) (string, error) {
	if !p.IsDirectory() {
		return "", fmt.Errorf("datastore %q is not a directory", p.Name)
	}
	root, err := p.TargetPath()
	if err != nil {
		return "", err
	}
	if relative == "" {
		return root, nil
	}
	for _, part := range strings.Split(relative, "/") {
		if !ValidFileName(part) {
			return "", fmt.Errorf("invalid directory path %q", relative)
		}
	}
	return directoryPath(filepath.Join(root, relative))
}

// ListDirectory lists files inside a filesystem datastore directory.
func (p *Pool) ListDirectory(relative string) (map[string]VolumeInfo, error) {
	root, err := p.DirectoryPath(relative)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	volumes := make(map[string]VolumeInfo, len(entries))
	for _, entry := range entries {
		if !ValidFileName(entry.Name()) || !(entry.IsDir() || entry.Type().IsRegular()) {
			continue
		}
		path := filepath.Join(root, entry.Name())
		vol, err := FileVolumeInfo(path, "")
		if err != nil {
			return nil, err
		}
		vol.Pool = p.Name
		volumes[path] = vol
	}
	return volumes, nil
}

func (p *Pool) GuestDirectory(guest string, create bool) (string, error) {
	if !ValidFileName(guest) {
		return "", fmt.Errorf("invalid guest name %q", guest)
	}
	root, err := p.TargetPath()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, guest)
	if create {
		if err := os.Mkdir(dir, 0755); err != nil && !os.IsExist(err) {
			return "", err
		}
	}
	return directoryPath(dir)
}

// RemoveDirectoryAll deletes a directory tree inside a datastore. The caller is
// responsible for verifying that nothing in the tree is still used by a guest;
// this only refuses to follow anything that is not really a directory.
func RemoveDirectoryAll(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%q is not a directory", filepath.Base(path))
	}
	return os.RemoveAll(path)
}

// RemoveGuestDirectory deletes the per-guest directory of a guest that is gone.
// It removes the whole tree so the console transcript and the cloud-init seed,
// which are not registered as guest disks, do not leak a directory that the
// datastore browser then refuses to clean. A missing directory is not an error.
func (p *Pool) RemoveGuestDirectory(guest string) error {
	if !ValidFileName(guest) {
		return fmt.Errorf("invalid guest name %q", guest)
	}
	root, err := p.TargetPath()
	if err != nil {
		return err
	}
	dir := filepath.Join(root, guest)
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return RemoveDirectoryAll(dir)
}
