package api

import (
	"fmt"
	"github.com/danieldin95/lightstar/pkg/cloudinit"
	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/event"
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/network"
	"github.com/danieldin95/lightstar/pkg/portmap"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/storage"
	"github.com/gorilla/mux"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

type Instance struct {
}

// writeCloudInitSeed renders the NoCloud seed; tests substitute it.
var writeCloudInitSeed = cloudinit.WriteSeed

func (ins Instance) Router(router *mux.Router) {
	router.HandleFunc("/api/instance", ins.Get).Methods("GET")
	router.HandleFunc("/api/instance", ins.Post).Methods("POST")
	router.HandleFunc("/api/instance/stats", ins.Stats).Methods("GET")
	router.HandleFunc("/api/instance/usage", ins.Usage).Methods("GET")
	router.HandleFunc("/api/instance/usage/history", ins.UsageHistory).Methods("GET")
	router.HandleFunc("/api/instance/{id}", ins.Get).Methods("GET")
	router.HandleFunc("/api/instance/{id}/shutdown", ins.Shutdown).Methods("PUT")
	router.HandleFunc("/api/instance/{id}/start", ins.Start).Methods("PUT")
	router.HandleFunc("/api/instance/{id}/reset", ins.Reset).Methods("PUT")
	router.HandleFunc("/api/instance/{id}/undefine", ins.Undefine).Methods("PUT")
	router.HandleFunc("/api/instance/{id}/resume", ins.Resume).Methods("PUT")
	router.HandleFunc("/api/instance/{id}/suspend", ins.Suspend).Methods("PUT")
	router.HandleFunc("/api/instance/{id}/title", ins.Title).Methods("PUT")
	router.HandleFunc("/api/instance/{id}/autostart", ins.Autostart).Methods("PUT")
	router.HandleFunc("/api/instance/{id}/destroy", ins.Destroy).Methods("PUT")
	router.HandleFunc("/api/instance/{id}", ins.Delete).Methods("DELETE")
}

type diskSeq struct {
	HdId uint8
	VdId uint8
}

func NewCdXML(file, family string, seq *diskSeq) compute.DiskXML {
	seq.HdId++
	return compute.DiskXML{
		Type:   "block",
		Device: "cdrom",
		Driver: compute.DiskDriverXML{
			Name: "qemu",
			Type: "raw",
		},
		Source: compute.DiskSourceXML{
			Device: file,
		},
		Target: compute.DiskTargetXML{
			Bus: "ide",
			Dev: compute.DISK.Slot2Dev("ide", seq.HdId),
		},
	}
}

func NewIsoXML(file, family string, seq *diskSeq) compute.DiskXML {
	xml := compute.DiskXML{
		Type:   "file",
		Device: "disk",
		Driver: compute.DiskDriverXML{
			Type: "raw",
			Name: "qemu",
		},
		Source: compute.DiskSourceXML{
			File: file,
		},
	}
	name := strings.ToUpper(file)
	xml.Device = "cdrom"
	if family == "linux" && !strings.HasSuffix(name, ".ISO") {
		seq.VdId++
		xml.Target = compute.DiskTargetXML{
			Bus: "virtio",
			Dev: compute.DISK.Slot2Dev("virtio", seq.VdId),
		}
	} else {
		seq.HdId++
		xml.Target = compute.DiskTargetXML{
			Bus: "ide",
			Dev: compute.DISK.Slot2Dev("ide", seq.HdId),
		}
	}
	return xml
}

func NewDiskXML(format, file, bus string, seq *diskSeq) compute.DiskXML {
	disk := compute.DiskXML{
		Type:   "file",
		Device: "disk",
		Driver: compute.DiskDriverXML{
			Name: "qemu",
			Type: format,
		},
		Source: compute.DiskSourceXML{
			File: file,
		},
	}
	switch bus {
	case "virtio":
		seq.VdId++
		disk.Target = compute.DiskTargetXML{
			Bus: bus,
			Dev: compute.DISK.Slot2Dev(bus, seq.VdId),
		}
		disk.Address = &compute.AddressXML{
			Type:     "pci",
			Domain:   compute.PciDomain,
			Bus:      compute.PciDiskBus,
			Slot:     fmt.Sprintf("0x%x", seq.VdId),
			Function: compute.PciFunc,
		}
	case "ide", "scsi":
		seq.HdId++
		disk.Target = compute.DiskTargetXML{
			Bus: bus,
			Dev: compute.DISK.Slot2Dev(bus, seq.HdId),
		}
	}
	return disk
}

// diskSizeBytes returns the configured size of a disk in bytes. Template
// clones carry the minimum disk as raw bytes; other callers keep using the
// Size/SizeUnit pair sent by the Dashboard.
func diskSizeBytes(disk *schema.Disk) uint64 {
	if disk == nil || strings.TrimSpace(disk.Size) == "" {
		return 0
	}
	if strings.EqualFold(disk.SizeUnit, "Bytes") {
		if value, err := strconv.ParseUint(strings.TrimSpace(disk.Size), 10, 64); err == nil {
			return value
		}
	}
	return libstar.ToBytes(disk.Size, disk.SizeUnit)
}

func NewFileXML(disk *schema.Disk, dir, family string, seq *diskSeq, created *[]string) (compute.DiskXML, error) {
	name := compute.DISK.Slot2Name(seq.VdId)
	var file string
	var err error
	if disk.Source != "" {
		backing, err := datastoreImage(disk.Source)
		if err != nil {
			return compute.DiskXML{}, err
		}
		switch disk.Clone {
		case "", "linked":
			file, err = storage.CreateClone(dir, name, backing, disk.Format)
		case "full":
			file = filepath.Join(dir, name)
			if err = storage.CopyImage(backing, file); err != nil {
				file = ""
			}
		default:
			return compute.DiskXML{}, fmt.Errorf("invalid clone mode %q", disk.Clone)
		}
	} else {
		file, err = storage.CreateImage(dir, name, libstar.ToBytes(disk.Size, disk.SizeUnit), "")
	}
	if err != nil {
		return compute.DiskXML{}, err
	}
	*created = append(*created, file)
	// A disk cloned from a catalogue image inherits that image's virtual size.
	// Grow it to the template's minimum disk without ever shrinking the image.
	if disk.Source != "" {
		if size := diskSizeBytes(disk); size > 0 {
			if err := storage.ResizeImage(file, size); err != nil {
				return compute.DiskXML{}, err
			}
		}
	}
	bus := "ide"
	if family == "linux" {
		bus = "virtio"
	}
	return NewDiskXML("qcow2", file, bus, seq), nil
}

func Instance2XML(conf *schema.Instance, guestDir string, created *[]string) (compute.DomainXML, error) {
	dom := compute.DomainXML{
		Type: "kvm",
		Name: conf.Name,
		UUID: libstar.GenUUID(),
		Devices: compute.DevicesXML{
			Disks:       make([]compute.DiskXML, 0, 2),
			Graphics:    make([]compute.GraphicsXML, 2), // vnc/spice
			Interfaces:  make([]compute.InterfaceXML, 0, 1),
			Controllers: make([]compute.ControllerXML, 4),
			Inputs:      make([]compute.InputDeviceXML, 1), // <input type="tablet" bus="usb"/>
		},
		OS: compute.OSXML{
			Type: compute.OSTypeXML{
				Arch:  conf.Arch,
				Value: "hvm",
			},
			Boot: make([]compute.OSBootXML, 3),
			BootMenu: compute.OSBootMenuXML{
				Enable: "yes",
			},
		},
	}
	if dom.OS.Type.Arch == "" {
		dom.OS.Type.Arch = "x86_64" // i386
	}
	// boot sequence.
	if conf.Boots == "" {
		conf.Boots = "hd,cdrom,network"
	}
	for i, v := range strings.Split(conf.Boots, ",") {
		if i < 3 {
			dom.OS.Boot[i] = compute.OSBootXML{
				Dev: v,
			}
		}
	}
	// features
	dom.Features = compute.FeaturesXML{
		Apic: &compute.APICXML{},
		Acpi: &compute.ACPIXML{},
		Pae:  &compute.PaeXML{},
	}
	// cpu and memory
	if conf.CpuMode != "" {
		dom.CPU = compute.CPUXML{
			Mode:  conf.CpuMode,
			Check: "full",
		}
	}
	dom.VCPU = compute.VCPUXML{
		Placement: "static",
		Value:     fmt.Sprintf("%d", conf.MaxCpu),
	}
	dom.Memory = compute.MemXML{
		Value: fmt.Sprintf("%d", conf.MaxMem),
		Type:  "KiB",
	}
	dom.CurMem = compute.CurMemXML{
		Value: fmt.Sprintf("%d", conf.MaxMem),
		Type:  "KiB",
	}
	// vnc
	pass := libstar.GenToken(8)
	dom.Devices.Graphics[0] = compute.GraphicsXML{
		Type:     "vnc",
		Listen:   "0.0.0.0",
		Port:     "-1",
		AutoPort: "yes",
		Password: pass,
	}
	dom.Devices.Graphics[1] = compute.GraphicsXML{
		Type:     "spice",
		Listen:   "0.0.0.0",
		Port:     "-1",
		AutoPort: "yes",
		Password: pass,
	}
	// controllers
	dom.Devices.Controllers[0] = compute.ControllerXML{
		Type:  "pci",
		Index: "0",
		Model: "pci-root",
	}
	for i := 1; i < len(dom.Devices.Controllers); i++ {
		dom.Devices.Controllers[i] = compute.ControllerXML{
			Type:  "pci",
			Index: strconv.Itoa(i),
			Model: "pci-bridge",
		}
	}
	//
	dom.Devices.Controllers = append(dom.Devices.Controllers, compute.ControllerXML{
		Type:  "virtio-serial",
		Index: "0",
	})
	// disks
	seq := &diskSeq{}
	for _, disk := range conf.Disks {
		file := disk.Source
		obj := compute.DiskXML{}
		if strings.HasPrefix(file, "/dev") {
			obj = NewCdXML(file, conf.Family, seq)
		} else if strings.HasSuffix(file, ".iso") || strings.HasSuffix(file, ".ISO") {
			source, err := datastoreImage(file)
			if err != nil {
				return dom, err
			}
			obj = NewIsoXML(source, conf.Family, seq)
		} else {
			var err error
			if obj, err = NewFileXML(&disk, guestDir, conf.Family, seq, created); err != nil {
				return dom, err
			}
		}
		dom.Devices.Disks = append(dom.Devices.Disks, obj)
	}

	// cloud-init NoCloud seed (SSH keys and first-boot configuration).
	if conf.CloudInit != nil {
		initCfg := cloudinit.Config{
			Hostname: conf.CloudInit.Hostname,
			User:     conf.CloudInit.User,
			SSHKeys:  conf.CloudInit.SSHKeys,
			UserData: conf.CloudInit.UserData,
		}
		if initCfg.Hostname == "" {
			initCfg.Hostname = conf.Name
		}
		var seedPath string
		var err error
		if conf.CloudInit.SeedIso != "" {
			seedPath, err = datastoreImage(conf.CloudInit.SeedIso)
		} else {
			seedPath, err = writeCloudInitSeed(initCfg, guestDir)
		}
		if err != nil {
			return dom, err
		}
		if conf.CloudInit.SeedIso == "" {
			*created = append(*created, seedPath)
		}
		seq.HdId++
		dom.Devices.Disks = append(dom.Devices.Disks, compute.DiskXML{
			Type:   "file",
			Device: "cdrom",
			Driver: compute.DiskDriverXML{Name: "qemu", Type: "raw"},
			Source: compute.DiskSourceXML{File: seedPath},
			Target: compute.DiskTargetXML{Bus: "ide", Dev: compute.DISK.Slot2Dev("ide", seq.HdId)},
		})
	}

	// interfaces
	for i, inf := range conf.Interfaces {
		seq := fmt.Sprintf("0x%x", i+1)
		source := inf.Source
		br, _ := network.BRIDGE.Get(source)
		obj := Interface2XML(source, "virtio", seq, br.Type, "", "")
		switch conf.Family {
		case "linux":
			obj.Model = &compute.InterfaceModelXML{
				Type: "virtio",
			}
		case "windows":
			obj.Model = &compute.InterfaceModelXML{
				Type: "rtl8139", //e1000,rtl8139
			}
		default:
			obj.Model = &compute.InterfaceModelXML{
				Type: "rtl8139",
			}
		}
		dom.Devices.Interfaces = append(dom.Devices.Interfaces, *obj)
	}
	// inputs
	dom.Devices.Inputs[0] = compute.InputDeviceXML{
		Type: "tablet",
		Bus:  "usb",
	}
	// sound
	dom.Devices.Sound = compute.SoundDeviceXML{
		Model: "ich6",
	}
	// video
	dom.Devices.Video = compute.VideoDeviceXML{
		Model: compute.VideoModelXML{
			Type: "qxl",
		},
	}
	// channel
	dom.Devices.Channels = append(dom.Devices.Channels, compute.ChannelDeviceXML{
		Type: "spicevmc",
		Target: compute.ChannelTargetXML{
			Type: "virtio",
			Name: "com.redhat.spice.0",
		},
	})
	dom.Devices.Channels = append(dom.Devices.Channels, compute.ChannelDeviceXML{
		Type: "spiceport",
		Source: compute.ChannelSourceXML{
			Channel: "org.spice-space.webdav.0",
		},
		Target: compute.ChannelTargetXML{
			Type: "virtio",
			Name: "org.spice-space.webdav.0",
		},
	})
	// qemu-guest-agent powers IP discovery and graceful shutdown.
	dom.Devices.Channels = append(dom.Devices.Channels, compute.ChannelDeviceXML{
		Type:   "unix",
		Source: compute.ChannelSourceXML{Mode: "bind"},
		Target: compute.ChannelTargetXML{
			Type: "virtio",
			Name: "org.qemu.guest_agent.0",
		},
	})
	// Keep the serial console on the host: boot diagnostics and the project
	// bootstrap transcript land in <guest dir>/console.log, so they can be read
	// without any agent or SSH access inside the guest.
	if path, err := prepareConsoleLog(guestDir); err != nil {
		libstar.Warn("instance.console %s: %v", conf.Name, err)
	} else {
		dom.Devices.Serials = []compute.SerialXML{{
			Type:   "pty",
			Log:    &compute.ChardevLogXML{File: path, Append: "on"},
			Target: &compute.SerialTargetXML{Port: "0"},
		}}
		*created = append(*created, path)
	}
	return dom, nil
}

// consoleLogName is the per-guest serial console transcript.
const consoleLogName = "console.log"

// prepareConsoleLog creates the console transcript with permissions qemu can
// write to. Failing here only disables console capture for the guest, it never
// blocks creation.
func prepareConsoleLog(guestDir string) (string, error) {
	path := filepath.Join(guestDir, consoleLogName)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0666)
	if err != nil {
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	if err := os.Chmod(path, 0666); err != nil {
		return "", err
	}
	return path, nil
}

// lookupGuest resolves a guest by UUID or name for ownership checks. It is a
// variable so ownership tests can run without libvirt.
var lookupGuest = compute.LookupDomainByUUIDName

// AccessInstance resolves the target guest by UUID or name and verifies that
// the signed-in user owns it. It writes the HTTP error and returns nil when the
// request must not continue; callers own the returned domain and must free it.
func AccessInstance(w http.ResponseWriter, r *http.Request, id string) *compute.Domain {
	user, ok := GetUser(r)
	if !ok {
		http.Error(w, "Authorization Required", http.StatusUnauthorized)
		return nil
	}
	dom, err := lookupGuest(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return nil
	}
	if !CanAccessInstance(&user, "", dom.UUID, dom.Name) {
		_ = dom.Free()
		http.Error(w, "access to instance denied", http.StatusForbidden)
		return nil
	}
	return dom
}

// CanAccessInstance is the ownership predicate shared by list filters; host is
// the zone name for a remote node and empty for the local hypervisor. Besides
// the explicit user assignment list and the legacy name prefix, a guest owns the
// instances whose automation metadata records them as the owner: creating a
// guest with a guest token must make it reachable immediately, without an
// administrator editing the account first.
func CanAccessInstance(user *schema.User, host, uuid, name string) bool {
	if user == nil {
		return false
	}
	if service.CanAccessInstance(*user, host, uuid, name) {
		return true
	}
	if user.Type != "guest" || user.Name == "" || name == "" {
		return false
	}
	// Remote-zone guests are not described by the local instance metadata store.
	if host != "" && host != "localhost" {
		return false
	}
	if service.SERVICE.Meta == nil {
		return false
	}
	meta, ok := service.SERVICE.Meta.Get(name)
	return ok && meta.Owner == user.Name
}

func (ins Instance) GetByUser(user *schema.User, host string, list *schema.ListInstance) {
	domains, err := compute.ListDomains()
	if err != nil {
		return
	}
	// Each domain needs several virsh round-trips; build them in parallel so
	// the instances page and the dashboard counters do not add up serially.
	items := make([]schema.Instance, len(domains))
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i := range domains {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			items[index] = compute.NewInstance(domains[index])
		}(i)
	}
	wg.Wait()
	for _, inst := range items {
		if CanAccessInstance(user, host, inst.UUID, inst.Name) {
			list.Items = append(list.Items, inst)
		}
	}
}

