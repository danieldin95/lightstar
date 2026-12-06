package schema

type Session struct {
	User        string `json:"user"`
	AuthVersion string `json:"authVersion"`
	Value       string `json:"value,omitempty"` // Legacy credential data; never accepted by authentication.
	Date        string `json:"date"`
	Client      string `json:"client"`
	Expires     string `json:"expires"`
	Uuid        string `json:"uuid"`
}

type ListSession struct {
	List
	Items []Session `json:"items"`
}
