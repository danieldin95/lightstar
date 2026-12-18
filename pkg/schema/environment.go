package schema

// Secret is an encrypted credential used to bootstrap a project inside a
// guest. Generated deploy keys include an encrypted private key; imported
// login public keys contain no private credential. APIs return public data.
type Secret struct {
	Id          string `json:"id"`
	Name        string `json:"name"`
	Owner       string `json:"owner,omitempty"`
	Public      bool   `json:"public,omitempty"`
	Type        string `json:"type"` // ssh_deploy_key | ssh_public_key
	PublicKey   string `json:"publicKey"`
	Fingerprint string `json:"fingerprint"`
	CreatedAt   string `json:"createdAt"`
}

// ListSecret is the API list envelope for secrets.
type ListSecret struct {
	Items []Secret `json:"items"`
	Total int      `json:"total"`
}

// EnvironmentProject describes the git project cloned into a guest. Auto is an
// optional separate repository holding the .star/auto stage scripts, so the
// automation definition can be versioned independently from the project code.
type EnvironmentProject struct {
	Url        string           `json:"url"`
	Ref        string           `json:"ref,omitempty"`
	Path       string           `json:"path,omitempty"`
	PostCreate string           `json:"postCreate,omitempty"`
	Auth       EnvironmentAuth  `json:"auth,omitempty"`
	Auto       *EnvironmentAuto `json:"auto,omitempty"`
}

// EnvironmentAuto describes the optional automation repository cloned beside
// the project. Dir selects the stage-script directory inside the repository;
// when empty the guest looks for .star/auto first and then the repository root.
type EnvironmentAuto struct {
	Url  string          `json:"url"`
	Ref  string          `json:"ref,omitempty"`
	Path string          `json:"path,omitempty"`
	Dir  string          `json:"dir,omitempty"`
	Auth EnvironmentAuth `json:"auth,omitempty"`
}

// EnvironmentAuth selects the credential used to clone the project or the
// automation repository.
type EnvironmentAuth struct {
	Type      string `json:"type,omitempty"`      // ssh_deploy_key or empty (public)
	SecretRef string `json:"secretRef,omitempty"` // secret name
}

// EnvironmentResources are the guest sizing hints in MiB.
type EnvironmentResources struct {
	Cpu  uint   `json:"cpu,omitempty"`
	Mem  uint   `json:"mem,omitempty"`
	Disk string `json:"disk,omitempty"`
}

// Environment is a guest created from a guest template plus a git project,
// with the user's SSH keys injected for remote access. Template is the single
// source of the image, CPU, memory and initial user; the clone mode is chosen
// per environment (linked unless the request asks for full).
type Environment struct {
	SegmentID string               `json:"segmentId,omitempty"` // node-owned identity for federated cleanup
	Name      string               `json:"name"`
	Template  string               `json:"template,omitempty"`
	Image     string               `json:"image,omitempty"`
	Clone     string               `json:"clone,omitempty"` // linked (default) or full
	Resources EnvironmentResources `json:"resources,omitempty"`
	Project   EnvironmentProject   `json:"project"`
	SSHKeys   []string             `json:"sshKeys,omitempty"`
	// LoginUser is the guest user the bootstrap and postCreate run as. A rerun
	// uses it instead of re-deriving it from a template that may have changed.
	LoginUser    string `json:"loginUser,omitempty"`
	Owner        string `json:"owner,omitempty"`
	Public       bool   `json:"public,omitempty"`
	Instance     string `json:"instance,omitempty"`     // guest UUID
	InstanceName string `json:"instanceName,omitempty"` // guest name
	CreatedAt    string `json:"createdAt,omitempty"`
	// TTL is a creation hint ("2h") resolved into ExpiresAt; only ExpiresAt is
	// persisted. The janitor reclaims the whole environment when it passes.
	TTL       string `json:"ttl,omitempty"`
	ExpiresAt string `json:"expiresAt,omitempty"`
}

// ListEnvironment is the API list envelope for environments.
type ListEnvironment struct {
	Items []Environment `json:"items"`
	Total int           `json:"total"`
}
