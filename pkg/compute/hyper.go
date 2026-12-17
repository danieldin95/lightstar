package compute

import (
	"bufio"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/virsh"
)

type HyperListener struct {
	Opened func(h *HyperVisor) error
	Closed func(h *HyperVisor) error
}

type HyperVisor struct {
	Url        string
	Schema     string
	Address    string
	Path       string
	Host       string
	Listener   []HyperListener
	ConnedTime int64
	Lock       sync.RWMutex
	Ticker     *time.Ticker
	Done       chan bool
	IdleUtil   uint64
	PrevCPUAll uint64
	PrevIdle   uint64
	HasPrevCPU bool
	DomUtil    map[string]uint64
}

func parseUrl(url string) (address, path string) {
	if strings.Contains(url, "://") {
		shortURL := strings.SplitN(url, "://", 2)[1]
		address = strings.SplitN(shortURL, "/", 2)[0]
		if strings.Contains(shortURL, "/") {
			path = strings.SplitN(shortURL, "/", 2)[1]
		}
		if strings.Contains(address, "@") {
			address = strings.SplitN(address, "@", 2)[1]
		}
	}
	return address, path
}

func (h *HyperVisor) open() error {
	if _, err := virsh.Run(h.Url, "uri"); err != nil {
		return err
	}
	if h.ConnedTime <= 0 {
		h.ConnedTime = time.Now().Unix()
		for _, listen := range h.Listener {
			if listen.Opened != nil {
				_ = listen.Opened(h)
			}
		}
	}
	return nil
}

func (h *HyperVisor) UpTime() int64 {
	if h.ConnedTime <= 0 {
		return 0
	}
	return time.Now().Unix() - h.ConnedTime
}

func (h *HyperVisor) Open() error {
	h.Lock.Lock()
	defer h.Lock.Unlock()
	return h.open()
}

func (h *HyperVisor) AddListener(listen HyperListener) {
	h.Listener = append(h.Listener, listen)
}

func (h *HyperVisor) SetUrl(name string) {
	h.Url = name
	h.Schema = strings.SplitN(h.Url, "://", 2)[0]
	switch h.Schema {
	case "qemu+ssh", "qemu+tcp", "qemu+tls":
		h.Address, h.Path = parseUrl(h.Url)
	default:
		h.Address = "localhost"
		h.Path = "system"
	}
	if strings.Contains(h.Address, ":") {
		h.Address = strings.SplitN(h.Address, ":", 2)[0]
	}
	h.Host = h.Address
}

func (h *HyperVisor) FigureCPU() error {
	if err := h.Open(); err != nil {
		return err
	}
	out, err := virsh.Run(h.Url, "nodecpustats")
	if err != nil {
		return err
	}
	kv := virsh.ParseKV(out)
	idle := parseUint(kv["idle"])
	user := parseUint(kv["user"])
	kernel := parseUint(kv["kernel"])
	iowait := parseUint(kv["iowait"])
	total := idle + user + kernel + iowait
	if total == 0 {
		return nil
	}

	// Use delta between two samples so util matches tools like `top`.
	// top CPU% ~= (busyDelta / totalDelta) over sampling window.
	h.Lock.Lock()
	defer h.Lock.Unlock()
	if !h.HasPrevCPU {
		h.PrevCPUAll = total
		h.PrevIdle = idle + iowait
		h.HasPrevCPU = true
		// Keep a fallback ratio for first sample.
		h.IdleUtil = 1000 * (idle + iowait) / total
		return nil
	}
	curIdle := idle + iowait
	if total < h.PrevCPUAll || curIdle < h.PrevIdle {
		h.PrevCPUAll = total
		h.PrevIdle = curIdle
		h.IdleUtil = 1000 * curIdle / total
		return nil
	}
	deltaTotal := total - h.PrevCPUAll
	deltaIdle := curIdle - h.PrevIdle
	if deltaTotal > 0 && deltaIdle <= deltaTotal {
		h.IdleUtil = 1000 * deltaIdle / deltaTotal
	}
	h.PrevCPUAll = total
	h.PrevIdle = curIdle
	return nil
}

func parseUint(v string) uint64 {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	n, _ := strconv.ParseUint(strings.Fields(v)[0], 10, 64)
	return n
}

