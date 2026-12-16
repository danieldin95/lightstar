#
# github.com/danieldin95/lightstar
#

SHELL := /bin/bash
.ONESHELL:


LSB = $(shell lsb_release -i -s | tr '[:upper:]' '[:lower:]')
VER = $(shell cat VERSION)

## version
MOD = github.com/danieldin95/lightstar/pkg/libstar
COMMIT ?= $(shell git rev-list -1 HEAD 2>/dev/null || echo unknown)
LDFLAGS += -X $(MOD).Commit=$(COMMIT)
LDFLAGS += -X $(MOD).Date=$(shell date +%FT%T%z)
LDFLAGS += -X $(MOD).Version=$(VER)

## directory
SRC_DIR = $(shell pwd)
BUR_DIR = $(SRC_DIR)/build
LIN_DIR = lightstar-$(LSB)-$(VER)

## all light star software
bin: tar ## build all binary
	@cat $(SRC_DIR)/dist/install.sh > $(BUR_DIR)/$(LIN_DIR).bin && \
	echo "__ARCHIVE_BELOW__:" >> $(BUR_DIR)/$(LIN_DIR).bin && \
	cat $(BUR_DIR)/$(LIN_DIR).tar.gz >> $(BUR_DIR)/$(LIN_DIR).bin && \
	chmod +x $(BUR_DIR)/$(LIN_DIR).bin && \
	echo "Save to $(LIN_DIR).bin"

help: ## show make targets
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z0-9_-]+:.*?## / {sub("\\\\n",sprintf("\n%22c"," "), $$2);\
		printf " \033[36m%-20s\033[0m  %s\n", $$1, $$2}' $(MAKEFILE_LIST)

# prepare environment
env:
	@mkdir -p $(BUR_DIR)
	gofmt -w -s ./pkg ./cmd

## light star
.PHONY: lightstar starctl image test test-python test-e2e test-automation test-dashboard test-polarstar test-webssh test-time test-chart scenario test-all

lightstar: env
	go build -mod=vendor -ldflags "$(LDFLAGS)" -o $(BUR_DIR)/lightstar ./cmd/lightstar


tar: env lightstar starctl ## build tar packages
	@pushd $(BUR_DIR)
	@rm -rf $(LIN_DIR) && mkdir -p $(LIN_DIR)

	@cp $(SRC_DIR)/dist/README.md $(LIN_DIR)
	@mkdir -p $(LIN_DIR)/etc/lightstar
	@cp -rvf $(SRC_DIR)/dist/resource/auth.json.example $(LIN_DIR)/etc/lightstar
	@cp -rvf $(SRC_DIR)/dist/resource/permission.json.example $(LIN_DIR)/etc/lightstar

	@mkdir -p $(LIN_DIR)/etc/sysconfig
	@echo OPTIONS="-static:dir /var/lightstar/static -crt:dir /var/lightstar/cert -conf /etc/lightstar" > $(LIN_DIR)/etc/sysconfig/lightstar.cfg

	@mkdir -p $(LIN_DIR)/var/lightstar/cert
	@if [ -f $(SRC_DIR)/dist/resource/cert/lightstar/ca/ca.crt ]; then \
		cp -R $(SRC_DIR)/dist/resource/cert/lightstar/ca/ca.crt $(LIN_DIR)/var/lightstar/cert; \
		cp -R $(SRC_DIR)/dist/resource/cert/lightstar/cert/crt $(LIN_DIR)/var/lightstar/cert; \
		cp -R $(SRC_DIR)/dist/resource/cert/lightstar/cert/key $(LIN_DIR)/var/lightstar/cert; \
	else \
		echo "dist/resource/cert submodule is not checked out; packaging without a default certificate"; \
	fi

	@cp -R $(SRC_DIR)/pkg/http/static $(LIN_DIR)/var/lightstar

	@mkdir -p $(LIN_DIR)/usr/bin
	@cp -rvf $(BUR_DIR)/lightstar $(LIN_DIR)/usr/bin
	@cp -rvf $(BUR_DIR)/starctl $(LIN_DIR)/usr/bin

	@mkdir -p $(LIN_DIR)/usr/lib/systemd/system
	@cp $(SRC_DIR)/dist/resource/lightstar.service $(LIN_DIR)/usr/lib/systemd/system

	@mkdir -p $(LIN_DIR)/usr/share/lightstar
	@echo $(VER) > $(LIN_DIR)/usr/share/lightstar/version

	tar -czf ./$(LIN_DIR).tar.gz $(LIN_DIR) > /dev/null
	@rm -rf $(LIN_DIR)
	@popd


starctl: ## build the command line client
	@mkdir -p $(BUR_DIR)
	go build -mod=vendor -ldflags "$(LDFLAGS)" -o $(BUR_DIR)/starctl ./cmd/starctl

## container images: the lightstar client and the libvirt host
image: ## build the container images
	docker build -f docker/Dockerfile -t lightstar:$(VER) .
	docker build -f docker/libvirtd.Dockerfile -t lightstar-libvirtd:$(VER) .

## automated tests
test: ## execute the unit test
	go test -v -mod=vendor -bench=. github.com/danieldin95/lightstar/pkg/libstar
	go test -v -mod=vendor -bench=. github.com/danieldin95/lightstar/pkg/storage
	go test -v -mod=vendor -bench=. github.com/danieldin95/lightstar/pkg/compute
	go test -v -mod=vendor -bench=. github.com/danieldin95/lightstar/pkg/http/client
	go test -v -mod=vendor ./pkg/task ./pkg/event ./pkg/diagnostics ./pkg/evidence ./pkg/http/api ./cmd/starctl

test-e2e: starctl ## run the CLI scenario against LIGHTSTAR_URL (see tests/README.md)
	tests/scenario.sh

test-automation: starctl ## automation API feature tests (see tests/README.md)
	tests/automation.sh

test-python: ## Python SDK tests (standard library only, see python/README.md)
	PYTHONPATH=python python3 -m unittest discover -s python/tests -v

test-dashboard: ## Dashboard browser checks (Node.js 22+ and Chrome/Chromium)
	node tests/dashboard-tasks.mjs

test-polarstar: ## PolarStar dashboard browser checks (Node.js 22+ and Chrome/Chromium)
	node tests/dashboard-polarstar.mjs

test-webssh: ## WebSSH key login parser/signature checks (Node.js 20+)
	node tests/sshy-auth.mjs

test-time: ## Dashboard timestamp formatting checks (Node.js 20+)
	node tests/time-format.mjs

test-chart: ## Dashboard chart rendering checks (Node.js 20+)
	node tests/linechart.mjs

test-log: ## Dashboard ANSI log rendering checks (Node.js 20+)
	node tests/ansilog.mjs

scenario: test-e2e ## alias of test-e2e

test-all: test test-e2e ## run the unit test and the API scenario

## upgrade
upgrade:
	ansible-playbook ./misc/playbook/upgrade.yaml -e "version=$(VER)"

clean: ## clean cache
	rm -rvf ./build
