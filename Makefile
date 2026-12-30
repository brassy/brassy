GO        ?= go
PNPM      ?= pnpm
BIN       ?= bin/brassyd
PKG       := github.com/brassy/brassy
# Without the tag's v, as GoReleaser stamps it.
VERSION   ?= $(patsubst v%,%,$(shell git describe --tags --always --dirty 2>/dev/null || echo dev))
COMMIT    ?= $(shell git rev-parse --verify -q HEAD)
DATE      ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS   := -s -w \
	-X $(PKG)/internal/version.Version=$(VERSION) \
	-X $(PKG)/internal/version.Commit=$(COMMIT) \
	-X $(PKG)/internal/version.Date=$(DATE)
PRETTIER  := npx --yes prettier@3.10.3
# Licences the desktop app may link beyond allowed= in scripts/notices.sh;
# docs/LICENSING.md explains them.
DESKTOP_EXTRA_LICENSES := Unlicense
# Writes $tmp/web.md, the notices of the npm packages in the web UI, which
# both the server and the desktop app embed.
WEB_NOTICES = set -e; tmp=$$(mktemp -d); trap 'rm -rf "$$tmp"' EXIT; \
	$(PNPM) -C web --silent build --outDir "$$tmp/web" --emptyOutDir --sourcemap --logLevel silent >/dev/null; \
	node scripts/notices-web.mjs "$$tmp/web" >"$$tmp/web.md"

.PHONY: all dev run web web-deps build install desktop desktop-app desktop-zip desktop-icon desktop-check desktop-audit \
	desktop-notices desktop-notices-check \
	check check-go check-web test test-go test-web race vet lint lint-go lint-web fmt fmt-check \
	api-check audit notices notices-check fixtures changelog-draft release-notes \
	release-check release-snapshot clean

all: build

web-deps:
	$(PNPM) -C web install --frozen-lockfile

web: web-deps
	$(PNPM) -C web build

build: web
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/brassyd
	@ln -sf $(BIN) brassyd

# Into $GOBIN, ~/go/bin by default; version stamped like `build`.
install: web
	CGO_ENABLED=0 $(GO) install -trimpath -ldflags "$(LDFLAGS)" ./cmd/brassyd

# The desktop app (desktop/, macOS only) is its own module with cgo; see docs/DEVELOPMENT.md.
# macOS 13 is the floor because Go 1.27 needs it.
# macOS names an app outside a bundle after its file, in the menu bar too.
DESKTOP_BIN := bin/Brassy
DESKTOP_APP := bin/Brassy.app
DESKTOP_ZIP := bin/brassy_$(VERSION)_macos_arm64.zip
DESKTOP_ICON := desktop/build
# Empty means this Mac's own; desktop-zip sets it.
DESKTOP_ARCH :=
DESKTOP_ENV := CGO_ENABLED=1 MACOSX_DEPLOYMENT_TARGET=13.0 \
	CGO_CFLAGS=-mmacosx-version-min=13.0 CGO_LDFLAGS=-mmacosx-version-min=13.0

desktop: web
	cd desktop && $(DESKTOP_ENV) GOARCH=$(DESKTOP_ARCH) $(GO) build -tags production -trimpath -ldflags "$(LDFLAGS)" -o ../$(DESKTOP_BIN) .

desktop-app: desktop
	mkdir -p "$(DESKTOP_APP)/Contents/MacOS" "$(DESKTOP_APP)/Contents/Resources"
	cp $(DESKTOP_BIN) "$(DESKTOP_APP)/Contents/MacOS/Brassy"
	cp $(DESKTOP_ICON)/AppIcon.icns "$(DESKTOP_APP)/Contents/Resources/AppIcon.icns"
	cp LICENSE "$(DESKTOP_APP)/Contents/Resources/"
	@# In the bundle LICENSE sits beside the notices, not a directory up.
	sed 's#](\.\./LICENSE)#](LICENSE)#' desktop/THIRD_PARTY_NOTICES.md > "$(DESKTOP_APP)/Contents/Resources/THIRD_PARTY_NOTICES.md"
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

