package schema

// History is one audited operation. Older records only carry the first six
// fields; the audit fields are optional so existing history.json files load
// unchanged.
type History struct {
	User   string `json:"user"`
	Date   string `json:"date"`
	Method string `json:"method"`
	Client string `json:"client"`
	Url    string `json:"url"`
	Result string `json:"result"`

	Status int    `json:"status,omitempty"` // HTTP status code
	Node   string `json:"node,omitempty"`   // zone name; empty for the local node
	Action string `json:"action,omitempty"` // derived operation, e.g. instance.start
	Target string `json:"target,omitempty"` // guest UUID/name, user, datastore...
}

type ListHistory struct {
	List
	Items []History `json:"items"`
}
