package network

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

// ErrSRIOVNotFound is returned when a VF cannot be resolved.
var ErrSRIOVNotFound = errors.New("sriov vf not found")

// ErrSRIOVCount is returned for an invalid virtual function count.
var ErrSRIOVCount = errors.New("invalid sriov vf count")

// ErrSRIOVBusy is returned when the driver refuses to change the VF count
// because VFs are still in use.
var ErrSRIOVBusy = errors.New("sriov device busy")

var sriovChanges sync.Mutex

// SRIOVVF describes one virtual function exposed by a physical NIC.
type SRIOVVF struct {
	Index     int    `json:"index"`
	Name      string `json:"name,omitempty"`
	PCI       string `json:"pci"`
	MAC       string `json:"mac,omitempty"`
	State     string `json:"state,omitempty"`
	Guest     string `json:"guest,omitempty"`
	GuestUUID string `json:"guestUuid,omitempty"`
}

// SRIOVPF describes one SR-IOV capable physical interface.
type SRIOVPF struct {
	Name     string    `json:"name"`
	PCI      string    `json:"pci"`
	Driver   string    `json:"driver,omitempty"`
	TotalVFs int       `json:"totalVfs"`
	NumVFs   int       `json:"numVfs"`
	LinkUp   bool      `json:"linkUp"`
	VFs      []SRIOVVF `json:"vfs"`
}

var sysClassNet = "/sys/class/net"

// ListSRIOV returns all SR-IOV capable interfaces on the host.
func ListSRIOV() ([]SRIOVPF, error) {
	return listSRIOV(sysClassNet)
}

func listSRIOV(root string) ([]SRIOVPF, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	ports := make([]SRIOVPF, 0, 4)
	for _, entry := range entries {
		name := entry.Name()
		base := filepath.Join(root, name)
		total, err := readSysInt(filepath.Join(base, "device", "sriov_totalvfs"))
		if err != nil || total <= 0 {
			continue
		}
		num, _ := readSysInt(filepath.Join(base, "device", "sriov_numvfs"))
		port := SRIOVPF{
			Name:     name,
			PCI:      pciAddress(filepath.Join(base, "device")),
			Driver:   driverName(filepath.Join(base, "device", "driver")),
			TotalVFs: total,
			NumVFs:   num,
			LinkUp:   readSysText(filepath.Join(base, "operstate")) == "up",
			VFs:      []SRIOVVF{},
		}
		port.VFs = readVFs(root, base)
		ports = append(ports, port)
	}
	sort.Slice(ports, func(i, j int) bool { return ports[i].Name < ports[j].Name })
	return ports, nil
}

func readVFs(root, pfBase string) []SRIOVVF {
	deviceDir := filepath.Join(pfBase, "device")
	entries, err := os.ReadDir(deviceDir)
	if err != nil {
		return nil
	}
	vfs := make([]SRIOVVF, 0, 8)
	for _, entry := range entries {
		suffix := strings.TrimPrefix(entry.Name(), "virtfn")
		if suffix == entry.Name() || suffix == "" {
			continue
		}
		index, err := strconv.Atoi(suffix)
		if err != nil {
			continue
		}
		virt := filepath.Join(deviceDir, entry.Name())
		vf := SRIOVVF{
			Index: index,
			PCI:   pciAddress(virt),
		}
		if names, err := os.ReadDir(filepath.Join(virt, "net")); err == nil && len(names) > 0 {
			vf.Name = names[0].Name()
			vf.MAC = readSysText(filepath.Join(root, vf.Name, "address"))
			vf.State = readSysText(filepath.Join(root, vf.Name, "operstate"))
		}
		vfs = append(vfs, vf)
	}
	sort.Slice(vfs, func(i, j int) bool { return vfs[i].Index < vfs[j].Index })
	return vfs
}

// ResolveSRIOVVF finds a VF by netdev name or PCI address.
func ResolveSRIOVVF(identifier string) (SRIOVVF, error) {
	identifier = strings.TrimSpace(identifier)
	if identifier == "" {
		return SRIOVVF{}, ErrSRIOVNotFound
	}
	ports, err := ListSRIOV()
	if err != nil {
		return SRIOVVF{}, err
	}
	for _, port := range ports {
		for _, vf := range port.VFs {
			if vf.Name == identifier || vf.PCI == identifier {
				return vf, nil
			}
		}
	}
	return SRIOVVF{}, ErrSRIOVNotFound
}

func pciAddress(path string) string {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return ""
	}
	return filepath.Base(target)
}

