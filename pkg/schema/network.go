package schema

type Range struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

type Network struct {
	UUID    string   `json:"uuid"`
	Name    string   `json:"name"`
	Owner   string   `json:"owner,omitempty"`
	Public  bool     `json:"public,omitempty"`
	Bridge  string   `json:"bridge"`
	State   string   `json:"state"`
	Auto    bool     `json:"autostart"`
	Address string   `json:"address"`
	Netmask string   `json:"netmask,omitempty"`
	Prefix  string   `json:"prefix,omitempty"`
	Range   []Range  `json:"range"`
	DNS     []string `json:"dns,omitempty"`    // upstream DNS servers, dnsmasq forwarders
	Domain  string   `json:"domain,omitempty"` // local DNS domain for guest names
	Mode    string   `json:"mode"`             // nat, router.
	Type    string   `json:"type,omitempty"`   // linux bridge or openvswitch
}

type ListNetwork struct {
	List
	Items []Network `json:"items"`
}