# The zip a release carries, with its checksum. Signed ad hoc, in a copy without the ._ files a
# non-APFS volume adds, which would break the signature.
desktop-zip: DESKTOP_ARCH := arm64
desktop-zip: desktop-app
	lipo "$(DESKTOP_APP)/Contents/MacOS/Brassy" -verify_arch $(DESKTOP_ARCH)
	@set -e; tmp=$$(mktemp -d); trap 'rm -rf "$$tmp"' EXIT; \
	ditto --norsrc --noextattr "$(DESKTOP_APP)" "$$tmp/Brassy.app"; \
	codesign --force --deep -s - "$$tmp/Brassy.app"; \
	codesign --verify --deep --strict "$$tmp/Brassy.app"; \
	ditto -c -k --norsrc --noextattr --keepParent "$$tmp/Brassy.app" "$(DESKTOP_ZIP)"; \
	(cd $(dir $(DESKTOP_ZIP)) && shasum -a 256 $(notdir $(DESKTOP_ZIP)) >$(notdir $(DESKTOP_ZIP)).sha256); \
	echo "$(DESKTOP_ZIP)"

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

desktop-check: desktop-notices-check
	cd desktop && $(DESKTOP_ENV) $(GO) vet ./...
	cd desktop && $(DESKTOP_ENV) golangci-lint run
	cd desktop && $(DESKTOP_ENV) $(GO) test -race ./...
	$(MAKE) desktop-audit

desktop-audit:
	cd desktop && $(DESKTOP_ENV) $(GO) run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...

# desktop/THIRD_PARTY_NOTICES.md from the Go modules Brassy.app links and the
# npm packages in its web UI, after a licence check; desktop-notices-check
# fails when the file is stale. Like the app, it needs macOS. go-licenses runs
# with the go binary of the toolchain go.mod selects: when the go command
# switches toolchains itself, go-licenses fails to recognise standard library
# packages. Unlicense is allowed here only; docs/LICENSING.md says why.
desktop-notices desktop-notices-check: web-deps
	@$(WEB_NOTICES); \
	PATH="$$($(GO) env GOROOT)/bin:$$PATH" GOTOOLCHAIN=local $(DESKTOP_ENV) \
		scripts/notices.sh $(if $(filter desktop-notices-check,$@),--check) \
		-C desktop --pkgs . --cgo --allow $(DESKTOP_EXTRA_LICENSES) "$$tmp/web.md"

run: build
	./$(BIN) $(ARGS)

dev:
	@echo "UI on http://localhost:5173 (proxied to :8080)"
	@trap 'kill 0' EXIT; \
	$(PNPM) -C web dev & \
	$(GO) run ./cmd/brassyd $(ARGS)

# The gate before every commit, with fmt-check. CI runs check-go's parts in
# the shared go.yml workflow and check-web as its own job.
check: check-go check-web

check-go: vet lint-go test-go notices-check

check-web: lint-web test-web api-check web

test: test-go test-web

# With the race detector, as CI runs them.
test-go:
	$(GO) test -race ./...

race: test-go

test-web:
	$(PNPM) -C web test

vet:
	$(GO) vet ./...

lint: lint-go lint-web

lint-go:
	golangci-lint run

lint-web: web-deps
	$(PNPM) -C web exec vp check
	$(PNPM) -C web typecheck

# web/src/api/schema.d.ts is generated from api/openapi.yaml and committed.
api-check: web-deps
	$(PNPM) -C web gen:api
	@git diff --exit-code web/src/api/schema.d.ts || { \
	  echo "web/src/api/schema.d.ts is out of date: run pnpm -C web gen:api and commit it" >&2; exit 1; }

# Go through the formatters .golangci.yml enables, so `make lint` agrees; web/
# through vite-plus (Oxfmt), with the settings in web/vite.config.ts; Prettier
# for Markdown, YAML and JSON outside web/. fmt-check runs Prettier only:
# lint-go and lint-web check the Go and web formatting.
fmt:
	golangci-lint fmt
	cd desktop && golangci-lint fmt
	$(PNPM) -C web exec vp fmt
	$(PRETTIER) --write --log-level warn .

fmt-check:
	$(PRETTIER) --check --log-level warn .

# Vulnerabilities the code can reach, from the Go vulnerability database.
audit:
	$(GO) run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...

# THIRD_PARTY_NOTICES.md from the Go modules the release binaries link and the
# npm packages in the web UI they embed, after a licence check; notices-check
# fails when the file is stale. The web UI is built with source maps, which
# name its packages.
notices notices-check: web-deps
	@$(WEB_NOTICES); \
	scripts/notices.sh $(if $(filter notices-check,$@),--check) "$$tmp/web.md"

fixtures:
	./testdata/gen/fixtures.sh

changelog-draft:
	git cliff --unreleased

release-notes:
	@test -n "$(TAG)" || { echo "usage: make release-notes TAG=vX.Y.Z" >&2; exit 2; }
	@scripts/release-notes.sh "$(TAG)"

release-check:
	goreleaser check

release-snapshot:
	goreleaser release --snapshot --clean

clean:
	rm -rf bin brassyd web/dist/app dist .archive
