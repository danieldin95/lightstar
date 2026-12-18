package schema

// Image is a registered OS image file inside a datastore. The file remains a
// plain datastore volume; the image record adds identity, format and metadata
// that templates and clones rely on.
type Image struct {
	Name        string `json:"name"`
	Owner       string `json:"owner,omitempty"`
	Public      bool   `json:"public,omitempty"`
	Datastore   string `json:"datastore"` // datastore@NN
	File        string `json:"file"`      // path relative to the datastore root
	Format      string `json:"format"`    // qcow2 | raw
	Arch        string `json:"arch"`      // x86_64 | aarch64
	Size        uint64 `json:"size"`      // bytes
	Sha256      string `json:"sha256"`
	OsFamily    string `json:"osFamily,omitempty"`
	DefaultUser string `json:"defaultUser,omitempty"`
	CreatedAt   string `json:"createdAt"`
}

// ListImage is the API list envelope for images.
type ListImage struct {
	Items []Image `json:"items"`
	Total int     `json:"total"`
}
