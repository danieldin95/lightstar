package schema

type Session struct {
	User        string `json:"user"`
	AuthVersion string `json:"authVersion"`
	Value       string `json:"value,omitempty"` // Legacy credential data; never accepted by authentication.
	Date        string `json:"date"`
	Client      string `json:"client"`
	Expires     string `json:"expires"`
	Uuid        string `json:"uuid"`

	// Token/TokenId/Scopes record that the session was opened with an API
	// token instead of a password. TokenId is revalidated on every request so
	// revoking or expiring the token also ends the session.
	Token   string   `json:"token,omitempty"`
	TokenId string   `json:"tokenId,omitempty"`
	Scopes  []string `json:"scopes,omitempty"`
}

type ListSession struct {
	List
	Items []Session `json:"items"`
}
