package storage

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/virsh"
)

type Volume struct {
	Path          string
	Pool          string
	Name          string
	Size          uint64
	Format        string
	BackingFile   string
	BackingFormat string
}

type StorageVolInfo struct {
	Type       string
	Capacity   uint64
	Allocation uint64
}

type StorageVolume struct {
	Pool string
	Name string
	Path string
	file bool
	dir  bool
}

func (v *StorageVolume) Free() error { return nil }

// IsDirectory reports whether the volume is a directory inside a filesystem
// datastore. Guest disks live in their own directory, which is listed as a
// volume so it can be inspected and cleaned from the datastore browser.
func (v *StorageVolume) IsDirectory() bool { return v.dir }

func (v *StorageVolume) run(args ...string) (string, error) {
	h, err := GetHyper()
	if err != nil {
		return "", err
	}
	return virsh.Run(h.Name, args...)
}

func (v *StorageVolume) GetPath() (string, error) {
	if v.Path != "" {
		return v.Path, nil
	}
	out, err := v.run("vol-path", v.Name, "--pool", v.Pool)
	if err != nil {
		return "", err
	}
	v.Path = strings.TrimSpace(out)
	return v.Path, nil
}

func (v *StorageVolume) GetXMLDesc(_ uint32) (string, error) {
	out, err := v.run("vol-dumpxml", v.Name, "--pool", v.Pool)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

func (v *StorageVolume) Delete(_ uint32) error {
	if v.dir {
		return RemoveDirectoryAll(v.Path)
	}
	if v.file {
		return os.Remove(v.Path)
	}
	_, err := v.run("vol-delete", v.Name, "--pool", v.Pool)
	return err
}

func (v *StorageVolume) GetInfo() (StorageVolInfo, error) {
	out, err := v.run("vol-info", v.Name, "--pool", v.Pool)
	if err != nil {
		return StorageVolInfo{}, err
	}
	kv := virsh.ParseKV(out)
	return StorageVolInfo{
		Type:       strings.ToLower(kv["type"]),
		Capacity:   virsh.ParseBytes(kv["capacity"]),
		Allocation: virsh.ParseBytes(kv["allocation"]),
	}, nil
}

func resolvePoolName(pool string) (string, error) {
	if p, err := LookupPoolByUUIDOrName(pool); err == nil {
		return p.Name, nil
	}
	if p, err := LookupPoolByTargetPath(pool); err == nil {
		return p.Name, nil
	}
	return "", libstar.NewErr("pool not found")
}

func CreateVolume(pool, name string, size uint64) (*Volume, error) {
	vol := &Volume{Pool: pool, Name: name, Size: size, Format: "qcow2"}
	return vol, vol.Create()
}

func CreateBackingVolume(pool, name, backingFle, backingFmt string) (*Volume, error) {
	vol := &Volume{Pool: pool, Name: name, BackingFile: backingFle, BackingFormat: backingFmt, Format: "qcow2"}
	return vol, vol.Create()
}

func RemoveVolume(pool string, name string) error {
	vol := &Volume{Pool: pool, Name: name}
	return vol.Remove()
}

func (vol *Volume) Create() error {
	h, err := GetHyper()
	if err != nil {
		return err
	}
	poolName, err := resolvePoolName(vol.Pool)
	if err != nil {
		return err
	}
	volXml := &VolumeXML{
		Name: vol.Name,
		Capacity: CapacityXML{
			Unit:  "bytes",
			Value: strconv.FormatUint(vol.Size, 10),
		},
		Target: TargetXML{Format: FormatXML{Type: vol.Format}},
		BackingStore: BackingStoreXML{
			Path: vol.BackingFile,
			Format: FormatXML{
				Type: vol.BackingFormat,
			},
		},
	}
	xmlData := libstar.XML.Encode(volXml)
	file, cleanup, err := virsh.TempXML("volume-create", xmlData)
	if err != nil {
		return err
	}
	defer cleanup()
	if _, err := virsh.Run(h.Name, "vol-create", "--pool", poolName, file); err != nil {
		return err
	}
	out, err := virsh.Run(h.Name, "vol-path", vol.Name, "--pool", poolName)
	if err != nil {
		return err
	}
	vol.Pool = poolName
	vol.Path = strings.TrimSpace(out)
	return nil
}

func (vol *Volume) GetXMLObj() (*VolumeXML, error) {
	h, err := GetHyper()
	if err != nil {
		return nil, err
	}
	poolName, err := resolvePoolName(vol.Pool)
	if err != nil {
		return nil, err
	}
	xmlData, err := virsh.Run(h.Name, "vol-dumpxml", vol.Name, "--pool", poolName)
	if err != nil {
		return nil, err
	}
	xmlObj := &VolumeXML{}
	return xmlObj, libstar.XML.Decode(xmlObj, xmlData)
}

func (vol *Volume) Remove() error {
	h, err := GetHyper()
	if err != nil {
		return err
	}
	poolName, err := resolvePoolName(vol.Pool)
	if err != nil {
		return err
	}
	_, err = virsh.Run(h.Name, "vol-delete", vol.Name, "--pool", poolName)
	return err
}

func (pol *Pool) LookupStorageVolByName(name string) (*StorageVolume, error) {
	if pol.directory {
		if !ValidFileName(name) {
			return nil, fmt.Errorf("invalid volume name")
		}
		root, err := pol.TargetPath()
		if err != nil {
			return nil, err
		}
		path := filepath.Join(root, name)
		stat, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		// A per-guest directory is a volume too: the guest disks, its console
		// log and the cloud-init seed all live in it. Reporting "not a regular
		// volume" made such a directory impossible to clean from the browser.
		if stat.IsDir() {
			return &StorageVolume{Pool: pol.Name, Name: name, Path: path, dir: true}, nil
		}
		if !stat.Mode().IsRegular() {
			return nil, fmt.Errorf("%q is not a regular volume", name)
		}
		return &StorageVolume{Pool: pol.Name, Name: name, Path: path, file: true}, nil
	}
	if _, err := pol.run("vol-info", name, "--pool", pol.Name); err != nil {
		return nil, err
	}
	pathOut, _ := pol.run("vol-path", name, "--pool", pol.Name)
	return &StorageVolume{Pool: pol.Name, Name: name, Path: strings.TrimSpace(pathOut)}, nil
}

func VolumeType(t string) string {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "file":
		return "file"
	case "block":
		return "block"
	case "dir":
		return "dir"
	case "netdir":
		return "netdir"
	case "network":
		return "network"
	case "ploop":
		return "ploop"
	default:
		return ""
	}
}

type VolumeInfo struct {
	Pool       string
	Name       string
	Type       string
	Capacity   uint64
	Allocation uint64
	// ModifiedAt is the file's modification time. It stays zero for volumes
	// whose path the host cannot stat (network/iscsi pools), so callers can
	// render an empty date instead of inventing one.
	ModifiedAt time.Time
}
