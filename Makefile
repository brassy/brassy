GO        ?= go
PNPM      ?= pnpm
BIN       ?= bin/musicd
VERSION   ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT    ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE      ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS   := -s -w \
	-X github.com/tallica/music-server/internal/version.Version=$(VERSION) \
	-X github.com/tallica/music-server/internal/version.Commit=$(COMMIT) \
	-X github.com/tallica/music-server/internal/version.Date=$(DATE)
ALLOWED_GO_LICENSES  := MIT,BSD-2-Clause,BSD-3-Clause,Apache-2.0,ISC,MPL-2.0
ALLOWED_WEB_LICENSES := MIT;ISC;BSD-2-Clause;BSD-3-Clause;Apache-2.0;0BSD;MPL-2.0

.PHONY: all dev run web web-deps build test test-go test-web lint licenses licenses-go licenses-web check fixtures changelog-draft release-snapshot clean

all: build

web-deps:
	$(PNPM) -C web install --frozen-lockfile

web: web-deps
	$(PNPM) -C web build

build: web
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/musicd
	@ln -sf $(BIN) musicd

run: build
	./$(BIN) $(ARGS)

dev:
	@echo "UI on http://localhost:5173 (proxied to :8080)"
	@trap 'kill 0' EXIT; \
	$(PNPM) -C web dev & \
	$(GO) run ./cmd/musicd $(ARGS)

test: test-go test-web

test-go:
	$(GO) test -race ./...

test-web:
	$(PNPM) -C web test

lint:
	$(GO) vet ./...
	golangci-lint run
	$(PNPM) -C web exec vp check
	$(PNPM) -C web typecheck

GO_LICENSES_VERSION     := v2.0.1
LICENSE_CHECKER_VERSION := 5.0.1

licenses: licenses-go licenses-web

# go-licenses is run with the go binary of the toolchain go.mod selects: when the go command
# switches toolchains itself, go-licenses fails to recognise standard library packages.
licenses-go:
	GOTOOLCHAIN=local "$$($(GO) env GOROOT)/bin/go" run github.com/google/go-licenses/v2@$(GO_LICENSES_VERSION) check ./... --allowed_licenses=$(ALLOWED_GO_LICENSES)

licenses-web:
	cd web && $(PNPM) dlx license-checker-rseidelsohn@$(LICENSE_CHECKER_VERSION) --production --excludePrivatePackages --onlyAllow "$(ALLOWED_WEB_LICENSES)"

check: lint test licenses

fixtures:
	./testdata/gen/fixtures.sh

changelog-draft:
	git cliff --unreleased

release-snapshot:
	goreleaser release --snapshot --clean

clean:
	rm -rf bin musicd web/dist/app dist
