package main

import (
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/danieldin95/lightstar/pkg/autostart"
	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/evidence"
	"github.com/danieldin95/lightstar/pkg/http"
	"github.com/danieldin95/lightstar/pkg/http/api"
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/metrics"
	"github.com/danieldin95/lightstar/pkg/network"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/storage"
	"github.com/danieldin95/lightstar/pkg/task"
)

type StarConfig struct {
	StaticDir       string        `json:"dir.static"`
	CrtDir          string        `json:"dir.crt"`
	ConfDir         string        `json:"-"`
	BundleDir       string        `json:"bundle.dir"`
	Hyper           string        `json:"hyper"`
	Verbose         int           `json:"log.level"`
	LogFile         string        `json:"log.file"`
	Listen          string        `json:"listen"`
	Console         string        `json:"console"`
	PublicHost      string        `json:"publicHost"`
	ClusterCA       string        `json:"cluster.ca"`
	ClusterInsecure bool          `json:"cluster.insecure"`
	ClusterProbe    time.Duration `json:"cluster.probe"`
	ClusterListen   string        `json:"cluster.listen"`
	// Janitor is the sweep interval for expired guests; zero disables it.
	Janitor time.Duration `json:"janitor"`
}

var cfg = StarConfig{
	StaticDir:     "static",
	CrtDir:        "cert",
	ConfDir:       "/etc/lightstar",
	Listen:        "0.0.0.0:10010",
	Hyper:         "qemu:///system",
	LogFile:       "-",
	Verbose:       2,
	ClusterProbe:  30 * time.Second,
	ClusterListen: "0.0.0.0:10011",
	Janitor:       30 * time.Second,
}

func pprof(file string) {
	if _, err := os.Stat(file); os.IsNotExist(err) {
		return
	}
	addr := ""
	if err := libstar.JSON.UnmarshalLoad(&addr, file); err != nil {
		libstar.Warn("pprof.JSON.UnmarshalLoad %v", err)
	}
	p := &libstar.PProf{
		Listen: addr,
	}
	p.Start()
}

func env(key, def string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return ""
}

func main() {
	fmt.Printf("%s %s %s\n", libstar.Version, libstar.Date, libstar.Commit)
	flag.StringVar(&cfg.Listen, "listen", cfg.Listen, "the address http listen.")
	flag.IntVar(&cfg.Verbose, "log:level", cfg.Verbose, "logger level")
	flag.StringVar(&cfg.Hyper, "hyper", cfg.Hyper, "hypervisor connecting to.")
	flag.StringVar(&cfg.CrtDir, "crt:dir", cfg.CrtDir, "the directory X509 certificate file on.")
	flag.StringVar(&cfg.StaticDir, "static:dir", cfg.StaticDir, "the directory to serve files from.")
	flag.StringVar(&cfg.ConfDir, "conf", cfg.ConfDir, "the directory configuration on")
	flag.StringVar(&cfg.Console, "console:host", cfg.Console, "the address the console proxy dials, default to the hypervisor address.")
	flag.StringVar(&cfg.PublicHost, "public:host", env("LIGHTSTAR_PUBLIC_HOST", ""), "external host name returned for SSH and port mappings.")
	flag.StringVar(&cfg.BundleDir, "bundle:dir", env("LIGHTSTAR_BUNDLE_DIR", ""), "directory for diagnostic bundles, default to <conf>/bundles.")
	flag.StringVar(&cfg.ClusterCA, "cluster:ca", env("LIGHTSTAR_CLUSTER_CA", ""), "CA file used to verify remote node certificates.")
	flag.BoolVar(&cfg.ClusterInsecure, "cluster:insecure", false, "skip TLS verification for remote nodes (lab only).")
	flag.DurationVar(&cfg.ClusterProbe, "cluster:probe", cfg.ClusterProbe, "interval between node probes.")
	flag.StringVar(&cfg.ClusterListen, "cluster:listen", env("LIGHTSTAR_CLUSTER_LISTEN", cfg.ClusterListen), "the address the PolarStar dashboard listens on, empty disables it.")
	flag.DurationVar(&cfg.Janitor, "janitor", cfg.Janitor, "interval between expiry sweeps for guests with a TTL; 0 disables the janitor.")
	flag.Parse()

	libstar.PreNotify()
	// Check and Start pprof.
	pprof(cfg.ConfDir + "/pprof.json")
	if cfg.LogFile == "-" {
		cfg.LogFile = ""
	}
	libstar.Init(cfg.LogFile, cfg.Verbose)
	metrics.Start()
	// Initialize storage
	if err := service.SERVICE.Load(cfg.ConfDir); err != nil {
		libstar.Error("load credentials: %v", err)
		os.Exit(1)
	}
	go service.SERVICE.Loop()
	task.Init(cfg.ConfDir+"/tasks.json", 1000)
	bundleDir := cfg.BundleDir
	if bundleDir == "" {
		bundleDir = cfg.ConfDir + "/bundles"
	}
	if err := evidence.Init(bundleDir); err != nil {
		libstar.Warn("initialize bundle store %s: %v", bundleDir, err)
	}
	// Initialize hyper
	_, _ = compute.SetHyper(cfg.Hyper)
	compute.StartSampler()
	_, _ = storage.SetHyper(cfg.Hyper)
	if err := storage.InitializeDirectories(cfg.ConfDir); err != nil {
		libstar.Error("initialize directory datastores: %v", err)
	}
	if err := schema.AUTOSTART.Load(cfg.ConfDir); err != nil {
		libstar.Error("autostart: load registry: %v", err)
		os.Exit(1)
	}
	if err := network.HOST.Load(cfg.ConfDir); err != nil {
		libstar.Error("autostart: load host state: %v", err)
		os.Exit(1)
	}
	_, _ = network.SetHyper(cfg.Hyper)
	// Reclaim guests whose TTL passed; a zero interval keeps it off.
	api.StartInstanceJanitor(cfg.Janitor)
	api.SetClusterTLS(cfg.ClusterCA, cfg.ClusterInsecure)
	api.SetClusterProbeInterval(cfg.ClusterProbe)
	// Configure cert and auth.
	if cfg.Console != "" {
		http.SetConsoleHost(cfg.Console)
	}
	if cfg.PublicHost != "" {
		http.SetPublicHost(cfg.PublicHost)
	}
	authFile := cfg.ConfDir + "/auth.json"
	h := http.NewServer(cfg.Listen, cfg.StaticDir, authFile)
	if _, err := os.Stat(cfg.CrtDir); !os.IsNotExist(err) {
		h.SetCert(cfg.CrtDir+"/key", cfg.CrtDir+"/crt")
	}
	// Start
	go h.Start()
	if cfg.ClusterListen != "" {
		clusterServer := http.NewClusterServer(cfg.ClusterListen, cfg.StaticDir, authFile)
		if _, err := os.Stat(cfg.CrtDir); !os.IsNotExist(err) {
			clusterServer.SetCert(cfg.CrtDir+"/key", cfg.CrtDir+"/crt")
		}
		go clusterServer.Start()
	}
	go api.StartClusterProbe()
	go autostart.Run(cfg.ConfDir)
	libstar.SdNotify()

	libstar.Wait()
}