func (ins Instance) Stats(w http.ResponseWriter, r *http.Request) {
	user, _ := GetUser(r)
	// list all instances.
	list := schema.ListInstance{
		Items: make([]schema.Instance, 0, 32),
	}
	ins.GetByUser(&user, "", &list)

	// calculator stats.
	stats := schema.InstancesStats{}
	for _, obj := range list.Items {
		stats.AllocMem += obj.MaxMem
		stats.AllocCpu += obj.MaxCpu
		switch obj.State {
		case "running":
			stats.Running += 1
			stats.OccupiedMem += obj.MaxMem
			stats.OccupiedCpu += obj.MaxCpu
		case "shutoff":
			stats.Shutdown += 1
		default:
			stats.Others += 1
		}
		for _, disk := range obj.Disks {
			stats.AllocStorage += disk.Volume.Capacity
		}
	}
	ResponseJson(w, stats)
	return
}

func (ins Instance) Get(w http.ResponseWriter, r *http.Request) {
	uuid, ok := GetArg(r, "id")
	if !ok {
		user, _ := GetUser(r)
		list := schema.ListInstance{
			Items: make([]schema.Instance, 0, 32),
		}
		// list all instances.
		ins.GetByUser(&user, "", &list)
		sort.SliceStable(list.Items, func(i, j int) bool {
			return list.Items[i].Name < list.Items[j].Name
		})
		list.Metadata.Size = len(list.Items)
		list.Metadata.Total = len(list.Items)
		ResponseJson(w, list)
		return
	}

	dom := AccessInstance(w, r, uuid)
	if dom == nil {
		return
	}
	defer dom.Free()
	format := GetQueryOne(r, "format")
	if format == "xml" {
		xmlDesc, err := dom.GetXMLDesc(true)
		if err == nil {
			ResponseXML(w, xmlDesc)
		} else {
			ResponseXML(w, "<error>"+err.Error()+"</error>")
		}
	} else {
		ResponseJson(w, compute.NewInstance(*dom))
	}
}

