package network

import "sort"

type Bridge struct {
	Network string   `json:"network"`
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Node    bool     `json:"node"`
	STP     bool     `json:"stp"`
	Members []string `json:"members"`
}

type BridgeMgr struct{}

func (br *BridgeMgr) List() []Bridge {
	bridges := make([]Bridge, 0, 32)
	links, _ := nodeLinks()
	for name, link := range links {
		if link.LinkInfo.Kind == "bridge" {
			bridges = append(bridges, localBridge(name, links))
		}
	}
	hyper, err := GetHyper()
	if err == nil {
		nets, _ := hyper.ListAllNetworks()
		for _, net := range nets {
			if active, _ := net.IsActive(); !active {
				continue
			}
			desc := NewNetworkXMLFromNet(&net)
			if desc == nil || desc.Bridge.Name == "" {
				continue
			}
			typ := "bridge"
			if desc.VirtualPort != nil {
				typ = desc.VirtualPort.Type
			}
			if typ == "bridge" && links[desc.Bridge.Name].LinkInfo.Kind == "bridge" {
				for i := range bridges {
					if bridges[i].Name == desc.Bridge.Name && bridges[i].Network == "" {
						bridges[i].Network = desc.Name
						break
					}
				}
				continue
			}
			bridges = append(bridges, Bridge{Name: desc.Bridge.Name, Network: desc.Name, Type: typ})
		}
	}
	sort.Slice(bridges, func(i, j int) bool { return bridges[i].Name < bridges[j].Name })
	return bridges
}

func (br *BridgeMgr) Get(name string) (Bridge, error) {
	for _, bridge := range br.List() {
		if bridge.Name == name || bridge.Network == name {
			return bridge, nil
		}
	}
	return Bridge{}, nil
}

var BRIDGE BridgeMgr
