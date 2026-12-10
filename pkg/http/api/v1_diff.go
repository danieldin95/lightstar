package api

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/gorilla/mux"
)

// DiffV1 reports drift between the persistent domain configuration and the
// live domain. It answers the "was the environment tampered with" question
// without comparing raw XML, which differs in incidental runtime attributes.
type DiffV1 struct{}

func (DiffV1) Router(router *mux.Router) {
	router.HandleFunc("/api/v1/instance/{id}/diff", DiffV1{}.Get).Methods("GET")
	router.HandleFunc("/api/v1/environment/{name}/diff", DiffV1{}.Environment).Methods("GET")
}

// guestPersistentXML and guestLiveXML are injectable for tests.
var guestPersistentXML = func(dom *compute.Domain) (string, error) {
	return dom.GetXMLDesc(false)
}

var guestLiveXML = func(dom *compute.Domain) (string, error) {
	return dom.GetLiveXMLDesc()
}

type diffChange struct {
	Kind    string `json:"kind"` // added | removed | changed
	Path    string `json:"path"`
	Field   string `json:"field,omitempty"`
	Desired string `json:"desired,omitempty"`
	Actual  string `json:"actual,omitempty"`
}

type diffCheck struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

type diffResponse struct {
	Instance    string       `json:"instance"`
	UUID        string       `json:"uuid"`
	Environment string       `json:"environment,omitempty"`
	GeneratedAt string       `json:"generatedAt"`
	Equal       bool         `json:"equal"`
	Changes     []diffChange `json:"changes"`
	Checks      []diffCheck  `json:"checks"`
}

