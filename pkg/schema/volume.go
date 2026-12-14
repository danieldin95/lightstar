package schema

type Volume struct {
	Pool       string `json:"pool"`
	Name       string `json:"name"`
	Type       string `json:"type"`
	Capacity   uint64 `json:"capacity"`
	Allocation uint64 `json:"allocation"`
	// ModifiedAt is the file's modification time in RFC3339, empty when the
	// node cannot stat the volume path (network/iscsi pools).
	ModifiedAt string `json:"modifiedAt,omitempty"`
}

type Volumes struct {
	List
	Items []Volume `json:"items"`
}
