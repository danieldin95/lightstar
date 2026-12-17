package api

import (
	"fmt"
	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/storage"
	"github.com/gorilla/mux"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type Disk struct {
}

func (disk Disk) Router(router *mux.Router) {
	router.HandleFunc("/api/instance/{id}/disk", disk.Get).Methods("GET")
	router.HandleFunc("/api/instance/{id}/disk", disk.Post).Methods("POST")
	router.HandleFunc("/api/instance/{id}/disk/{dev}", disk.Get).Methods("GET")
	router.HandleFunc("/api/instance/{id}/disk/{dev}", disk.Delete).Methods("DELETE")
}

func (disk Disk) Get(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	dev, ok := GetArg(r, "dev")
	if !ok {
		dom := AccessInstance(w, r, uuid)
		if dom == nil {
			return
		}
		defer dom.Free()
		instance := compute.NewInstance(*dom)
		list := schema.ListDisk{
			Items: make([]schema.Disk, 0, 32),
		}
		for _, disk := range instance.Disks {
			if vol, err := storage.FileVolumeInfo(disk.Source, disk.Format); err == nil {
				disk.Volume = schema.Volume{
					Type:       vol.Type,
					Capacity:   vol.Capacity,
					Allocation: vol.Allocation,
				}
			}
			list.Items = append(list.Items, disk)
		}
		sort.SliceStable(list.Items, func(i, j int) bool {
			return list.Items[i].Device < list.Items[j].Device
		})
		list.Metadata.Size = len(list.Items)
		list.Metadata.Total = len(list.Items)
		ResponseJson(w, list)
		return
	} else {
		//TODO
	}
	ResponseMsg(w, 0, dev)
}

func Disk2XML(conf *schema.Disk, dom *compute.Domain) (*compute.DiskXML, error) {
	slotValue, err := strconv.ParseUint(conf.Seq, 10, 8)
	if err != nil {
		slotValue, err = strconv.ParseUint(conf.Seq, 0, 8)
	}
	if err != nil || slotValue < 1 || slotValue > 26 {
		return nil, fmt.Errorf("invalid disk slot %q", conf.Seq)
	}
	slot := uint8(slotValue)
	domain := compute.NewDomainXMLFromDom(dom, false)
	if domain == nil {
		return nil, fmt.Errorf("cannot read guest architecture")
	}
	arm := domain.OS.Type.Arch == schema.ArchARM
	xml := &compute.DiskXML{}
	if conf.Source == "" { // create new disk firstly.
		size := libstar.ToBytes(conf.Size, conf.SizeUnit)
		switch conf.Bus {
		case "virtio", "ide", "scsi":
		default:
			return nil, fmt.Errorf("invalid disk bus %q", conf.Bus)
		}
		if arm && conf.Bus == "ide" {
			conf.Bus = "virtio"
		}
		dir, err := guestDiskDir(domain, conf.Name, conf.Store)
		if err != nil {
			return nil, err
		}
		file, err := storage.CreateImage(dir, compute.DISK.Slot2Name(slot), size, "")
		if err != nil {
			return nil, err
		}
		xml = &compute.DiskXML{
			Type:   "file",
			Device: "disk",
			Driver: compute.DiskDriverXML{
				Name: "qemu",
				Type: "qcow2",
			},
			Source: compute.DiskSourceXML{
				File: file,
			},
			Target: compute.DiskTargetXML{
				Bus: conf.Bus,
				Dev: compute.DISK.Slot2Dev(conf.Bus, slot),
			},
		}
	} else if strings.HasSuffix(conf.Source, ".iso") ||
		strings.HasSuffix(conf.Source, ".ISO") {
		// attach cdrom.
		bus := "ide"
		if arm {
			bus = "scsi"
		}
		file, err := datastoreImage(conf.Source)
		if err != nil {
			return nil, err
		}
		xml = &compute.DiskXML{
			Type:   "file",
			Device: "cdrom",
			Driver: compute.DiskDriverXML{
				Type: "raw",
				Name: "qemu",
			},
			Source: compute.DiskSourceXML{
				File: file,
			},
			Target: compute.DiskTargetXML{
				Bus: bus,
				Dev: compute.DISK.Slot2Dev(bus, slot),
			},
		}
	} else {
		return nil, fmt.Errorf("disk source must be an ISO")
	}
	if !arm && xml.Target.Bus == "virtio" {
		xml.Address = &compute.AddressXML{
			Type:     "pci",
			Domain:   compute.PciDomain,
			Bus:      compute.PciDiskBus,
			Slot:     fmt.Sprintf("0x%x", slot),
			Function: compute.PciFunc,
		}
	}
	return xml, nil
}

func (disk Disk) Post(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	storageChanges.Lock()
	defer storageChanges.Unlock()
	conf := &schema.Disk{}
	if err := GetData(r, conf); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	dom := AccessInstance(w, r, uuid)
	if dom == nil {
		return
	}
	defer dom.Free()

	name, err := dom.GetName()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	conf.Name = name
	xmlObj, err := Disk2XML(conf, dom)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	libstar.Debug("Disk.Post: %s", libstar.XML.Encode(xmlObj))
	flags := compute.DomainDeviceModifyPersistent
	if active, _ := dom.IsActive(); !active {
		flags = compute.DomainDeviceModifyConfig
	}
	if err := dom.AttachDeviceFlags(libstar.XML.Encode(xmlObj), flags); err != nil {
		file := xmlObj.Source.File
		if conf.Source == "" {
			_ = os.Remove(file)
			_ = os.Remove(filepath.Dir(file))
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	ResponseMsg(w, 0, xmlObj.Target.Dev)
}

func (disk Disk) FindByDev(devices *compute.DevicesXML, dev string) *compute.DiskXML {
	if devices == nil || devices.Disks == nil {
		return nil
	}
	for _, disk := range devices.Disks {
		if disk.Target.Dev != dev {
			continue
		}
		// found device
		return &disk
	}
	return nil
}

func (disk Disk) Delete(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	storageChanges.Lock()
	defer storageChanges.Unlock()
	dom := AccessInstance(w, r, uuid)
	if dom == nil {
		return
	}
	defer dom.Free()

	dev, _ := GetArg(r, "dev")
	xml := compute.NewDomainXMLFromDom(dom, true)
	if xml == nil {
		http.Error(w, "Cannot get domain's descXML", http.StatusInternalServerError)
		return
	}
	if d := disk.FindByDev(&xml.Devices, dev); d != nil {
		owned := ownedDisk(xml.Name, *d)
		if owned {
			if err := ensureUnusedImage(d.Source.File, uuid, dev); err != nil {
				http.Error(w, err.Error(), imageGuardStatus(err))
				return
			}
		}
		flags := compute.DomainDeviceModifyPersistent
		if active, _ := dom.IsActive(); !active {
			flags = compute.DomainDeviceModifyConfig
		}
		if err := dom.DetachDeviceFlags(libstar.XML.Encode(d), flags); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if owned {
			// Live device detach may finish asynchronously. Verify the disk is
			// no longer attached before unlinking its image.
			if err := ensureUnusedImage(d.Source.File, "", ""); err != nil {
				http.Error(w, err.Error(), imageGuardStatus(err))
				return
			}
			if err := deleteImage(d.Source.File); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			_ = os.Remove(filepath.Dir(d.Source.File))
		}
	}
	ResponseMsg(w, 0, "")
}