// Get returns the drift of one guest.
func (DiffV1) Get(w http.ResponseWriter, r *http.Request) {
	dom, _, ok := v1Guest(w, r)
	if !ok {
		return
	}
	defer dom.Free()
	payload, status, code, err := instanceDrift(dom)
	if err != nil {
		ErrorJson(w, status, code, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	ResponseJson(w, payload)
}

// Environment returns the drift of the environment guest.
func (DiffV1) Environment(w http.ResponseWriter, r *http.Request) {
	environment, _, ok := v1Environment(w, r)
	if !ok {
		return
	}
	if environment.InstanceName == "" {
		ErrorJson(w, http.StatusNotFound, "not_found", "environment guest is gone")
		return
	}
	dom, err := lookupGuest(environment.InstanceName)
	if err != nil || dom == nil {
		ErrorJson(w, http.StatusNotFound, "not_found", "environment guest is gone")
		return
	}
	defer dom.Free()
	payload, status, code, err := instanceDrift(dom)
	if err != nil {
		ErrorJson(w, status, code, err.Error())
		return
	}
	payload.Environment = environment.Name
	w.Header().Set("Cache-Control", "no-store")
	ResponseJson(w, payload)
}

// instanceDrift compares the persistent and live XML of a guest.
func instanceDrift(dom *compute.Domain) (diffResponse, int, string, error) {
	inst := compute.NewInstance(*dom)
	loadInstanceMeta(&inst)
	payload := diffResponse{
		Instance:    inst.Name,
		UUID:        inst.UUID,
		Environment: inst.Labels[EnvironmentLabel],
		GeneratedAt: time.Now().Format(time.RFC3339),
		Changes:     []diffChange{},
		Checks:      []diffCheck{},
	}
	persistent, err := guestPersistentXML(dom)
	if err != nil {
		return payload, http.StatusServiceUnavailable, "desired_state", err
	}
	live, err := guestLiveXML(dom)
	if err != nil {
		return payload, http.StatusServiceUnavailable, "live_state", err
	}
	desired, err := compute.ParseDomainXML(persistent)
	if err != nil {
		return payload, http.StatusInternalServerError, "desired_state", err
	}
	actual, err := compute.ParseDomainXML(live)
	if err != nil {
		return payload, http.StatusInternalServerError, "live_state", err
	}
	payload.Changes, payload.Checks = domainDrift(desired, actual)
	payload.Equal = len(payload.Changes) == 0
	return payload, 0, "", nil
}

// domainDrift is the pure comparison used by the handler and its tests.
func domainDrift(desired, live *compute.DomainXML) ([]diffChange, []diffCheck) {
	changes := make([]diffChange, 0, 8)
	add := func(kind, path, field, want, got string) {
		changes = append(changes, diffChange{Kind: kind, Path: path, Field: field, Desired: want, Actual: got})
	}
	if desired.VCPU.Value != live.VCPU.Value {
		add("changed", "vcpu", "count", desired.VCPU.Value, live.VCPU.Value)
	}
	if desired.Memory.Value != live.Memory.Value {
		add("changed", "memory", "size", desired.Memory.Value, live.Memory.Value)
	}

	desiredDisks := indexDisks(desired.Devices.Disks)
	liveDisks := indexDisks(live.Devices.Disks)
	for _, key := range unionKeys(desiredDisks, liveDisks) {
		want, hasWant := desiredDisks[key]
		got, hasGot := liveDisks[key]
		path := "devices/disk[" + key + "]"
		switch {
		case !hasGot:
			add("removed", path, "", diskSummary(want), "")
			continue
		case !hasWant:
			add("added", path, "", "", diskSummary(got))
			continue
		}
		if want.Source.File != got.Source.File {
			add("changed", path, "source", want.Source.File, got.Source.File)
		}
		if want.Driver.Type != got.Driver.Type {
			add("changed", path, "driver", want.Driver.Type, got.Driver.Type)
		}
		if want.Target.Bus != got.Target.Bus {
			add("changed", path, "bus", want.Target.Bus, got.Target.Bus)
		}
		if want.Device != got.Device {
			add("changed", path, "device", want.Device, got.Device)
		}
	}

	desiredNICs := indexInterfaces(desired.Devices.Interfaces)
	liveNICs := indexInterfaces(live.Devices.Interfaces)
	for _, key := range unionKeys(desiredNICs, liveNICs) {
		want, hasWant := desiredNICs[key]
		got, hasGot := liveNICs[key]
		path := "devices/interface[" + key + "]"
		switch {
		case !hasGot:
			add("removed", path, "", interfaceSummary(want), "")
			continue
		case !hasWant:
			add("added", path, "", "", interfaceSummary(got))
			continue
		}
		if want.Type != got.Type {
			add("changed", path, "type", want.Type, got.Type)
		}
		if wantSource(want) != wantSource(got) {
			add("changed", path, "source", wantSource(want), wantSource(got))
		}
		if wantModel(want) != wantModel(got) {
			add("changed", path, "model", wantModel(want), wantModel(got))
		}
	}

	desiredChannels := channelNames(desired.Devices.Channels)
	liveChannels := channelNames(live.Devices.Channels)
	for _, name := range setDifference(desiredChannels, liveChannels) {
		add("removed", "devices/channel["+name+"]", "", name, "")
	}
	for _, name := range setDifference(liveChannels, desiredChannels) {
		add("added", "devices/channel["+name+"]", "", "", name)
	}

	desiredConsole := serialLog(desired.Devices.Serials)
	liveConsole := serialLog(live.Devices.Serials)
	if desiredConsole != liveConsole {
		add("changed", "devices/serial", "log", desiredConsole, liveConsole)
	}

	checks := []diffCheck{
		{
			Name:   "guest_agent",
			OK:     liveChannels["org.qemu.guest_agent.0"],
			Detail: channelDetail(liveChannels, "org.qemu.guest_agent.0"),
		},
		{
			Name:   "console_log",
			OK:     liveConsole != "",
			Detail: consoleDetail(liveConsole),
		},
		{
			Name:   "cloud_init_seed",
			OK:     hasCDROM(live.Devices.Disks),
			Detail: cdromDetail(live.Devices.Disks),
		},
	}
	sort.SliceStable(changes, func(i, j int) bool {
		if changes[i].Path == changes[j].Path {
			return changes[i].Field < changes[j].Field
		}
		return changes[i].Path < changes[j].Path
	})
	return changes, checks
}

func indexDisks(disks []compute.DiskXML) map[string]compute.DiskXML {
	out := make(map[string]compute.DiskXML, len(disks))
	for i, disk := range disks {
		key := disk.Target.Dev
		if key == "" {
			key = fmt.Sprintf("#%d", i)
		}
		out[key] = disk
	}
	return out
}

func indexInterfaces(nics []compute.InterfaceXML) map[string]compute.InterfaceXML {
	out := make(map[string]compute.InterfaceXML, len(nics))
	for i, nic := range nics {
		key := nic.Mac.Address
		if key == "" {
			key = fmt.Sprintf("#%d", i)
		}
		out[key] = nic
	}
	return out
}

func unionKeys[T any](a, b map[string]T) []string {
	seen := make(map[string]bool, len(a)+len(b))
	keys := make([]string, 0, len(a)+len(b))
	for key := range a {
		if !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	for key := range b {
		if !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}

func setDifference(a, b map[string]bool) []string {
	out := make([]string, 0, len(a))
	for key := range a {
		if !b[key] {
			out = append(out, key)
		}
	}
	sort.Strings(out)
	return out
}

func diskSummary(disk compute.DiskXML) string {
	return strings.TrimSpace(disk.Source.File + " " + disk.Target.Dev)
}

func wantSource(nic compute.InterfaceXML) string {
	switch nic.Type {
	case "bridge":
		return nic.Source.Bridge
	case "network":
		return nic.Source.Network
	case "direct":
		return nic.Source.Dev
	case "vhostuser":
		return nic.Source.Path
	default:
		return nic.Source.Bridge + nic.Source.Network + nic.Source.Dev
	}
}

func wantModel(nic compute.InterfaceXML) string {
	if nic.Model == nil {
		return ""
	}
	return nic.Model.Type
}

func interfaceSummary(nic compute.InterfaceXML) string {
	return strings.TrimSpace(nic.Type + " " + wantSource(nic) + " " + nic.Mac.Address)
}

func channelNames(channels []compute.ChannelDeviceXML) map[string]bool {
	out := make(map[string]bool, len(channels))
	for _, channel := range channels {
		name := channel.Target.Name
		if name == "" {
			name = channel.Source.Channel
		}
		if name != "" {
			out[name] = true
		}
	}
	return out
}

func serialLog(serials []compute.SerialXML) string {
	for _, serial := range serials {
		if serial.Log != nil && strings.TrimSpace(serial.Log.File) != "" {
			return strings.TrimSpace(serial.Log.File)
		}
	}
	return ""
}

func hasCDROM(disks []compute.DiskXML) bool {
	for _, disk := range disks {
		if disk.Device == "cdrom" && disk.Source.File != "" {
			return true
		}
	}
	return false
}

func channelDetail(channels map[string]bool, name string) string {
	if channels[name] {
		return "configured"
	}
	return "not configured"
}

func consoleDetail(path string) string {
	if path == "" {
		return "not captured"
	}
	return path
}

func cdromDetail(disks []compute.DiskXML) string {
	for _, disk := range disks {
		if disk.Device == "cdrom" && disk.Source.File != "" {
			return disk.Source.File
		}
	}
	return "not configured"
}
