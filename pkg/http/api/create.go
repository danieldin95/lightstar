package api

import (
	"net/http"
	"path/filepath"
	"strings"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/storage"
)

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
	xmlObj, err := Instance2XML(conf, guestDir, &created)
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
