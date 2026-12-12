package schema

// Node states reported by the cluster manager. A node is a complete LightStar
// instance that keeps its own libvirt and JSON state; the manager only reads
// facts and routes single-node operations.
const (
	NodeStateReady       = "ready"
	NodeStateDegraded    = "degraded"
	NodeStateUnreachable = "unreachable"
	NodeStateLegacy      = "legacy"
	NodeStateDisabled    = "disabled"
	NodeStateUnknown     = "unknown"

	// LocalNodeName identifies the node that hosts the manager itself.
	LocalNodeName = "localhost"
)

// NodeStatus is the manager's probe view of one node. It is derived state and
// is not persisted with the registry.
type NodeStatus struct {
	State               string `json:"state"`
	LastSeenAt          string `json:"lastSeenAt,omitempty"`
	ConsecutiveFailures int    `json:"consecutiveFailures,omitempty"`
	Message             string `json:"message,omitempty"`
}

// ClusterNode is a registered remote node. Token is write-only: the registry
// encrypts it at rest and every response blanks it.
type ClusterNode struct {
	Name         string             `json:"name"`
	URL          string             `json:"url"`
	NodeID       string             `json:"nodeId,omitempty"`
	TokenID      string             `json:"tokenId,omitempty"`
	Token        string             `json:"token,omitempty"`
	Labels       map[string]string  `json:"labels,omitempty"`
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

// NodeCPU is the CPU summary a node publishes.
type NodeCPU struct {
	Sockets     int     `json:"sockets"`
	Cores       int     `json:"cores"`
	Load1       float64 `json:"load1"`
	UtilPercent float64 `json:"utilPercent"`
}

// NodeMemory is the memory summary in MiB.
type NodeMemory struct {
	TotalMiB uint64 `json:"totalMiB"`
	FreeMiB  uint64 `json:"freeMiB"`
}

// NodeStorage is one datastore summary.
type NodeStorage struct {
	Name     string `json:"name"`
	TotalGiB uint64 `json:"totalGiB"`
	FreeGiB  uint64 `json:"freeGiB"`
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
	Version      Version           `json:"version"`
	Capabilities []string          `json:"capabilities"`
	CPU          NodeCPU           `json:"cpu"`
	Memory       NodeMemory        `json:"memory"`
	Storage      []NodeStorage     `json:"storage,omitempty"`
	Instances    NodeInstanceStats `json:"instances"`
	Status       NodeStatus        `json:"status"`
	Labels       map[string]string `json:"labels,omitempty"`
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
}

// ClusterMeta extends the list metadata with the partial/stale contract.
type ClusterMeta struct {
	MetaData
	Partial     bool                `json:"partial"`
	Stale       bool                `json:"stale"`
	GeneratedAt string              `json:"generatedAt"`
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

// ClusterNetwork is one network in the aggregated cluster view.
type ClusterNetwork struct {
	Node string `json:"node"`
	Network
}

// ListClusterNetwork is the aggregated network list response.
type ListClusterNetwork struct {
	Items    []ClusterNetwork `json:"items"`
	Metadata ClusterMeta      `json:"metadata"`
	Errors   []ClusterError   `json:"errors,omitempty"`
}

// ClusterDataStore is one datastore in the aggregated cluster view.
type ClusterDataStore struct {
	Node string `json:"node"`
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
type ClusterNetworkCreate struct {
	Node string `json:"node"`
	Network
}

// ClusterTemplate is one template in the aggregated catalog view.
type ClusterTemplate struct {
	Node string `json:"node"`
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
	Node string `json:"node"`
	Image
}

// ListClusterImage is the aggregated image list response.
type ListClusterImage struct {
	Items    []ClusterImage `json:"items"`
	Metadata ClusterMeta    `json:"metadata"`
	Errors   []ClusterError `json:"errors,omitempty"`
}
