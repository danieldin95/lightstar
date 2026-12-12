package api

import "github.com/gorilla/mux"

// V1 registers the versioned API surface. The existing /api endpoints are
// kept as they are; new automation features are added under /api/v1 only.
type V1 struct{}

func (V1) Router(router *mux.Router) {
	router.HandleFunc("/api/health", Health{}.Liveness).Methods("GET")
	Health{}.Router(router)
	Token{}.Router(router)
	InstanceV1{}.Router(router)
	Catalog{}.Router(router)
	StatusV1{}.Router(router)
	ConsoleV1{}.Router(router)
	SshV1{}.Router(router)
	EnvV1{}.Router(router)
	DiagnosticsV1{}.Router(router)
	LogsV1{}.Router(router)
	BundleV1{}.Router(router)
	DiffV1{}.Router(router)
	Automation{}.Router(router)
	Node{}.Router(router)
	Cluster{}.Router(router)
}