func (ins Instance) Post(w http.ResponseWriter, r *http.Request) {
	conf := &schema.Instance{}
	if err := GetData(r, conf); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	dom, xmlObj, status, err := createInstance(conf)
	if err != nil {
		http.Error(w, err.Error(), status)
		return
	}
	defer dom.Free()
	if domXML := compute.NewDomainXMLFromDom(dom, true); domXML != nil {
		ResponseJson(w, domXML)
	} else {
		ResponseJson(w, xmlObj)
	}
}

func (ins Instance) Execute(w http.ResponseWriter, r *http.Request, uuid, action string) {
	storageChanges.Lock()
	defer storageChanges.Unlock()
	dom := AccessInstance(w, r, uuid)
	if dom == nil {
		return
	}
	defer dom.Free()

	switch action {
	case "start":
		if err := dom.Create(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if err := schema.AUTOSTART.Add(schema.AutostartGuest, dom.Name); err != nil {
			libstar.Warn("Instance.Put: start autostart %s", err)
		}
		if err := dom.SetAutostart(false); err != nil {
			libstar.Warn("Instance.Put: start %s", err)
		}
	case "shutdown":
		if err := dom.ShutdownFlags(compute.DomainShutdownAcpi); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if err := schema.AUTOSTART.Remove(schema.AutostartGuest, dom.Name); err != nil {
			libstar.Warn("Instance.Put: shutdown autostart %s", err)
		}
		if err := dom.SetAutostart(false); err != nil {
			libstar.Warn("Instance.Put: shutdown %s", err)
		}
	case "suspend":
		if err := dom.Suspend(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	case "reset":
		if err := dom.Reset(0); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	case "destroy":
		if err := dom.DestroyFlags(compute.DomainDestroyGraceful); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	case "resume":
		if err := dom.Resume(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	case "undefine":
		if err := dom.Undefine(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if err := schema.AUTOSTART.Remove(schema.AutostartGuest, dom.Name); err != nil {
			libstar.Warn("Instance.Put: undefine autostart %s", err)
		}
	}
	ResponseMsg(w, 0, "success")
}

func (ins Instance) Shutdown(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	ins.Execute(w, r, uuid, "shutdown")
}

func (ins Instance) Start(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	ins.Execute(w, r, uuid, "start")
}

func (ins Instance) Suspend(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	ins.Execute(w, r, uuid, "suspend")
}

func (ins Instance) Resume(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	ins.Execute(w, r, uuid, "resume")
}

func (ins Instance) Destroy(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	ins.Execute(w, r, uuid, "destroy")
}

func (ins Instance) Reset(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	ins.Execute(w, r, uuid, "reset")
}

func (ins Instance) Undefine(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	ins.Execute(w, r, uuid, "undefine")
}

func (ins Instance) Autostart(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	enable := GetQueryOne(r, "enable")
	on := !(enable == "false" || enable == "0" || enable == "no" || enable == "off")
	dom := AccessInstance(w, r, uuid)
	if dom == nil {
		return
	}
	defer dom.Free()

	var aerr error
	if on {
		aerr = schema.AUTOSTART.Add(schema.AutostartGuest, dom.Name)
	} else {
		aerr = schema.AUTOSTART.Remove(schema.AutostartGuest, dom.Name)
	}
	if aerr != nil {
		http.Error(w, aerr.Error(), http.StatusInternalServerError)
		return
	}
	// libvirt must never start the guest behind our back.
	if err := dom.SetAutostart(false); err != nil {
		libstar.Warn("Instance.Autostart: disable hyper autostart %s", err)
	}
	ResponseMsg(w, 0, "success")
}

func (ins Instance) Title(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")

	conf := &schema.Instance{}
	if err := GetData(r, conf); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	dom := AccessInstance(w, r, uuid)
	if dom == nil {
		return
	}
	defer dom.Free()

	if err := dom.SetMetadataTitle(conf.Title, true); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	ResponseMsg(w, 0, "success")
}

func (ins Instance) Delete(w http.ResponseWriter, r *http.Request) {
	uuid, _ := GetArg(r, "id")
	dom := AccessInstance(w, r, uuid)
	if dom == nil {
		return
	}
	defer dom.Free()
	if status, err := deleteInstance(dom); err != nil {
		http.Error(w, err.Error(), status)
		return
	}
	ResponseMsg(w, 0, "success")
}

// deleteInstance removes an inactive guest and its owned disks. It returns an
// HTTP status for the error (0 on success) so both the HTTP handler and the
// environment API can reuse it. It is a variable so tests can substitute the
// libvirt side.
var deleteInstance = func(dom *compute.Domain) (int, error) {
	storageChanges.Lock()
	defer storageChanges.Unlock()
	active, err := dom.IsActive()
	if err != nil || active {
		return http.StatusConflict, libstar.NewErr("guest must be inactive before removal")
	}
	xml := compute.NewDomainXMLFromDom(dom, false)
	if xml == nil {
		return http.StatusInternalServerError, libstar.NewErr("cannot read guest disk paths")
	}
	var owned []string
	for _, disk := range xml.Devices.Disks {
		if ownedDisk(xml.Name, disk) {
			if err := ensureUnusedImage(disk.Source.File, xml.UUID, ""); err != nil {
				return http.StatusConflict, err
			}
			owned = append(owned, disk.Source.File)
		}
	}
	// The guest and its disks are going away, so its snapshots go with them.
	// Dropping the metadata one snapshot at a time keeps working on libvirt
	// 5.3, where `undefine --snapshots-metadata` crashes the daemon, and it
	// still fails clearly if a snapshot cannot be released, before anything is
	// undefined.
	if err := dom.DropSnapshots(); err != nil {
		return http.StatusConflict, err
	}
	if err := dom.Undefine(); err != nil {
		return http.StatusInternalServerError, err
	}
	if err := schema.AUTOSTART.Remove(schema.AutostartGuest, dom.Name); err != nil {
		libstar.Warn("Instance.Delete: autostart %s", err)
	}
	for _, file := range owned {
		if err := deleteImage(file); err != nil {
			return http.StatusInternalServerError, err
		}
	}
	if portmap.MGR.DropInstance(xml.UUID) > 0 || portmap.MGR.DropInstance(xml.Name) > 0 {
		libstar.Info("Instance.Delete: dropped port mappings for %s", xml.Name)
	}
	pools, _ := storage.ListPools()
	for i := range pools {
		// The guest directory also holds the console transcript and the
		// cloud-init seed, so removing the empty folder is not enough: whatever
		// is left behind would show up in the datastore browser forever.
		if err := pools[i].RemoveGuestDirectory(xml.Name); err != nil {
			libstar.Warn("Instance.Delete: guest directory %s: %v", xml.Name, err)
		}
	}
	// A facts consumer uses the event to stop tracking the guest. Bundles are
	// deliberately kept: evidence outlives the resource.
	faultSeen.Delete(xml.UUID)
	var labels map[string]string
	if service.SERVICE.Meta != nil {
		if meta, ok := service.SERVICE.Meta.Get(xml.Name); ok {
			labels = meta.Labels
		}
	}
	event.Publish(event.Event{
		Type: "instance.deleted",
		Node: "localhost",
		Data: map[string]interface{}{
			"name":   xml.Name,
			"uuid":   xml.UUID,
			"labels": labels,
		},
	})
	return 0, nil
}
