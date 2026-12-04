package autostart

import (
	"os"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/network"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/storage"
)

// Run restores host networking and then starts the resources registered in
// autostart.json: datastores first, then networks, then guests. It blocks
// until the hypervisor socket is reachable, so a container that starts before
// libvirtd is fine.
func Run(confDir string) {
	if err := waitHyper(3 * time.Minute); err != nil {
		libstar.Error("autostart: hypervisor not ready: %v", err)
		return
	}
	bootID := readBootID()
	seeded := !schema.AUTOSTART.Exists()
	if err := seed(); err != nil {
		libstar.Error("autostart: seed from libvirt: %v", err)
		return
	}
	// From this point on LightStar owns autostart; make sure libvirtd cannot
	// start datastores, networks or guests behind our back on the next boot.
	disableHyperAutostart()

	if err := network.HOST.Load(confDir); err != nil {
		libstar.Warn("autostart: load host state: %v", err)
	}
	// SeedSRIOV is a no-op once host.json has counts; running it every start
	// also covers a first start where a bridge was created before seeding.
	if err := network.HOST.SeedSRIOV(); err != nil {
		libstar.Warn("autostart: seed sriov: %v", err)
	}
	network.HOST.Apply()

	// Autostart is a boot concept. On a container restart within the same host
	// boot the resources are left alone, otherwise a guest that was stopped on
	// purpose would be started again. A freshly seeded registry is recorded for
	// the current boot but not started either; the next host boot starts it.
	if shouldStart(seeded, schema.AUTOSTART.BootIDValue(), bootID) {
		libstar.Info("autostart: host boot changed, starting resources")
		startDatastores()
		startNetworks()
		startGuests()
	} else {
		libstar.Info("autostart: boot %s already applied, not starting resources", bootID)
	}
	if err := schema.AUTOSTART.SetBootID(bootID); err != nil {
		libstar.Warn("autostart: save boot id: %v", err)
	}
}

// shouldStart decides whether the autostart sequence runs. It only runs on the
// first start of a new host boot: a container restart within the same boot
// must not start guests that were stopped on purpose, and a freshly seeded
// registry is applied on the next boot.
func shouldStart(seeded bool, savedBootID, currentBootID string) bool {
	if currentBootID == "" || seeded || savedBootID == "" {
		return false
	}
	return savedBootID != currentBootID
}

func readBootID() string {
	data, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func waitHyper(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		if _, err := compute.GetHyper(); err == nil {
			return nil
		} else if time.Now().After(deadline) {
			return err
		}
		time.Sleep(2 * time.Second)
	}
}

// seed imports the legacy libvirt autostart flags once, on the first start
// after an upgrade, and stores them in the LightStar registry.
func seed() error {
	if schema.AUTOSTART.Exists() {
		return nil
	}
	hyper, err := compute.GetHyper()
	if err != nil {
		return err
	}
	domains, err := hyper.ListAllDomains()
	if err != nil {
		return err
	}
	for i := range domains {
		if auto, _ := domains[i].IsAutostart(); auto {
			if err := schema.AUTOSTART.Add(schema.AutostartGuest, domains[i].Name); err != nil {
				return err
			}
		}
	}

	nethyper, err := network.GetHyper()
	if err != nil {
		return err
	}
	networks, err := nethyper.ListAllNetworks()
	if err != nil {
		return err
	}
	for i := range networks {
		if auto, _ := networks[i].HyperAutostart(); auto {
			if err := schema.AUTOSTART.Add(schema.AutostartNetwork, networks[i].Name); err != nil {
				return err
			}
		}
	}

	pools, err := storage.ListPools()
	if err != nil {
		return err
	}
	for i := range pools {
		if pools[i].IsDirectory() {
			// Directory datastores already store autostart in datastores.json.
			continue
		}
		if auto, _ := pools[i].IsAutostart(); auto {
			if err := schema.AUTOSTART.Add(schema.AutostartDatastore, pools[i].Name); err != nil {
				return err
			}
		}
	}
	return schema.AUTOSTART.Save()
}

func disableHyperAutostart() {
	if domains, err := compute.ListDomains(); err == nil {
		for i := range domains {
			if err := domains[i].SetAutostart(false); err != nil {
				libstar.Debug("autostart: disable domain %s: %v", domains[i].Name, err)
			}
		}
	}
	if hyper, err := network.GetHyper(); err == nil {
		if networks, err := hyper.ListAllNetworks(); err == nil {
			for i := range networks {
				if err := networks[i].DisableHyperAutostart(); err != nil {
					libstar.Debug("autostart: disable network %s: %v", networks[i].Name, err)
				}
			}
		}
	}
	if pools, err := storage.ListPools(); err == nil {
		for i := range pools {
			if err := pools[i].DisableHyperAutostart(); err != nil {
				libstar.Debug("autostart: disable pool %s: %v", pools[i].Name, err)
			}
		}
	}
}

func startDatastores() {
	pools, err := storage.ListPools()
	if err != nil {
		libstar.Warn("autostart: list datastores: %v", err)
		return
	}
	for i := range pools {
		pol := &pools[i]
		auto := false
		if pol.IsDirectory() {
			auto, _ = pol.IsAutostart()
		} else {
			auto = schema.AUTOSTART.Has(schema.AutostartDatastore, pol.Name)
		}
		if !auto {
			continue
		}
		if active, err := pol.IsActive(); err == nil && active {
			continue
		}
		if err := pol.Start(); err != nil {
			libstar.Warn("autostart: start datastore %s: %v", pol.Name, err)
			continue
		}
		libstar.Info("autostart: started datastore %s", pol.Name)
	}
}

func startNetworks() {
	hyper, err := network.GetHyper()
	if err != nil {
		libstar.Warn("autostart: network hypervisor: %v", err)
		return
	}
	for _, name := range schema.AUTOSTART.List(schema.AutostartNetwork) {
		obj, err := hyper.LookupNetwork(name)
		if err != nil {
			libstar.Warn("autostart: lookup network %s: %v", name, err)
			continue
		}
		if active, err := obj.IsActive(); err == nil && active {
			continue
		}
		if err := obj.Create(); err != nil {
			libstar.Warn("autostart: start network %s: %v", name, err)
			continue
		}
		libstar.Info("autostart: started network %s", name)
	}
}

func startGuests() {
	hyper, err := compute.GetHyper()
	if err != nil {
		libstar.Warn("autostart: guest hypervisor: %v", err)
		return
	}
	for _, name := range schema.AUTOSTART.List(schema.AutostartGuest) {
		dom, err := hyper.LookupDomainByName(name)
		if err != nil {
			libstar.Warn("autostart: lookup guest %s: %v", name, err)
			continue
		}
		if active, err := dom.IsActive(); err == nil && active {
			continue
		}
		if err := dom.Create(); err != nil {
			libstar.Warn("autostart: start guest %s: %v", name, err)
			continue
		}
		libstar.Info("autostart: started guest %s", name)
	}
}
