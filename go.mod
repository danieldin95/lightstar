module github.com/danieldin95/lightstar

go 1.23.0

require (
	github.com/beevik/etree v1.1.0
	github.com/coreos/go-systemd/v22 v22.0.0
	github.com/gorilla/mux v1.7.4
	github.com/satori/go.uuid v1.2.0
	github.com/stretchr/testify v1.5.1
	golang.org/x/crypto v0.37.0
	golang.org/x/net v0.21.0
)

require (
	github.com/davecgh/go-spew v1.1.0 // indirect
	github.com/pmezard/go-difflib v1.0.0 // indirect
	gopkg.in/yaml.v2 v2.2.8 // indirect
)

replace golang.org/x/net => github.com/golang/net v0.0.0-20190812203447-cdfb69ac37fc
