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
}

type ListUser struct {
	List
	Items []User `json:"items"`
}
