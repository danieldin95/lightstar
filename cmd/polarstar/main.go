// Command polarstar is the standalone cluster management plane. It serves only
// the manager API and its own dashboard on port 10011; it does not touch
// libvirt, storage, networking or the node data stores.
package main

import (
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/danieldin95/lightstar/pkg/http"
	"github.com/danieldin95/lightstar/pkg/http/api"
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/danieldin95/lightstar/pkg/task"
)

func env(key, def string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return def
}

func main() {
	fmt.Printf("%s %s %s\n", libstar.Version, libstar.Date, libstar.Commit)

	listen := flag.String("listen", env("LIGHTSTAR_LISTEN", "0.0.0.0:10011"), "the address the PolarStar dashboard listens on.")
	conf := flag.String("conf", env("LIGHTSTAR_CONF", "/etc/polarstar"), "the directory configuration on")
	staticDir := flag.String("static:dir", env("LIGHTSTAR_STATIC", "/var/lightstar/static"), "the directory to serve files from.")
	crtDir := flag.String("crt:dir", env("LIGHTSTAR_CRT", "/var/lightstar/cert"), "the directory X509 certificate file on.")
	level := flag.Int("log:level", 2, "logger level")
	clusterCA := flag.String("cluster:ca", env("LIGHTSTAR_CLUSTER_CA", ""), "CA file used to verify node certificates.")
	clusterInsecure := flag.Bool("cluster:insecure", false, "skip TLS verification for remote nodes (lab only).")
	clusterProbe := flag.Duration("cluster:probe", 30*time.Second, "interval between node probes.")
	janitorInterval := flag.Duration("janitor", 30*time.Second, "interval between expiry sweeps for managed environments; 0 disables the janitor.")
	flag.Parse()

	libstar.Init("", *level)
	if err := service.SERVICE.Load(*conf); err != nil {
		libstar.Error("load configuration: %v", err)
		os.Exit(1)
	}
	// Cluster task records (ct-) survive a manager restart so the UI can show
	// interrupted operations instead of losing them.
	task.Init(*conf+"/tasks.json", 1000)
	// A standalone PolarStar has no local hypervisor: only registered remote
	// nodes are aggregated.
	api.SetLocalNodeEnabled(false)
	api.SetClusterTLS(*clusterCA, *clusterInsecure)
	api.SetClusterProbeInterval(*clusterProbe)

	server := http.NewClusterServer(*listen, *staticDir, *conf+"/auth.json")
	if _, err := os.Stat(*crtDir); err == nil {
		server.SetCert(*crtDir+"/key", *crtDir+"/crt")
	}
	// Reclaim managed environments whose TTL passed; a zero interval keeps it
	// off. The manager owns the environment lifetime, the node owns the guest.
	api.StartClusterJanitor(*janitorInterval)
	go api.StartClusterProbe()
	go server.Start()
	libstar.SdNotify()
	libstar.Wait()
}
