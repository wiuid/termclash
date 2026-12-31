SHELL := /bin/sh

VERSION_FILE := $(dir $(abspath $(lastword $(MAKEFILE_LIST))))VERSION
VERSION ?= $(or $(shell cat "$(VERSION_FILE)" 2>/dev/null),0.1.0-dev)
PYTHON ?= python3
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
VERSION_PKG := github.com/termclash/termclash/internal/version
LDFLAGS := -s -w \
	-X $(VERSION_PKG).Version=$(VERSION) \
	-X $(VERSION_PKG).Commit=$(COMMIT) \
	-X $(VERSION_PKG).BuildDate=$(BUILD_DATE)

.PHONY: smoke verify build dist bundle test vet fmt clean

build:
	mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/termclash ./cmd/termclash
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/termclashd ./cmd/termclashd

# Cross-compile static Linux binaries for the two supported architectures.
dist:
	@set -eu; \
	for arch in amd64 arm64; do \
		dir="dist/termclash-linux-$$arch"; \
		mkdir -p "$$dir"; \
		GOOS=linux GOARCH="$$arch" CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o "$$dir/termclash" ./cmd/termclash; \
		GOOS=linux GOARCH="$$arch" CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o "$$dir/termclashd" ./cmd/termclashd; \
	done

# Build self-contained release bundles. First fetch and verify the pinned
# official Mihomo + sing-box binaries (scripts/fetch-cores.py), then package
# everything with scripts/make-bundles.py. Each archive contains the TermClash
# binaries, both proxy cores, install.sh, licenses/notices and SHA256SUMS.
# On the server it is just:
#   tar -xzf termclash-<version>-linux-<arch>.tar.gz
#   cd termclash-<version>-linux-<arch>
#   sudo bash install.sh
bundle: dist
	$(PYTHON) scripts/fetch-cores.py --arch amd64 --out dist/termclash-linux-amd64
	$(PYTHON) scripts/fetch-cores.py --arch arm64 --out dist/termclash-linux-arm64
	$(PYTHON) scripts/make-bundles.py --version "$(VERSION)"

test:
	go test ./cmd/... ./internal/...

vet:
	go vet ./cmd/... ./internal/...

fmt:
	gofmt -w cmd internal

clean:
	rm -rf bin dist


smoke: build
	$(PYTHON) scripts/smoke.py

verify: test vet smoke
	go test -race -count=1 ./cmd/... ./internal/...
	$(PYTHON) -m py_compile scripts/*.py
	bash -n scripts/install.sh
	bash -n scripts/deploy-dev.sh
