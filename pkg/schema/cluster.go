package schema

import "github.com/danieldin95/lightstar/pkg/task"

// Node states reported by the cluster manager. A node is a complete LightStar
// instance that keeps its own libvirt and JSON state; the manager only reads
// facts and routes single-node operations.
const (
	NodeStateReady       = "ready"
	NodeStateDegraded    = "degraded"
	NodeStateUnreachable = "unreachable"
	NodeStateLegacy      = "legacy"
	NodeStateDisabled    = "disabled"
	NodeStatePending     = "pending"
	NodeStateJoining     = "joining"
	NodeStateDraining    = "draining"
	NodeStateMaintenance = "maintenance"
	NodeStateQuarantined = "quarantined"
	NodeStateRemoved     = "removed"
	NodeStateUnknown     = "unknown"

	// LocalNodeName identifies the node that hosts the manager itself.
	LocalNodeName = "localhost"

	// NodeAuthServiceToken is the default credential: a node-scoped service
	// token sent as a Bearer token.
	NodeAuthServiceToken = "service_token"
	// NodeAuthLegacyBasic is the read-only onboarding of a 2.0.1 node with a
	// node administrator's Basic credentials.
	NodeAuthLegacyBasic = "legacy_basic"
)

// NodeStatus is the manager's probe view of one node. The lifecycle flags are
// persisted in the registry; the probe state is derived and not persisted.
type NodeStatus struct {
	State               string `json:"state"`
	LastSeenAt          string `json:"lastSeenAt,omitempty"`
	ConsecutiveFailures int    `json:"consecutiveFailures,omitempty"`
	Message             string `json:"message,omitempty"`
	Drain               bool   `json:"drain,omitempty"`
	Maintenance         bool   `json:"maintenance,omitempty"`
	Quarantined         bool   `json:"quarantined,omitempty"`
}

// NodeCapacity is the advisory capacity a node advertises to the manager.
type NodeCapacity struct {
	CPU     int    `json:"cpu,omitempty"`
	MemMiB  uint64 `json:"memMiB,omitempty"`
	DiskGiB uint64 `json:"diskGiB,omitempty"`
}

// ClusterNode is a registered remote node. Token is write-only: the registry
// encrypts it at rest and every response blanks it.
type ClusterNode struct {
	Name    string `json:"name"`
	Owner   string `json:"owner,omitempty"`
	Public  bool   `json:"public,omitempty"`
	URL     string `json:"url"`
	NodeID  string `json:"nodeId,omitempty"`
	TokenID string `json:"tokenId,omitempty"`
	// AuthType selects the credential the manager sends: service_token
	// (default, Bearer) or legacy_basic (2.0.1 nodes, read-only).
	AuthType string `json:"authType,omitempty"`
	// Token is write-only for service_token nodes.
	Token string `json:"token,omitempty"`
	// Username and Password are write-only for legacy_basic nodes.
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	// Insecure disables TLS verification for this node only (lab/self-signed).
	Insecure bool              `json:"insecure,omitempty"`
	Legacy   bool              `json:"legacy,omitempty"`
	Role     string            `json:"role,omitempty"`
	Tenant   string            `json:"tenant,omitempty"`
	Labels   map[string]string `json:"labels,omitempty"`

	Capacity NodeCapacity `json:"capacity,omitempty"`
	Reserved NodeCapacity `json:"reserved,omitempty"`

	Disabled     bool               `json:"disabled,omitempty"`
	Status       NodeStatus         `json:"status"`
	Version      Version            `json:"version,omitempty"`
	Capabilities []string           `json:"capabilities,omitempty"`
	Instances    *NodeInstanceStats `json:"instances,omitempty"`
	CreatedAt    string             `json:"createdAt,omitempty"`
	UpdatedAt    string             `json:"updatedAt,omitempty"`
}

// ListNode is the list envelope for GET /api/v1/nodes.
type ListNode struct {
	List
	Items []ClusterNode `json:"items"`
}

