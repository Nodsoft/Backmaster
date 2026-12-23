SHELL := /bin/bash
.DEFAULT_GOAL := test
BASH_CORE := $(CURDIR)/bin/backmaster
GO_CORE := $(CURDIR)/dist/backmaster-go
VERSION ?= dev
CORE ?= $(GO_CORE)
OTHER ?= $(BASH_CORE)
FUZZTIME ?= 5s
export BACKMASTER_BIN := $(CORE)

.PHONY: build test-race test test-unit test-contract test-integration test-e2e test-recovery test-packaging test-fuzz test-full coverage lint test-baseline

build:
	mkdir -p dist
	CGO_ENABLED=0 go build -trimpath -o dist/postgres-restore ./cmd/postgres-restore
	CGO_ENABLED=0 go build -trimpath -ldflags "-X main.version=$(VERSION)" -o $(GO_CORE) ./cmd/backmaster

lint:
	test -z "$$(gofmt -l cmd internal)"
	go vet ./...
	shellcheck -x bin/backmaster drivers/*/driver exporters/*/exporter packaging/*.sh tests/*.bash tests/*/*.bash protocol/v1/fixtures/{driver,exporter,consul}

test: test-unit test-contract
test-race:
	go test -race ./...

test-unit:
	go test ./...

test-baseline:
	BACKMASTER_BIN=$(BASH_CORE) bash tests/contract/run.bash
	BACKMASTER_BIN=$(BASH_CORE) bash tests/recovery/run.bash

test-contract: build
	@set -e; for core in "$(BASH_CORE)" "$(GO_CORE)"; do \
	  for suite in contract/run naming staging archive-formats; do \
	    BACKMASTER_BIN="$$core" bash tests/$$suite.bash; \
	  done; \
	done

test-integration: build
	bash tests/postgres-driver.bash
	bash tests/rclone-exporter.bash
	bash tests/azcopy-exporter.bash
	BACKMASTER_BIN="$(BASH_CORE)" bash tests/integration/committed-name.bash
	BACKMASTER_BIN="$(GO_CORE)" bash tests/integration/committed-name.bash
	BACKMASTER_BIN="$(BASH_CORE)" bash tests/integration/lock.bash
	BACKMASTER_BIN="$(GO_CORE)" bash tests/integration/lock.bash

test-recovery: build
	@set -e; for producer in "$(BASH_CORE)" "$(GO_CORE)"; do \
	  for consumer in "$(BASH_CORE)" "$(GO_CORE)"; do \
	    BACKMASTER_BIN="$$producer" OTHER_BIN="$$consumer" bash tests/recovery/run.bash; \
	    BACKMASTER_BIN="$$producer" OTHER_BIN="$$consumer" bash tests/azcopy-exporter.bash; \
	  done; \
	done

test-e2e: build
	OTHER_BIN="$(OTHER)" bash tests/e2e/run.bash

test-packaging:
	bash tests/debian-packages.bash

test-fuzz:
	@set -e; for pair in config:Assignments policy:Number manifest:Manifest cli:Args; do \
	  go test ./internal/$${pair%:*} -run='^$$' -fuzz="^Fuzz$${pair#*:}$$" -fuzztime=$(FUZZTIME); \
	done

coverage:
	mkdir -p dist
	go test -coverprofile=dist/cover.out ./...
	go tool cover -html=dist/cover.out -o dist/coverage.html
	go tool cover -func=dist/cover.out
	awk -f tests/coverage.awk dist/cover.out

test-full: lint test test-race coverage test-integration test-recovery test-packaging test-fuzz
	CORE_DEFAULT=go bash tests/debian-packages.bash
	E2E_FULL=1 OTHER_BIN="$(BASH_CORE)" bash tests/e2e/run.bash
	E2E_FULL=1 BACKMASTER_BIN="$(BASH_CORE)" OTHER_BIN="$(GO_CORE)" bash tests/e2e/run.bash
