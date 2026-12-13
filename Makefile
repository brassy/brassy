GO        ?= go
PNPM      ?= pnpm
BIN       ?= bin/brassyd
VERSION   ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT    ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE      ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS   := -s -w \
	-X github.com/brassy/brassy/internal/version.Version=$(VERSION) \
	-X github.com/brassy/brassy/internal/version.Commit=$(COMMIT) \
	-X github.com/brassy/brassy/internal/version.Date=$(DATE)
ALLOWED_GO_LICENSES  := MIT,BSD-2-Clause,BSD-3-Clause,Apache-2.0,ISC,MPL-2.0
ALLOWED_WEB_LICENSES := MIT;ISC;BSD-2-Clause;BSD-3-Clause;Apache-2.0;0BSD;MPL-2.0

.PHONY: all dev run web web-deps build desktop desktop-app desktop-icon desktop-check test test-go test-web lint fmt fmt-check licenses licenses-go licenses-web check fixtures changelog-draft release-snapshot clean

all: build

web-deps:
	$(PNPM) -C web install --frozen-lockfile

web: web-deps
	$(PNPM) -C web build

build: web
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/brassyd
	@ln -sf $(BIN) brassyd

# The desktop app (desktop/, macOS only) is its own module with cgo; see docs/DEVELOPMENT.md.
# macOS 13 is the floor because Go 1.27 needs it.
DESKTOP_BIN := bin/brassy-desktop
DESKTOP_APP := bin/Brassy.app
DESKTOP_ICON := desktop/build
DESKTOP_ENV := CGO_ENABLED=1 MACOSX_DEPLOYMENT_TARGET=13.0 \
	CGO_CFLAGS=-mmacosx-version-min=13.0 CGO_LDFLAGS=-mmacosx-version-min=13.0

desktop: web
	cd desktop && $(DESKTOP_ENV) $(GO) build -tags production -trimpath -ldflags "$(LDFLAGS)" -o ../$(DESKTOP_BIN) .

desktop-app: desktop
	mkdir -p "$(DESKTOP_APP)/Contents/MacOS" "$(DESKTOP_APP)/Contents/Resources"
	cp $(DESKTOP_BIN) "$(DESKTOP_APP)/Contents/MacOS/Brassy"
	cp $(DESKTOP_ICON)/AppIcon.icns "$(DESKTOP_APP)/Contents/Resources/AppIcon.icns"
	printf '%s\n' \
	  '<?xml version="1.0" encoding="UTF-8"?>' \
	  '<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">' \
	  '<plist version="1.0"><dict>' \
	  '<key>CFBundleExecutable</key><string>Brassy</string>' \
	  '<key>CFBundleIconFile</key><string>AppIcon</string>' \
	  '<key>CFBundleIdentifier</key><string>io.github.brassy.Brassy</string>' \
	  '<key>CFBundleName</key><string>Brassy</string>' \
	  '<key>CFBundlePackageType</key><string>APPL</string>' \
	  '<key>LSMinimumSystemVersion</key><string>13.0</string>' \
	  '<key>NSAppTransportSecurity</key><dict><key>NSAllowsLocalNetworking</key><true/></dict>' \
	  '<key>NSLocalNetworkUsageDescription</key><string>Finds and plays from music servers on your network.</string>' \
	  '</dict></plist>' > "$(DESKTOP_APP)/Contents/Info.plist"

# Redraws the app icon from its SVG source. The outputs are committed, so only this target needs
# rsvg-convert (brew install librsvg); iconutil ships with macOS.
desktop-icon:
	@command -v rsvg-convert >/dev/null || { echo "desktop-icon needs rsvg-convert: brew install librsvg" >&2; exit 1; }
	@set -e; tmp=$$(mktemp -d); set=$$tmp/AppIcon.iconset; mkdir $$set; \
	for s in 16 32 128 256 512; do \
	  rsvg-convert -w $$s -h $$s $(DESKTOP_ICON)/icon.svg -o $$set/icon_$${s}x$${s}.png; \
	  rsvg-convert -w $$((s*2)) -h $$((s*2)) $(DESKTOP_ICON)/icon.svg -o $$set/icon_$${s}x$${s}@2x.png; \
	done; \
	iconutil -c icns -o $(DESKTOP_ICON)/AppIcon.icns $$set; \
	cp $$set/icon_512x512@2x.png $(DESKTOP_ICON)/appicon.png; \
	rm -rf $$tmp

# go-licenses is run as in licenses-go. The desktop module's own packages are ignored: they are
# this repository's code, under its LICENSE, which go-licenses doesn't find from desktop/.
# Unlicense is allowed here only, for brassy/player's FLAC decoder (docs/LICENSING.md).
desktop-check:
	cd desktop && $(DESKTOP_ENV) $(GO) vet ./...
	cd desktop && $(DESKTOP_ENV) golangci-lint run
	cd desktop && $(DESKTOP_ENV) $(GO) test -race ./...
	cd desktop && $(DESKTOP_ENV) GOTOOLCHAIN=local "$$($(GO) env GOROOT)/bin/go" run github.com/google/go-licenses/v2@$(GO_LICENSES_VERSION) check ./... --allowed_licenses=$(ALLOWED_GO_LICENSES),Unlicense --ignore github.com/brassy/brassy/desktop

run: build
	./$(BIN) $(ARGS)

dev:
	@echo "UI on http://localhost:5173 (proxied to :8080)"
	@trap 'kill 0' EXIT; \
	$(PNPM) -C web dev & \
	$(GO) run ./cmd/brassyd $(ARGS)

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

# Go through the formatters .golangci.yml enables (gofmt, goimports), so `make lint` agrees;
# web/ through vite-plus (Oxfmt), with the settings in web/vite.config.ts. fmt-check changes
# nothing and fails when a file needs formatting.
fmt:
	golangci-lint fmt
	cd desktop && golangci-lint fmt
	$(PNPM) -C web exec vp fmt

fmt-check:
	golangci-lint fmt --diff
	cd desktop && golangci-lint fmt --diff
	$(PNPM) -C web exec vp fmt --check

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
	rm -rf bin brassyd web/dist/app dist
