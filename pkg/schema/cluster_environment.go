package schema

// ClusterEnvironmentMember is one virtual machine of a cluster environment.
// A member is materialised as its own single-VM environment on the node, named
// <environment>-<member> (or just <environment> for the legacy single member).
type ClusterEnvironmentMember struct {
	Name         string               `json:"name"`
	IP           string               `json:"ip,omitempty"`
	Networks     []string             `json:"networks,omitempty"`
	Node         string               `json:"node,omitempty"`
	Template     string               `json:"template,omitempty"`
	Image        string               `json:"image,omitempty"`
	Clone        string               `json:"clone,omitempty"`
	Resources    EnvironmentResources `json:"resources,omitempty"`
	Instance     string               `json:"instance,omitempty"`
	InstanceName string               `json:"instanceName,omitempty"`
	Owner        string               `json:"owner,omitempty"`
	State        string               `json:"state,omitempty"`
	Error        string               `json:"error,omitempty"`
}

// ClusterEnvironmentRecord is the manager-owned record of one cluster
// environment. The node remains the source of truth for the guest; this record
// is the cluster metadata (owner, state, task and member placement).
type ClusterEnvironmentRecord struct {
	Name          string                     `json:"name"`
	Owner         string                     `json:"owner"`
	State         string                     `json:"state"`
	TaskID        string                     `json:"taskId,omitempty"`
	Error         string                     `json:"error,omitempty"`
	Spec          Environment                `json:"spec"`
	Members       []ClusterEnvironmentMember `json:"members,omitempty"`
	Networks      []EnvironmentNetwork       `json:"networks,omitempty"`
	SharedNetwork string                     `json:"sharedNetwork,omitempty"`
	CreatedAt     string                     `json:"createdAt,omitempty"`
	UpdatedAt     string                     `json:"updatedAt,omitempty"`
	// ExpiresAt is the manager-owned lifetime of the whole environment. The
	// node's environment record does not carry it, so only one janitor
	// reclaims a cluster environment.
	ExpiresAt string `json:"expiresAt,omitempty"`
}

// ClusterEnvironmentCreate is the environment create request. Flat fields are
// accepted for compatibility with the single-VM environment API; Members joins
// several single-VM environments into one cluster environment.
type ClusterEnvironmentCreate struct {
	Links     []interface{}              `json:"links,omitempty"`
	Name      string                     `json:"name"`
	Node      string                     `json:"node,omitempty"`
	Template  string                     `json:"template,omitempty"`
	Image     string                     `json:"image,omitempty"`
	Clone     string                     `json:"clone,omitempty"`
	Project   EnvironmentProject         `json:"project"`
	SSHKeys   []string                   `json:"sshKeys,omitempty"`
	Resources EnvironmentResources       `json:"resources,omitempty"`
	Members   []ClusterEnvironmentMember `json:"members,omitempty"`
	Networks  []EnvironmentNetwork       `json:"networks,omitempty"`
	// TTL ("2h") or an absolute ExpiresAt bounds the environment; setting both
	// is rejected. The janitor reclaims the whole environment when it passes.
	TTL       string `json:"ttl,omitempty"`
	ExpiresAt string `json:"expiresAt,omitempty"`
}
