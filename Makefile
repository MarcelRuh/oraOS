# oraOS – zentrale Befehle für Build, Tests, Test-VM und (später) ISO.
# `make` ohne Ziel zeigt die Hilfe.

SHELL        := /bin/bash
.SHELLFLAGS  := -eu -o pipefail -c
.DEFAULT_GOAL := help

# --- Versionen -----------------------------------------------------------------
VERSION    ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo 0.0.0-dev)
COMMIT     ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

# --- Pfade -----------------------------------------------------------------------
BUILD_DIR  := build
DIST_DIR   := dist
BACKEND    := backend
VM_SCRIPT  := scripts/vm/oraos-testvm.sh

# orad wird immer als statisches Linux-amd64-Binary gebaut (Zielsystem: Debian 13).
GO         ?= go
GOFLAGS    := -trimpath
LDFLAGS    := -s -w \
	-X oraos/internal/version.Version=$(VERSION) \
	-X oraos/internal/version.Commit=$(COMMIT) \
	-X oraos/internal/version.BuildDate=$(BUILD_DATE)

DISK       ?=
REPO       ?=

# Race-Detector braucht cgo, den von Go konfigurierten C-Compiler (go env CC)
# und eine unterstützte Plattform; sonst laufen die Tests ohne ihn.
# (Die öffnende Klammer im case-Muster hält die Klammern für make im Gleichgewicht.)
RACE       := $(shell cc="$$($(GO) env CC 2>/dev/null)"; \
	[ "$$($(GO) env CGO_ENABLED 2>/dev/null)" = 1 ] && command -v "$${cc%% *}" >/dev/null 2>&1 && \
	case "$$($(GO) env GOOS)/$$($(GO) env GOARCH)" in \
	(linux/amd64|linux/arm64|linux/ppc64le|linux/s390x|darwin/amd64|darwin/arm64|freebsd/amd64|netbsd/amd64|windows/amd64) echo -race;; \
	esac)

.PHONY: help
help: ## Diese Hilfe anzeigen
	@echo "oraOS – verfügbare Befehle:"
	@grep -hE '^[a-zA-Z0-9_-]+:.*?## ' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2}'
	@echo
	@echo "Beispiele:  make build   |   make test   |   make vm-create && make vm-start"

# --- Backend ---------------------------------------------------------------------
.PHONY: build
build: check-go ## orad bauen (build/orad, linux/amd64, statisch)
	@mkdir -p $(BUILD_DIR)
	cd $(BACKEND) && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
		$(GO) build $(GOFLAGS) -ldflags "$(LDFLAGS)" -o ../$(BUILD_DIR)/orad ./cmd/orad
	@echo "→ $(BUILD_DIR)/orad ($(VERSION))"

.PHONY: run
run: check-go ## orad lokal im Entwicklungsmodus starten (http://127.0.0.1:8080)
	@mkdir -p $(BUILD_DIR)/dev-data
	cd $(BACKEND) && $(GO) run ./cmd/orad -dev -listen 127.0.0.1:8080 -tls=false -redirect= \
		-data-dir "$(CURDIR)/$(BUILD_DIR)/dev-data" -log-level debug

# --- Tests & Prüfungen -------------------------------------------------------------
.PHONY: test
test: test-go test-qmp lint ## Alle Tests und Prüfungen ausführen

.PHONY: test-go
test-go: check-go ## Go-Unit-Tests (mit Race-Detector, falls verfügbar)
	cd $(BACKEND) && $(GO) test $(RACE) -count=1 ./...

.PHONY: test-qmp
test-qmp: check-go ## Laufende VMs sichern (mit QEMU, falls installiert)
	cd $(BACKEND) && $(GO) test -tags integration -count=1 -run '^TestLiveBackup' ./internal/vms

.PHONY: test-integration itest-image itest-clean
test-integration: check-go ## Integrationstest mit echtem ZFS in Wegwerf-VM (QEMU, auch ohne KVM)
	scripts/vm/oraos-itest.sh run

itest-image: ## Gast-Image für den Integrationstest bauen (einmalig, braucht sudo + mmdebstrap)
	scripts/vm/oraos-itest.sh image

itest-clean: ## Arbeitsordner des Integrationstests löschen
	scripts/vm/oraos-itest.sh clean

.PHONY: lint
lint: lint-go lint-shell lint-catalog ## Code-Prüfungen (gofmt, go vet, Regel 6, shellcheck, Katalog)

.PHONY: lint-go
lint-go: check-go
	@cd $(BACKEND) && unformatted="$$(gofmt -l .)"; \
		if [ -n "$$unformatted" ]; then echo "Nicht formatiert (gofmt -w):"; echo "$$unformatted"; exit 1; fi
	cd $(BACKEND) && $(GO) vet ./...
	@# Sicherheitsregel 6 (Syntaxbaum-Prüfung, siehe internal/rules/rule6.go):
	@# Prozesse startet nur internal/sysexec, und nirgends wird eine Shell aufgerufen.
	cd $(BACKEND) && $(GO) test -count=1 -run Rule6 ./internal/rules/

.PHONY: lint-catalog
lint-catalog: ## App-Katalog gegen catalog/schema/app.schema.json prüfen
	python3 -I scripts/dev/check-catalog.py

