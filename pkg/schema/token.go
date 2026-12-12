package schema

// Token is a long-lived API credential. The plaintext value is returned only
// once when the token is created; only its hash is persisted.
type Token struct {
	Id        string   `json:"id"`
	Name      string   `json:"name"`
	User      string   `json:"user"`
	Scopes    []string `json:"scopes"`
	Hash      string   `json:"hash"`
	CreatedAt string   `json:"createdAt"`
	Expires   string   `json:"expires,omitempty"`
	LastUsed  string   `json:"lastUsed,omitempty"`
}

// ListToken is the API representation of a token: it never carries the hash.
// Groups are the coarse permission presets derived from the stored scopes.
type ListToken struct {
	Id        string   `json:"id"`
	Name      string   `json:"name"`
	User      string   `json:"user"`
	Scopes    []string `json:"scopes"`
	Groups    []string `json:"groups,omitempty"`
	CreatedAt string   `json:"createdAt"`
	Expires   string   `json:"expires,omitempty"`
	LastUsed  string   `json:"lastUsed,omitempty"`
}

func (t Token) Public() ListToken {
	return ListToken{
		Id:        t.Id,
		Name:      t.Name,
		User:      t.User,
		Scopes:    append([]string{}, t.Scopes...),
		CreatedAt: t.CreatedAt,
		Expires:   t.Expires,
		LastUsed:  t.LastUsed,
	}
}