// NodeCPU is the CPU summary a node publishes. UtilSampledAt is present when
// UtilPercent comes from a host CPU sample.
type NodeCPU struct {
	Arch          string  `json:"arch,omitempty"`
	Model         string  `json:"model,omitempty"`
	Sockets       int     `json:"sockets"`
	Cores         int     `json:"cores"`
	Threads       int     `json:"threads,omitempty"`
	Load1         float64 `json:"load1"`
	Load5         float64 `json:"load5,omitempty"`
	UtilPercent   float64 `json:"utilPercent"`
	UtilSampledAt string  `json:"utilSampledAt,omitempty"`
}

// NodeMemory is the memory summary in MiB.
type NodeMemory struct {
	TotalMiB     uint64  `json:"totalMiB"`
	FreeMiB      uint64  `json:"freeMiB"`
	AvailableMiB uint64  `json:"availableMiB,omitempty"`
	UsedPercent  float64 `json:"usedPercent,omitempty"`
}

// NodeStorage is one datastore summary.
type NodeStorage struct {
	Name      string `json:"name"`
	Path      string `json:"path,omitempty"`
	TotalGiB  uint64 `json:"totalGiB"`
	FreeGiB   uint64 `json:"freeGiB"`
	PoolState string `json:"poolState,omitempty"`
}

// NodeInstanceStats is the instance counter published in node facts.
type NodeInstanceStats struct {
	Total       int    `json:"total"`
	Running     int    `json:"running"`
	Shutoff     int    `json:"shutoff"`
	Other       int    `json:"other"`
	AllocCpu    int    `json:"allocCpu"`
	AllocMemMiB uint64 `json:"allocMemMiB"`
}

// NodeIdentity is the stable self-description of a node.
type NodeIdentity struct {
	Node         string   `json:"node"`
	NodeID       string   `json:"nodeId"`
	Schema       string   `json:"schema"`
	Version      Version  `json:"version"`
	Capabilities []string `json:"capabilities"`
	BootID       string   `json:"bootId,omitempty"`
	StartedAt    string   `json:"startedAt,omitempty"`
}

// NodeFacts is the read-only capacity and health view a node publishes.
type NodeFacts struct {
	Node         string            `json:"node"`
	NodeID       string            `json:"nodeId,omitempty"`
	Schema       string            `json:"schema"`
	CollectedAt  string            `json:"collectedAt"`
	FetchedAt    string            `json:"fetchedAt,omitempty"` // manager-side fetch time
	AgeMs        int64             `json:"ageMs,omitempty"`     // manager-side cache age
	Transport    string            `json:"transport,omitempty"` // local | http
	Version      Version           `json:"version"`
	Capabilities []string          `json:"capabilities"`
	CPU          NodeCPU           `json:"cpu"`
	Memory       NodeMemory        `json:"memory"`
	Storage      []NodeStorage     `json:"storage,omitempty"`
	Network      *NodeNetwork      `json:"network,omitempty"`
	Instances    NodeInstanceStats `json:"instances"`
	Status       NodeStatus        `json:"status"`
	Labels       map[string]string `json:"labels,omitempty"`
	Catalog      *NodeCatalog      `json:"catalog,omitempty"`
	Secrets      []string          `json:"secrets,omitempty"` // names only
}

// NodeNetwork is the optional network block of node facts.
type NodeNetwork struct {
	Nics    []NodeNic    `json:"nics,omitempty"`
	Bridges []NodeBridge `json:"bridges,omitempty"`
}

type NodeNic struct {
	Name      string `json:"name"`
	MAC       string `json:"mac,omitempty"`
	MTU       int    `json:"mtu,omitempty"`
	LinkUp    bool   `json:"linkUp"`
	Driver    string `json:"driver,omitempty"`
	SpeedMbps int    `json:"speedMbps,omitempty"`
}

type NodeBridge struct {
	Name    string `json:"name"`
	Network string `json:"network,omitempty"`
	Type    string `json:"type,omitempty"`
	Active  int    `json:"active,omitempty"`
}

