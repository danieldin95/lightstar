package autostart

import (
	"errors"
	"fmt"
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
	var pending *progress
	for {
		if err := runAttempt(confDir, &pending); err == nil {
			return
		} else {
			libstar.Warn("autostart: recovery incomplete, retrying in 10s: %v", err)
		}
		time.Sleep(10 * time.Second)
	}
}

func runAttempt(confDir string, pending **progress) error {
	if err := waitHyper(3 * time.Minute); err != nil {
		return err
	}
	bootID := readBootID()
	if bootID == "" {
		return errors.New("host boot ID unavailable")
	}
	seeded := !schema.AUTOSTART.Exists()
	if err := seed(); err != nil {
		return err
	}
	if err := disableHyperAutostart(); err != nil {
		return err
	}
	if err := network.HOST.SeedSRIOV(); err != nil {
		return err
	}
	if !shouldStart(seeded, schema.AUTOSTART.BootIDValue(), bootID) {
		if err := network.HOST.Apply(); err != nil {
			return err
		}
		return schema.AUTOSTART.SetBootID(bootID)
	}
	if *pending == nil {
		var err error
		*pending, err = loadProgress(confDir, bootID)
		if err != nil {
			return fmt.Errorf("load recovery progress: %w", err)
		}
	}
	p := *pending
	return completeBoot(func() error { return schema.AUTOSTART.SetBootID(bootID) },
		network.HOST.Apply,
		func() error { return startDatastores(p) },
		func() error { return startNetworks(p) },
		func() error { return startGuests(p) },
	)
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
	var guests, nets, stores []string
	for i := range domains {
		auto, err := domains[i].IsAutostart()
		if err != nil {
			return err
		}
		if auto {
			guests = append(guests, domains[i].Name)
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
		auto, err := networks[i].HyperAutostart()
		if err != nil {
			return err
		}
		if auto {
			nets = append(nets, networks[i].Name)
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
		auto, err := pools[i].IsAutostart()
		if err != nil {
			return err
		}
		if auto {
			stores = append(stores, pools[i].Name)
		}
	}
	return schema.AUTOSTART.Import(guests, nets, stores)
}

func disableHyperAutostart() error {
	domains, err := compute.ListDomains()
	if err != nil {
		return err
	}
	for i := range domains {
		auto, err := domains[i].IsAutostart()
		if err != nil {
			return err
		}
		if !auto {
			continue
		}
		if err := domains[i].SetAutostart(false); err != nil {
			return err
		}
	}
	hyper, err := network.GetHyper()
	if err != nil {
		return err
	}
	networks, err := hyper.ListAllNetworks()
	if err != nil {
		return err
	}
	for i := range networks {
		auto, err := networks[i].HyperAutostart()
		if err != nil {
			return err
		}
		if !auto {
			continue
		}
		if err := networks[i].DisableHyperAutostart(); err != nil {
			return err
		}
	}
	pools, err := storage.ListPools()
	if err != nil {
		return err
	}
	for i := range pools {
		if pools[i].IsDirectory() {
			continue
		}
		auto, err := pools[i].IsAutostart()
		if err != nil {
			return err
		}
		if !auto {
			continue
		}
		if err := pools[i].DisableHyperAutostart(); err != nil {
			return err
		}
	}
	return nil
}

func startDatastores(p *progress) error {
	pools, err := storage.ListPools()
	if err != nil {
		return err
	}
	var failures []error
	for i := range pools {
		pool := &pools[i]
		auto := schema.AUTOSTART.Has(schema.AutostartDatastore, pool.Name)
		if pool.IsDirectory() {
			auto, err = pool.IsAutostart()
			if err != nil {
				failures = append(failures, err)
				continue
			}
		}
		if !auto {
			continue
		}
		err := p.run(schema.AutostartDatastore, pool.Name, func() error {
			active, err := pool.IsActive()
			if err != nil || active {
				return err
			}
			return pool.Start()
		})
		if err != nil {
			failures = append(failures, fmt.Errorf("datastore %s: %w", pool.Name, err))
		}
	}
	return errors.Join(failures...)
}

func startNetworks(p *progress) error {
	hyper, err := network.GetHyper()
	if err != nil {
		return err
	}
	var failures []error
	for _, name := range schema.AUTOSTART.List(schema.AutostartNetwork) {
		err := p.run(schema.AutostartNetwork, name, func() error {
			obj, err := hyper.LookupNetwork(name)
			if err != nil {
				return err
			}
			active, err := obj.IsActive()
			if err != nil || active {
				return err
			}
			return obj.Create()
		})
		if err != nil {
			failures = append(failures, fmt.Errorf("network %s: %w", name, err))
		}
	}
	return errors.Join(failures...)
}

func startGuests(p *progress) error {
	hyper, err := compute.GetHyper()
	if err != nil {
		return err
	}
	var failures []error
	for _, name := range schema.AUTOSTART.List(schema.AutostartGuest) {
		err := p.run(schema.AutostartGuest, name, func() error {
			dom, err := hyper.LookupDomainByName(name)
			if err != nil {
				return err
			}
			active, err := dom.IsActive()
			if err != nil || active {
				return err
			}
			return dom.Create()
		})
		if err != nil {
			failures = append(failures, fmt.Errorf("guest %s: %w", name, err))
		}
	}
	return errors.Join(failures...)
}