func (h *HyperVisor) LoopForever() {
	for {
		select {
		case <-h.Done:
			return
		case <-h.Ticker.C:
			if err := h.FigureCPU(); err != nil {
				libstar.Warn("HyperVisor.LoopForever %s", err)
			}
		}
	}
}

func (h *HyperVisor) GetCPU() (uint, string, uint64) {
	if err := h.Open(); err != nil {
		return 0, "", 1000
	}
	return h.nodeCPU()
}

// HostArchitecture reads the configured libvirt host, even when it is remote.
// virsh nodeinfo opens its own connection, so no separate uri probe is needed.
func HostArchitecture() (host, arch string) {
	_, arch, _ = hyper.nodeCPU()
	return hyper.Host, arch
}

func (h *HyperVisor) nodeCPU() (uint, string, uint64) {
	out, err := virsh.Run(h.Url, "nodeinfo")
	if err != nil {
		return 0, "", 1000
	}
	kv := virsh.ParseKV(out)
	cpus := uint(parseUint(kv["cpu(s)"]))
	model := kv["cpu model"]
	h.Lock.RLock()
	util := h.IdleUtil
	h.Lock.RUnlock()
	return cpus, model, util
}

func readMemInfo() (total, free, cached uint64) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0, 0
	}
	defer f.Close()
	parseMemInfoVal := func(line string) uint64 {
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			return 0
		}
		return parseUint(parts[1])
	}
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if strings.HasPrefix(line, "MemTotal:") {
			total = parseMemInfoVal(line) * 1024
		} else if strings.HasPrefix(line, "MemAvailable:") && free == 0 {
			free = parseMemInfoVal(line) * 1024
		} else if strings.HasPrefix(line, "Cached:") {
			cached = parseMemInfoVal(line) * 1024
		}
	}
	if free == 0 {
		free = cached
	}
	return total, free, cached
}

func readMemByVirsh(url string) (total, free, cached uint64) {
	var out string
	var err error
	// Preferred source: query memory stats from libvirt.
	// `nodememstats` is the canonical virsh command; keep
	// `node-memory-stats` as compatibility fallback.
	out, err = virsh.Run(url, "nodememstats")
	if err != nil {
		out, err = virsh.Run(url, "node-memory-stats")
	}
	if err == nil {
		kv := virsh.ParseKV(out)
		// virsh reports these values in KiB.
		total = parseUint(kv["total"]) * 1024
		free = parseUint(kv["free"]) * 1024
		cached = parseUint(kv["cached"]) * 1024
		if cached == 0 {
			cached = parseUint(kv["buffers"]) * 1024
		}
		if free == 0 {
			// Some hosts expose "available" instead of "free".
			free = parseUint(kv["available"]) * 1024
		}
	}

	// Secondary fallback: nodeinfo for total.
	out, err = virsh.Run(url, "nodeinfo")
	if err == nil && total == 0 {
		kv := virsh.ParseKV(out)
		// "Memory size" is in KiB.
		total = parseUint(kv["memory size"]) * 1024
	}

	// Secondary fallback for free memory when node-memory-stats is unavailable.
	out, err = virsh.Run(url, "freecell", "--all")
	if err == nil && free == 0 {
		lines := strings.Split(out, "\n")
		for _, line := range lines {
			line = strings.TrimSpace(line)
			lower := strings.ToLower(line)
			if strings.HasPrefix(lower, "free") {
				// "Free:  123456 KiB"
				free = parseUint(line) * 1024
				break
			}
		}
		if free == 0 {
			// Fallback for outputs where only "Total" appears.
			for _, line := range lines {
				line = strings.TrimSpace(line)
				if strings.HasPrefix(strings.ToLower(line), "total") {
					free = parseUint(line) * 1024
					break
				}
			}
		}
	}

	if total == 0 && free > 0 {
		total = free
	}
	return total, free, cached
}

func (h *HyperVisor) GetMem() (t uint64, f uint64, c uint64) {
	if err := h.Open(); err != nil {
		return 0, 0, 0
	}
	t, f, c = readMemByVirsh(h.Url)
	if t == 0 {
		// Final fallback for environments where virsh mem stats are unavailable.
		return readMemInfo()
	}
	return t, f, c
}