// NodeCatalog keeps the original name lists for older managers.
type NodeCatalog struct {
	Images       []string          `json:"images,omitempty"`
	Templates    []string          `json:"templates,omitempty"`
	ImageArch    map[string]string `json:"imageArch,omitempty"`
	TemplateArch map[string]string `json:"templateArch,omitempty"`
}

// ClusterInstance is one instance in the aggregated cluster view. The embedded
// Instance fields are promoted, so the JSON shape matches /api/v1/instance plus
// a leading node field.
type ClusterInstance struct {
	Node string `json:"node"`
	Instance
}

// ClusterNodeResult reports one node's contribution to an aggregated read.
type ClusterNodeResult struct {
	Node          string `json:"node"`
	Result        string `json:"result"` // ok, timeout, unreachable, error, legacy
	LatencyMs     int64  `json:"latencyMs"`
	Items         int    `json:"items"`
	Error         string `json:"error,omitempty"`
	LastSuccessAt string `json:"lastSuccessAt,omitempty"`
	// Cache metadata for one node's contribution. Cached is false when the
	// manager had to fetch from the node during this request.
	Cached     bool   `json:"cached,omitempty"`
	Stale      bool   `json:"stale,omitempty"`
	CapturedAt string `json:"capturedAt,omitempty"`
}

// ClusterMeta extends the list metadata with the partial/stale contract.
type ClusterMeta struct {
	MetaData
	Partial     bool                `json:"partial"`
	Stale       bool                `json:"stale"`
	GeneratedAt string              `json:"generatedAt"`
	Cache       string              `json:"cache,omitempty"`      // hit | miss | mixed
	StaleNodes  []string            `json:"staleNodes,omitempty"` // nodes served from an over-age cache
	Nodes       []ClusterNodeResult `json:"nodes"`
}

