package schema

// CloudInit describes the per-guest first-boot configuration. LightStar
// renders it into a NoCloud seed and attaches it as a CD-ROM.
type CloudInit struct {
	NetworkConfig []byte `json:"-"` // generated for a manager-owned segment
	// User is the initial login account. Defaults to the template user or
	// "ubuntu".
	User string `json:"user,omitempty"`
	// Hostname defaults to the guest name.
	Hostname string `json:"hostname,omitempty"`
	// SSHKeys are injected as authorized_keys for User.
	SSHKeys []string `json:"sshKeys,omitempty"`
	// UserData is an optional extra cloud-config document; it is merged on
	// top of the generated one (user values win).
	UserData string `json:"userData,omitempty"`
	// SeedIso optionally points at a prebuilt seed ISO instead of generating
	// one. It must be a path inside a datastore, e.g.
	// datastore@01:seed/my-seed.iso.
	SeedIso string `json:"seedIso,omitempty"`
}
