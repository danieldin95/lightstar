package schema

type User struct {
	Type         string   `json:"type"` // admin or guest
	Name         string   `json:"name"`
	PasswordHash string   `json:"passwordHash,omitempty"`
	AuthVersion  string   `json:"authVersion,omitempty"`
	Password     string   `json:"password,omitempty"`
	Language     string   `json:"language,omitempty"`
	Instances    []string `json:"instances"`
	Session      string   `json:"session,omitempty"`

	// Token/Scopes are transient authentication details of a Bearer token
	// request. They never come from or go to disk.
	Token  string   `json:"-"`
	Scopes []string `json:"-"`
}

type ListUser struct {
	List
	Items []User `json:"items"`
}
