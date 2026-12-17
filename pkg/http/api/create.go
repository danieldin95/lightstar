package api

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/storage"
)

// The hypervisor can be remote. Never use PolarStar's own CPU to choose
// how to run a guest on a node.
func currentHostArch() string {
	host, arch := compute.HostArchitecture()
	return nodeCPUArch(schema.Hyper{Host: host, CpuVendor: arch})
}

// Direct creates can reference a registered backing file without a template.
// Only the first hard disk determines the guest architecture.
func guestDiskArch(conf *schema.Instance) error {
	if conf.Template != "" || conf.Image != "" || service.SERVICE.Images == nil {
		return nil
	}
	for _, disk := range conf.Disks {
		if strings.HasPrefix(disk.Source, "/dev/") || strings.EqualFold(filepath.Ext(disk.Source), ".iso") {
			continue
		}
		if disk.Source == "" {
			return nil
		}
		source := filepath.Clean(storage.PATH.Unix(disk.Source))
		for _, image := range service.SERVICE.Images.List() {
			if filepath.Clean(storage.PATH.Unix(imageSource(image))) == source {
				arch, _, err := checkImageArch(conf.Arch, image)
				if err != nil {
					return err
				}
				conf.Arch = arch
			}
		}
		break
	}
	return nil
}

func prepareGuestPlatform(conf *schema.Instance, host string) error {
	hostArch, err := schema.NormalizeArch(host)
	if err != nil || hostArch == "" {
		return fmt.Errorf("cannot determine a supported hypervisor architecture (%q)", host)
	}
	if err := guestDiskArch(conf); err != nil {
		return err
	}
	arch, err := schema.NormalizeArch(conf.Arch)
	if err != nil {
		return err
	}
	if arch == "" {
		arch = hostArch
	}
	conf.Arch = arch
	conf.Type = guestDriver(hostArch, arch)
	switch conf.Type {
	case "":
		return fmt.Errorf("guest architecture %s cannot run on a %s node", arch, hostArch)
	case "qemu":
		conf.CpuMode = "custom"
	case "kvm":
		if arch == schema.ArchARM {
			conf.CpuMode = "host-passthrough"
		}
	}
	return nil
}

// Placement and domain creation share the same supported architecture pairs.
func guestDriver(host, guest string) string {
	switch {
	case host == guest && (host == schema.ArchX86 || host == schema.ArchARM):
		return "kvm"
	case host == schema.ArchX86 && guest == schema.ArchARM:
		return "qemu"
	}
	return ""
}

// createInstance validates and defines a libvirt domain together with its
// backing files. It returns the domain (owned by the caller), the XML object
// used as a response fallback, and an HTTP status for the error (0 on
// success). HTTP handlers own the response formatting. It is a variable so
// tests can substitute the libvirt side, like createEnvironmentGuest.
func hasAgentChannel(channels []compute.ChannelDeviceXML) bool {
	for _, channel := range channels {
		if channel.Target.Name == "org.qemu.guest_agent.0" {
			return true
		}
	}
	return false
}

var createInstance = func(conf *schema.Instance) (*compute.Domain, compute.DomainXML, int, error) {
	storageChanges.Lock()
	defer storageChanges.Unlock()

	hyper, err := compute.GetHyper()
	if err != nil {
		return nil, compute.DomainXML{}, http.StatusInternalServerError, err
	}
	// An empty name collapses the per-guest pool path to the datastore itself,
	// which libvirt rejects with "Storage source conflict with pool", so check
	// it here where the message can be useful.
	conf.Name = strings.TrimSpace(conf.Name)
	if !storage.ValidFileName(conf.Name) {
		return nil, compute.DomainXML{}, http.StatusBadRequest, libstar.NewErr("a valid guest name is required")
	}
	if err := prepareGuestPlatform(conf, currentHostArch()); err != nil {
		return nil, compute.DomainXML{}, http.StatusUnprocessableEntity, err
	}
	if dom, _ := hyper.LookupDomainByName(conf.Name); dom != nil {
		return nil, compute.DomainXML{}, http.StatusConflict, libstar.NewErr("%s already existed", conf.Name)
	}
	pool, err := datastoreForGuest(conf.DataStore)
	if err != nil {
		return nil, compute.DomainXML{}, http.StatusBadRequest, err
	}
	guestDir, err := pool.GuestDirectory(conf.Name, true)
	if err != nil {
		return nil, compute.DomainXML{}, http.StatusBadRequest, err
	}
	var created []string
	defined := false
	defer func() {
		if !defined {
			// Everything created for the guest lives in its directory, so the
			// whole tree can go: the disks, the cloud-init seed and the empty
			// console log.
			_ = pool.RemoveGuestDirectory(conf.Name)
		}
	}()
	xmlObj, err := buildInstanceXML(conf, guestDir, &created)
	if err != nil {
		return nil, compute.DomainXML{}, http.StatusBadRequest, err
	}
	// The diagnostics Retry action talks to the guest through qemu-guest-agent,
	// so every new guest carries its virtio channel.
	if !hasAgentChannel(xmlObj.Devices.Channels) {
		xmlObj.Devices.Channels = append(xmlObj.Devices.Channels, compute.ChannelDeviceXML{
			Type: "unix",
			Target: compute.ChannelTargetXML{
				Type: "virtio",
				Name: "org.qemu.guest_agent.0",
			},
		})
	}
	libstar.Info("Instance.create %s: %s", xmlObj.Name, xmlObj.UUID)
	xmlData := libstar.XML.Encode(xmlObj)
	if xmlData == "" {
		return nil, compute.DomainXML{}, http.StatusInternalServerError, libstar.NewErr("DomainXML.Encode has error.")
	}
	dom, err := hyper.DomainDefineXML(xmlData)
	if err != nil {
		return nil, compute.DomainXML{}, http.StatusInternalServerError, err
	}
	defined = true
	file := filepath.Join(storage.PATH.RootXML(), conf.Name+".xml")
	_ = libstar.XML.MarshalSave(xmlObj, file, true)
	if conf.Start == "true" {
		if err := dom.Create(); err != nil {
			// The definition is kept for inspection; the handle is released.
			dom.Free()
			return nil, compute.DomainXML{}, http.StatusInternalServerError, err
		}
	}
	return dom, xmlObj, 0, nil
}