func (h *HyperVisor) GetRootfs() string {
	if err := h.Open(); err != nil {
		return ""
	}
	return ""
}

func (h *HyperVisor) ListAllDomains() ([]Domain, error) {
	if err := h.Open(); err != nil {
		return nil, err
	}
	out, err := virsh.Run(h.Url, "list", "--all", "--name")
	if err != nil {
		return nil, err
	}
	lines := virsh.Lines(out)
	domains := make([]Domain, 0, len(lines))
	for _, name := range lines {
		uuidOut, err := virsh.Run(h.Url, "domuuid", name)
		uuid := ""
		if err == nil {
			uuid = strings.TrimSpace(uuidOut)
		}
		domains = append(domains, Domain{Name: name, UUID: uuid, hyper: h})
	}
	return domains, nil
}

func (h *HyperVisor) LookupDomainByUUIDString(id string) (*Domain, error) {
	if err := h.Open(); err != nil {
		return nil, err
	}
	nameOut, err := virsh.Run(h.Url, "domname", id)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(nameOut)
	uuidOut, _ := virsh.Run(h.Url, "domuuid", name)
	return &Domain{Name: name, UUID: strings.TrimSpace(uuidOut), hyper: h}, nil
}

func (h *HyperVisor) LookupDomainByUUIDName(id string) (*Domain, error) {
	if dom, err := h.LookupDomainByUUIDString(id); err == nil {
		return dom, nil
	}
	return h.LookupDomainByName(id)
}

func (h *HyperVisor) LookupDomainByName(id string) (*Domain, error) {
	if err := h.Open(); err != nil {
		return nil, err
	}
	uuidOut, err := virsh.Run(h.Url, "domuuid", id)
	if err != nil {
		return nil, err
	}
	return &Domain{Name: id, UUID: strings.TrimSpace(uuidOut), hyper: h}, nil
}

func (h *HyperVisor) DomainDefineXML(xmlConfig string) (*Domain, error) {
	if err := h.Open(); err != nil {
		return nil, err
	}
	path, cleanup, err := virsh.TempXML("domain-define", xmlConfig)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	if _, err := virsh.Run(h.Url, "define", path); err != nil {
		return nil, err
	}
	xmlObj := &DomainXML{}
	_ = libstar.XML.Decode(xmlObj, xmlConfig)
	if xmlObj.Name == "" {
		return nil, libstar.NewErr("domain name missing in xml")
	}
	return h.LookupDomainByName(xmlObj.Name)
}

func (h *HyperVisor) Close() {
	if h.ConnedTime <= 0 {
		return
	}
	for _, listen := range h.Listener {
		if listen.Closed != nil {
			_ = listen.Closed(h)
		}
	}
	h.ConnedTime = 0
}

var hyper = HyperVisor{
	Listener: make([]HyperListener, 0, 32),
	Ticker:   time.NewTicker(2 * time.Second),
	Done:     make(chan bool),
	IdleUtil: 1000,
	DomUtil:  make(map[string]uint64, 32),
}

func GetHyper() (*HyperVisor, error) {
	return &hyper, hyper.Open()
}

func SetHyper(name string) (*HyperVisor, error) {
	if name == hyper.Url {
		return &hyper, nil
	}
	hyper.Close()
	hyper.SetUrl(name)
	return &hyper, hyper.Open()
}

func LookupDomainByUUIDString(uuid string) (*Domain, error) {
	h, err := GetHyper()
	if err != nil {
		return nil, err
	}
	return h.LookupDomainByUUIDString(uuid)
}

func LookupDomainByUUIDName(uuid string) (*Domain, error) {
	h, err := GetHyper()
	if err != nil {
		return nil, err
	}
	return h.LookupDomainByUUIDName(uuid)
}

func AddHyperListener(listen HyperListener) {
	hyper.AddListener(listen)
}

// StartSampler starts the CPU-usage sampler. Only a node process (the
// dashboard that owns a hypervisor) starts it; the standalone PolarStar
// manager imports compute for node federation helpers but has no local
// libvirt, so starting the sampler there only produced virsh warnings.
func StartSampler() {
	samplerOnce.Do(func() {
		go hyper.LoopForever()
	})
}

var samplerOnce sync.Once

func init() {
	hyper.SetUrl("qemu:///system")
}
