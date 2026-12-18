package schema

// Template is an immutable-ish recipe for creating guests: which image to
// clone from plus the defaults for CPU, memory and the initial user.
type Template struct {
	Name        string      `json:"name"`
	Owner       string      `json:"owner,omitempty"`
	Public      bool        `json:"public,omitempty"`
	Version     string      `json:"version"`        // e.g. v1
	Image       string      `json:"image"`          // image name
	Arch        string      `json:"arch,omitempty"` // derived from the image
	OsFamily    string      `json:"osFamily"`       // linux | windows | ubuntu | ...
	DefaultUser string      `json:"defaultUser"`    // initial login user
	DefaultCpu  uint        `json:"defaultCpu"`
	DefaultMem  uint        `json:"defaultMem"` // MiB
	MinDisk     string      `json:"minDisk,omitempty"`
	Interfaces  []Interface `json:"interfaces,omitempty"` // default guest NICs
	Protected   bool        `json:"protected"`
	CreatedAt   string      `json:"createdAt"`
}

// ListTemplate is the API list envelope for templates.
type ListTemplate struct {
	Items []Template `json:"items"`
	Total int        `json:"total"`
}
