package storage

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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
	args := []string{"info", "--output=json", "-U"}
	if format != "" {
		args = append(args, "-f", format)
	}
	data, err := exec.Command("qemu-img", append(args, path)...).Output()
	if err != nil {
		return ImageInfo{}, fmt.Errorf("inspect image %q: %w", path, err)
	}
	var info ImageInfo
	err = json.Unmarshal(data, &info)
	return info, err
}

func CreateImage(root, name string, size uint64, backing string) (string, error) {
	if !ValidFileName(name) {
		return "", fmt.Errorf("invalid disk name")
	}
	root, err := directoryPath(root)
	if err != nil {
		return "", err
	}
	// Build the image under a temporary name and publish it without replacing
	// any pre-existing file, even if another request chose the same name.
	temp, err := os.CreateTemp(root, ".disk-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(temp.Name())
	if err := temp.Close(); err != nil {
		return "", err
	}
	args := []string{"create", "-f", "qcow2"}
	if backing != "" {
		info, err := InspectImage(backing, "")
		if err != nil {
			return "", err
		}
		switch info.Format {
		case "raw", "qcow", "qcow2":
		default:
			return "", fmt.Errorf("unsupported backing image format %q", info.Format)
		}
		args = append(args, "-b", backing, "-F", info.Format, temp.Name())
	} else {
		if size == 0 {
			return "", fmt.Errorf("disk size must be positive")
		}
		args = append(args, temp.Name(), strconv.FormatUint(size, 10))
	}
	if output, err := exec.Command("qemu-img", args...).CombinedOutput(); err != nil {
		return "", fmt.Errorf("create disk: %w: %s", err, strings.TrimSpace(string(output)))
	}
	if err := os.Chmod(temp.Name(), 0660); err != nil {
		return "", err
	}
	path := filepath.Join(root, name)
	if err := os.Link(temp.Name(), path); err != nil {
		return "", err
	}
	return path, nil
}

func FileVolumeInfo(path, format string) (VolumeInfo, error) {
	stat, err := os.Lstat(path)
	if err != nil {
		return VolumeInfo{}, err
	}
	info := VolumeInfo{Name: stat.Name()}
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