.PHONY: lint-shell
lint-shell: ## Shell-Skripte mit shellcheck prüfen
	@if ! command -v shellcheck >/dev/null; then \
		echo "Hinweis: shellcheck fehlt (sudo apt-get install shellcheck) – Prüfung übersprungen."; exit 0; fi; \
	files="$$(find scripts installer packaging tests -type f -name '*.sh' 2>/dev/null) \
		packaging/deb/postinst packaging/deb/prerm packaging/deb/postrm packaging/update/oraos-update packaging/network/oraos-network packaging/vm/oraos-vm packaging/vm/oraos-vm-net \
		$$(find installer/live-build/config/hooks -type f -name '*.hook.*' 2>/dev/null)"; \
	if [ -n "$$files" ]; then echo "shellcheck: $$(echo $$files | wc -w) Datei(en)"; shellcheck -x $$files; fi

.PHONY: fmt
fmt: check-go ## Go-Code formatieren
	cd $(BACKEND) && gofmt -w .

# --- Test-VM (QEMU/KVM, Linux-Host) ------------------------------------------------
# Windows/Hyper-V: scripts/vm/oraos-testvm.ps1 (siehe scripts/vm/README.md).
.PHONY: vm-create vm-start vm-stop vm-status vm-ssh vm-destroy vm-reset-disks vm-fail-disk vm-replace-disk
vm-create: ## Test-VM anlegen (1 Systemplatte + 5 Datenplatten)
	$(VM_SCRIPT) create
vm-start: ## Test-VM starten
	$(VM_SCRIPT) start
vm-stop: ## Test-VM herunterfahren
	$(VM_SCRIPT) stop
vm-status: ## Zustand der Test-VM anzeigen
	$(VM_SCRIPT) status
vm-ssh: ## Per SSH in die Test-VM
	$(VM_SCRIPT) ssh
vm-destroy: ## Test-VM komplett löschen (mit Rückfrage)
	$(VM_SCRIPT) destroy
vm-reset-disks: ## Alle Datenplatten leer neu anlegen (VM muss aus sein)
	$(VM_SCRIPT) reset-disks
vm-fail-disk: ## Plattenausfall simulieren: make vm-fail-disk DISK=3
	@test -n "$(DISK)" || { echo "Bitte DISK=<1-5> angeben, z. B. make vm-fail-disk DISK=3"; exit 2; }
	$(VM_SCRIPT) fail-disk $(DISK)
vm-replace-disk: ## Neue leere Platte einstecken: make vm-replace-disk DISK=3
	@test -n "$(DISK)" || { echo "Bitte DISK=<1-5> angeben, z. B. make vm-replace-disk DISK=3"; exit 2; }
	$(VM_SCRIPT) replace-disk $(DISK)

# --- Paket & Release ---------------------------------------------------------------
.PHONY: deb
deb: web build ## Debian-Paket bauen (inkl. Weboberfläche): make deb VERSION=0.1.0 → dist/oraos_0.1.0_amd64.deb
	packaging/deb/build-deb.sh "$(VERSION)" "$(BUILD_DIR)/orad" "$(DIST_DIR)"

.PHONY: install-script
install-script: ## Installationsskript für ein Release: make install-script REPO=owner/name
	@test -n "$(REPO)" || { echo "Bitte REPO=<owner/name> angeben, z. B. make install-script REPO=beispiel/oraos"; exit 2; }
	installer/netinstall/render.sh "$(REPO)" "$(DIST_DIR)"

.PHONY: iso
iso: ## Installations-ISO bauen (sudo, live-build, ~8 GB frei, Internet): make iso VERSION=0.1.0
	@deb="$(DIST_DIR)/oraos_$(VERSION)_amd64.deb"; test -f "$$deb" || { echo "Paket fehlt: $$deb (erst make deb VERSION=…)"; exit 2; }; \
	sudo installer/live-build/build-iso.sh "$$deb" "$(DIST_DIR)"

.PHONY: test-package
test-package: ## Paket + Installer im Debian-13-Chroot testen (sudo, mmdebstrap): make test-package VERSION=0.1.0
	@deb="$(DIST_DIR)/oraos_$(VERSION)_amd64.deb"; test -f "$$deb" || { echo "Paket fehlt: $$deb (erst make deb VERSION=…)"; exit 2; }; \
	sudo tests/package/chroot-test.sh "$$deb"

# --- Weboberfläche -----------------------------------------------------------------
WEB_DIST := $(BACKEND)/internal/webui/dist

.PHONY: web web-deps web-lint web-dev
web-deps:
	@command -v npm >/dev/null || { echo "Node.js/npm fehlt (≥ 20). Debian: sudo apt-get install nodejs npm"; exit 1; }
	@if [ ! -d web/node_modules ]; then cd web && npm ci --no-audit --no-fund; fi

web: web-deps ## Weboberfläche bauen und für orad einbetten (web/ → internal/webui/dist)
	cd web && npm run build
	@find $(WEB_DIST) -mindepth 1 ! -name .gitignore ! -name .gitkeep -delete
	cp -r web/dist/. $(WEB_DIST)/
	@echo "→ Weboberfläche eingebettet ($(WEB_DIST))"

web-lint: web-deps ## Weboberfläche prüfen (ESLint, TypeScript und Tests)
	cd web && npm run lint && npm run typecheck && npm test

web-dev: web-deps ## Vite-Entwicklungsserver (Proxy auf orad unter 127.0.0.1:8080)
	cd web && npm run dev

# --- Sonstiges ---------------------------------------------------------------------
.PHONY: clean
clean: ## Build-Ergebnisse löschen
	rm -rf $(BUILD_DIR) $(DIST_DIR)

.PHONY: check-go
check-go:
	@command -v $(GO) >/dev/null || { echo "Go fehlt. Debian: sudo apt-get install golang-go (≥ 1.26.0)"; exit 1; }