func driverName(path string) string {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return ""
	}
	return filepath.Base(target)
}

func readSysText(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func readSysInt(path string) (int, error) {
	value, err := strconv.Atoi(readSysText(path))
	if err != nil {
		return 0, err
	}
	return value, nil
}

// SetSRIOVNumVFs enables or disables virtual functions on a physical NIC.
func SetSRIOVNumVFs(name string, count int) error {
	return setSRIOVNumVFs(sysClassNet, name, count)
}

func setSRIOVNumVFs(root, name string, count int) error {
	if !linkNamePattern.MatchString(name) {
		return ErrLinkName
	}
	if count < 0 {
		return ErrSRIOVCount
	}
	sriovChanges.Lock()
	defer sriovChanges.Unlock()
	ports, err := listSRIOV(root)
	if err != nil {
		return err
	}
	var port *SRIOVPF
	for i := range ports {
		if ports[i].Name == name {
			port = &ports[i]
			break
		}
	}
	if port == nil {
		return ErrSRIOVNotFound
	}
	if count > port.TotalVFs {
		return ErrSRIOVCount
	}
	if count == port.NumVFs {
		return nil
	}
	path := filepath.Join(root, name, "device", "sriov_numvfs")
	// Most drivers only accept a new VF count from zero: their
	// sriov_configure callback returns -EBUSY while VFs are already enabled.
	// Remove the existing VFs first, otherwise changing the count of an
	// enabled PF always fails with "device or resource busy".
	if port.NumVFs > 0 {
		if err := writeSRIOVNumVFs(path, 0); err != nil {
			return err
		}
	}
	if count == 0 {
		return nil
	}
	if err := writeSRIOVNumVFs(path, count); err != nil {
		if port.NumVFs > 0 {
			// Best effort: leave the PF with the VF count it had before.
			_ = writeSRIOVNumVFs(path, port.NumVFs)
		}
		return err
	}
	return nil
}

// writeSRIOVNumVFs writes one VF count to sysfs. It is a variable so tests can
// emulate the driver behavior.
var writeSRIOVNumVFs = func(path string, count int) error {
	if err := os.WriteFile(path, []byte(strconv.Itoa(count)), 0644); err != nil {
		if errors.Is(err, syscall.EBUSY) {
			return fmt.Errorf("%w: %v", ErrSRIOVBusy, err)
		}
		return fmt.Errorf("set %s to %d: %w", path, count, err)
	}
	return nil
}

// PhysicalInterface describes a host NIC and its optional SR-IOV capability.
type PhysicalInterface struct {
	Name         string    `json:"name"`
	PCI          string    `json:"pci"`
	Driver       string    `json:"driver,omitempty"`
	MAC          string    `json:"mac,omitempty"`
	MTU          int       `json:"mtu,omitempty"`
	LinkUp       bool      `json:"linkUp"`
	SRIOVCapable bool      `json:"sriovCapable"`
	TotalVFs     int       `json:"totalVfs,omitempty"`
	NumVFs       int       `json:"numVfs,omitempty"`
	VFs          []SRIOVVF `json:"vfs,omitempty"`
}

// ListPhysical returns all physical NICs, including NICs without SR-IOV.
func ListPhysical() ([]PhysicalInterface, error) {
	return listPhysical(sysClassNet)
}

func listPhysical(root string) ([]PhysicalInterface, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	items := make([]PhysicalInterface, 0, 8)
	for _, entry := range entries {
		name := entry.Name()
		base := filepath.Join(root, name)
		if _, err := os.Lstat(filepath.Join(base, "device")); err != nil {
			continue
		}
		// Virtual functions are shown inside their physical function card.
		if _, err := os.Lstat(filepath.Join(base, "device", "physfn")); err == nil {
			continue
		}
		pci := pciAddress(filepath.Join(base, "device"))
		if pci == "" {
			continue
		}
		item := PhysicalInterface{
			Name:   name,
			PCI:    pci,
			Driver: driverName(filepath.Join(base, "device", "driver")),
			MAC:    readSysText(filepath.Join(base, "address")),
			LinkUp: readSysText(filepath.Join(base, "operstate")) == "up",
		}
		item.MTU, _ = readSysInt(filepath.Join(base, "mtu"))
		item.TotalVFs, _ = readSysInt(filepath.Join(base, "device", "sriov_totalvfs"))
		if item.TotalVFs > 0 {
			item.SRIOVCapable = true
			item.NumVFs, _ = readSysInt(filepath.Join(base, "device", "sriov_numvfs"))
			item.VFs = readVFs(root, base)
		}
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return items, nil
}