// ClusterError is one per-node failure in an aggregated response.
type ClusterError struct {
	Node      string `json:"node"`
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

// ListClusterInstance is the aggregated instance list response.
type ListClusterInstance struct {
	Items    []ClusterInstance `json:"items"`
	Metadata ClusterMeta       `json:"metadata"`
	Errors   []ClusterError    `json:"errors,omitempty"`
}

// ClusterHealth is the manager-side summary of every node.
type ClusterHealth struct {
	Nodes       []ClusterNode `json:"nodes"`
	GeneratedAt string        `json:"generatedAt"`
}

// ClusterManagerNode names the manager-owned entries in aggregated lists.
const ClusterManagerNode = "PolarStar"

// ClusterNetwork is one network in the aggregated cluster view.
type ClusterNetwork struct {
	Node   string `json:"node"`
	Owner  string `json:"owner,omitempty"`
	Public bool   `json:"public,omitempty"`
	Network
	Managed  bool                 `json:"managed,omitempty"`
	Provider string               `json:"provider,omitempty"`
	DHCP     bool                 `json:"dhcp"`
	VNI      int                  `json:"vni,omitempty"`
	MTU      int                  `json:"mtu,omitempty"`
	Subnet   string               `json:"subnet,omitempty"`
	Remotes  []string             `json:"remotes,omitempty"`
	Segments []EnvironmentSegment `json:"segments,omitempty"`
}

// ListClusterNetwork is the aggregated network list response.
type ListClusterNetwork struct {
	Items    []ClusterNetwork `json:"items"`
	Metadata ClusterMeta      `json:"metadata"`
	Errors   []ClusterError   `json:"errors,omitempty"`
}

// ClusterDataStore is one datastore in the aggregated cluster view.
type ClusterDataStore struct {
	Node   string `json:"node"`
	Owner  string `json:"owner,omitempty"`
	Public bool   `json:"public,omitempty"`
	DataStore
}

// ListClusterDataStore is the aggregated datastore list response.
type ListClusterDataStore struct {
	Items    []ClusterDataStore `json:"items"`
	Metadata ClusterMeta        `json:"metadata"`
	Errors   []ClusterError     `json:"errors,omitempty"`
}

// ClusterInstanceCreate is the request body for creating a guest through the
// cluster manager. The embedded Instance uses the same fields as /api/v1/instance.
type ClusterInstanceCreate struct {
	Node string `json:"node"`
	Instance
}

// ClusterNetworkCreate is the request body for creating a virtual network.
// A manager-owned VXLAN network uses Provider and Nodes; the embedded Network
// keeps the node-local NAT/bridge form unchanged.
type ClusterNetworkCreate struct {
	Node string `json:"node"`
	Network
	Provider string   `json:"provider,omitempty"`
	DHCP     *bool    `json:"dhcp,omitempty"`
	Nodes    []string `json:"nodes,omitempty"`
	Subnet   string   `json:"subnet,omitempty"`
	VNI      int      `json:"vni,omitempty"`
	MTU      int      `json:"mtu,omitempty"`
	Remotes  []string `json:"remotes,omitempty"`
}

// ClusterNetworkUpdate edits the participating nodes (and optional extra
// remotes) of a manager-owned VXLAN network.
type ClusterNetworkUpdate struct {
	Nodes   []string `json:"nodes"`
	Remotes []string `json:"remotes,omitempty"`
}

// ClusterEnvironment is one automation environment in the aggregated view.
// Managed items are owned by the manager (Phase A cluster environments);
// unmanaged items are node-local Automation environments.
type ClusterEnvironment struct {
	Node string `json:"node"`
	Environment
	Managed  bool                       `json:"managed,omitempty"`
	State    string                     `json:"state,omitempty"`
	TaskID   string                     `json:"taskId,omitempty"`
	Error    string                     `json:"error,omitempty"`
	Members  []ClusterEnvironmentMember `json:"members,omitempty"`
	Networks []EnvironmentNetwork       `json:"networks,omitempty"`
}

// ListClusterEnvironment is the aggregated environment list response.
type ListClusterEnvironment struct {
	Items    []ClusterEnvironment `json:"items"`
	Metadata ClusterMeta          `json:"metadata"`
	Errors   []ClusterError       `json:"errors,omitempty"`
}

// ClusterTemplate is one template in the aggregated catalog view.
type ClusterTemplate struct {
	Node   string `json:"node"`
	Owner  string `json:"owner,omitempty"`
	Public bool   `json:"public,omitempty"`
	Template
}

// ListClusterTemplate is the aggregated template list response.
type ListClusterTemplate struct {
	Items    []ClusterTemplate `json:"items"`
	Metadata ClusterMeta       `json:"metadata"`
	Errors   []ClusterError    `json:"errors,omitempty"`
}

// ClusterImage is one image in the aggregated catalog view.
type ClusterImage struct {
	Node   string `json:"node"`
	Owner  string `json:"owner,omitempty"`
	Public bool   `json:"public,omitempty"`
	Image
}

// ListClusterImage is the aggregated image list response.
type ListClusterImage struct {
	Items    []ClusterImage `json:"items"`
	Metadata ClusterMeta    `json:"metadata"`
	Errors   []ClusterError `json:"errors,omitempty"`
}

// ClusterSecret is one deploy key in the aggregated catalog view.
type ClusterSecret struct {
	Node   string `json:"node"`
	Owner  string `json:"owner,omitempty"`
	Public bool   `json:"public,omitempty"`
	Secret
}

// ListClusterSecret is the aggregated deploy-key list response.
type ListClusterSecret struct {
	Items    []ClusterSecret `json:"items"`
	Metadata ClusterMeta     `json:"metadata"`
	Errors   []ClusterError  `json:"errors,omitempty"`
}

// ClusterNodeTask is one node-local background task in the aggregated view.
type ClusterNodeTask struct {
	Node  string `json:"node"`
	Owner string `json:"owner,omitempty"`
	task.Task
}

// ListClusterNodeTask is the aggregated node-task list response.
type ListClusterNodeTask struct {
	Items    []ClusterNodeTask `json:"items"`
	Metadata ClusterMeta       `json:"metadata"`
	Errors   []ClusterError    `json:"errors,omitempty"`
}
