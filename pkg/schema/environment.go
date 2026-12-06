package schema

// Secret is an encrypted credential used to bootstrap a project inside a
// guest. Phase 1 supports auto-generated SSH deploy keys only; the private
// key never leaves the server unencrypted and is never returned by the API.
type Secret struct {
	Id          string `json:"id"`
	Name        string `json:"name"`
	Type        string `json:"type"` // ssh_deploy_key
	PublicKey   string `json:"publicKey"`
	Fingerprint string `json:"fingerprint"`
	CreatedAt   string `json:"createdAt"`
}

// ListSecret is the API list envelope for secrets.
type ListSecret struct {
	Items []Secret `json:"items"`
	Total int      `json:"total"`
}

// EnvironmentProject describes the git project cloned into a guest.
type EnvironmentProject struct {
	Url        string          `json:"url"`
	Ref        string          `json:"ref,omitempty"`
	Path       string          `json:"path,omitempty"`
	PostCreate string          `json:"postCreate,omitempty"`
	Auth       EnvironmentAuth `json:"auth,omitempty"`
}

// EnvironmentAuth selects the credential used to clone the project.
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
// source of the image, CPU, memory, clone mode and initial user.
type Environment struct {
	Name         string               `json:"name"`
	Template     string               `json:"template,omitempty"`
	Image        string               `json:"image,omitempty"`
	Resources    EnvironmentResources `json:"resources,omitempty"`
	Project      EnvironmentProject   `json:"project"`
	SSHKeys      []string             `json:"sshKeys,omitempty"`
	Owner        string               `json:"owner,omitempty"`
	Instance     string               `json:"instance,omitempty"`     // guest UUID
	InstanceName string               `json:"instanceName,omitempty"` // guest name
	CreatedAt    string               `json:"createdAt,omitempty"`
}

// ListEnvironment is the API list envelope for environments.
type ListEnvironment struct {
	Items []Environment `json:"items"`
	Total int           `json:"total"`
}
