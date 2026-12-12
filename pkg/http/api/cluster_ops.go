package api

import (
	"errors"
	"fmt"
	"sort"

	"github.com/danieldin95/lightstar/pkg/compute"
	"github.com/danieldin95/lightstar/pkg/libstar"
	"github.com/danieldin95/lightstar/pkg/network"
	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/storage"
)

// errUnsupportedAction marks an action outside the exposed operation set. The
// HTTP layer maps it to 400 while libvirt failures stay 500.
var errUnsupportedAction = errors.New("unsupported action")

// guestActionAllowed reports whether the cluster surface may execute action.
// The set mirrors the node dashboard's guest power actions.
func guestActionAllowed(action string) bool {
	switch action {
	case "start", "shutdown", "reset", "suspend", "resume", "destroy", "undefine":
		return true
	}
	return false
}

// applyInstanceAction is the shared implementation of the guest power actions
// used by both the node API and the cluster federation surface.
func applyInstanceAction(dom *compute.Domain, action string) error {
	switch action {
	case "start":
		if err := dom.Create(); err != nil {
			return err
		}
		if err := schema.AUTOSTART.Add(schema.AutostartGuest, dom.Name); err != nil {
			libstar.Warn("Instance.Execute: start autostart %s", err)
		}
		if err := dom.SetAutostart(false); err != nil {
			libstar.Warn("Instance.Execute: start %s", err)
		}
	case "shutdown":
		if err := dom.ShutdownFlags(compute.DomainShutdownAcpi); err != nil {
			return err
		}
		if err := schema.AUTOSTART.Remove(schema.AutostartGuest, dom.Name); err != nil {
			libstar.Warn("Instance.Execute: shutdown autostart %s", err)
		}
		if err := dom.SetAutostart(false); err != nil {
			libstar.Warn("Instance.Execute: shutdown %s", err)
		}
	case "suspend":
		if err := dom.Suspend(); err != nil {
			return err
		}
	case "reset":
		if err := dom.Reset(0); err != nil {
			return err
		}
	case "destroy":
		if err := dom.DestroyFlags(compute.DomainDestroyGraceful); err != nil {
			return err
		}
	case "resume":
		if err := dom.Resume(); err != nil {
			return err
		}
	case "undefine":
		if err := dom.Undefine(); err != nil {
			return err
		}
		if err := schema.AUTOSTART.Remove(schema.AutostartGuest, dom.Name); err != nil {
			libstar.Warn("Instance.Execute: undefine autostart %s", err)
		}
	default:
		return fmt.Errorf("%w %q", errUnsupportedAction, action)
	}
	return nil
}

// localInstanceAction runs a guest action against this node's hypervisor.
func localInstanceAction(id, action string) error {
	dom, err := lookupGuest(id)
	if err != nil {
		return err
	}
	defer dom.Free()
	return applyInstanceAction(dom, action)
}

// localInstanceGet returns one guest of this node.
func localInstanceGet(id string) (schema.Instance, error) {
	dom, err := lookupGuest(id)
	if err != nil {
		return schema.Instance{}, err
	}
	defer dom.Free()
	return compute.NewInstance(*dom), nil
}

// localInstanceDelete removes an inactive guest and its owned disks.
func localInstanceDelete(id string) (int, error) {
	dom, err := lookupGuest(id)
	if err != nil {
		return 404, err
	}
	defer dom.Free()
	return deleteInstance(dom)
}

// localNetworkList returns the virtual networks of this node.
func localNetworkList() (schema.ListNetwork, error) {
	list := schema.ListNetwork{Items: make([]schema.Network, 0, 16)}
	objs, err := network.ListNetworks()
	if err != nil {
		return list, err
	}
	for _, obj := range objs {
		item := network.NewNetwork(obj)
		list.Items = append(list.Items, item)
		_ = obj.Free()
	}
	sort.SliceStable(list.Items, func(i, j int) bool { return list.Items[i].Name < list.Items[j].Name })
	list.Metadata.Size = len(list.Items)
	list.Metadata.Total = len(list.Items)
	return list, nil
}

// applyNetworkAction is shared by the node and cluster network surfaces.
func applyNetworkAction(net *network.Network, action string) error {
	switch action {
	case "start":
		return net.Create()
	case "stop", "destroy":
		return net.Destroy()
	case "remove":
		if err := net.Destroy(); err != nil {
			libstar.Warn("Network.execute: destroy %s", err)
		}
		if err := net.Undefine(); err != nil {
			return err
		}
		if err := schema.AUTOSTART.Remove(schema.AutostartNetwork, net.Name); err != nil {
			libstar.Warn("Network.execute: remove autostart %s", err)
		}
		return nil
	}
	return fmt.Errorf("%w %q", errUnsupportedAction, action)
}

// localNetworkAction runs a network action against this node.
func localNetworkAction(name, action string) error {
	hyper, err := network.GetHyper()
	if err != nil {
		return err
	}
	net, err := hyper.LookupNetwork(name)
	if err != nil {
		return err
	}
	defer net.Free()
	return applyNetworkAction(net, action)
}

// localNetworkDelete removes a virtual network from this node.
func localNetworkDelete(name string) error {
	return localNetworkAction(name, "remove")
}

// localDatastoreList returns the datastores of this node.
func localDatastoreList() (schema.ListDataStore, error) {
	list := schema.ListDataStore{Items: make([]schema.DataStore, 0, 16)}
	pools, err := storage.ListPools()
	if err != nil {
		return list, err
	}
	for _, pool := range pools {
		list.Items = append(list.Items, storage.NewDataStore(pool))
	}
	sort.SliceStable(list.Items, func(i, j int) bool { return list.Items[i].Name < list.Items[j].Name })
	list.Metadata.Size = len(list.Items)
	list.Metadata.Total = len(list.Items)
	return list, nil
}
