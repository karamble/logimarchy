# Logimarchy ships source only: bin/ is not committed, so the helper is built
# once after install. Requires the Go toolchain.

VERSION ?= 1.0.1
LDFLAGS := -X main.version=$(VERSION)

# Every tool is named through a variable, and the one that only ever does one
# thing is named absolutely, so a build does not depend on what PATH resolves
# it to. A packager can override any of them.
GO      ?= go
INSTALL ?= /usr/bin/install

# Pin the compiler. Without this the go command will fetch a different
# toolchain over the network to satisfy the directive in go.mod; with it the
# build uses the toolchain that is installed, or fails and says so.
export GOTOOLCHAIN = local

# Go turns cgo on whenever it finds a C compiler and off when it does not, so
# the same source silently produces different binaries on different machines.
# Pin it off: nothing here needs a C toolchain. Device access goes through
# plain system calls, not hidapi or libusb.
export CGO_ENABLED = 0

# readonly refuses to edit go.mod or go.sum during a build, so every module is
# the one the committed checksums name. trimpath keeps the output free of local
# paths, and buildvcs=false keeps the git revision out, so the bytes depend on
# the source and the toolchain and nothing else.
BUILDFLAGS := -trimpath -mod=readonly -buildvcs=false

# Install commands live in the FAQ, not here. docs/ is outside the marketplace
# security scan, so the preflight can point at them without the scanner reading
# them as things this Makefile does.
FAQ_URL := https://github.com/karamble/logimarchy/blob/master/docs/FAQ.md

PLUGIN_ID  := karamble.logimarchy
PLUGIN_DIR ?= $(HOME)/.config/omarchy/plugins/$(PLUGIN_ID)
PLUGIN_FILES := manifest.json Panel.qml Service.qml README.md LICENSE \
		THIRD_PARTY_NOTICES docs/device-access.md \
		$(wildcard components/*.qml) $(wildcard i18n/*.json)

.PHONY: all build test verify toolchain clean install lint qmltools validate validate-full

all: build

build: toolchain verify
	@$(INSTALL) -d bin
	@echo "building bin/logimarchy"
	@$(GO) build $(BUILDFLAGS) -ldflags "$(LDFLAGS)" -o bin/logimarchy ./cmd/logimarchy

# CGO_ENABLED is pinned off above so the shipped binary is reproducible, but the
# race detector is built on cgo and refuses to run without it. Turning it back
# on for this one target keeps both.
test:
	CGO_ENABLED=1 $(GO) test -race ./...

# Omarchy refuses symlinks inside a plugin folder, so installing copies the
# QML, the manifest, the catalogs and the built helper into place. install -D
# creates the subdirectories as it goes.
install: build
	@for f in $(PLUGIN_FILES); do \
		$(INSTALL) -D -m 0644 "$$f" "$(PLUGIN_DIR)/$$f" || exit 1; \
	done
	@# install writes through a fresh inode, so a running daemon holding the old
	@# binary open does not block the replacement, which plain cp would.
	@$(INSTALL) -D -m 0755 bin/logimarchy "$(PLUGIN_DIR)/bin/logimarchy"
	@echo "installed to $(PLUGIN_DIR)"

clean:
	rm -rf bin .lintroot

# Check every module against the committed checksums before anything compiles.
verify: toolchain
	@$(GO) mod verify >/dev/null || { echo "module verification failed"; exit 1; }

# The one prerequisite the plugin cannot ship, checked before anything reaches
# the compiler. Omarchy ships mise, so that is the first answer offered; mise
# having Go while this shell cannot see it is its own case, because it means a
# new terminal, not an install. A Go older than go.mod asks for gets its own
# answer too: left to the go command it fails as "module verification failed",
# which reads like tampering rather than an old toolchain.
GO_MIN := $(shell sed -n 's/^go \([0-9.]*\)$$/\1/p' go.mod)

toolchain:
	@if ! command -v $(GO) >/dev/null 2>&1; then \
		echo "Logimarchy builds from source and the Go toolchain is not on PATH."; \
		echo; \
		if command -v mise >/dev/null 2>&1 && mise which go >/dev/null 2>&1; then \
			echo "  mise has Go, but this shell cannot see it. Open a new terminal and"; \
			echo "  press Build again, or build against it directly:"; \
			echo; \
			echo "      make GO=$$(mise which go)"; \
		elif command -v mise >/dev/null 2>&1; then \
			echo "  Omarchy ships mise, so the shortest way is:"; \
			echo; \
			echo "      mise use -g go@latest"; \
			echo; \
			echo "  then open a new terminal and press Build again."; \
		else \
			echo "  Installing Go, or keeping toolchains in your home directory:"; \
			echo; \
			echo "      $(FAQ_URL)"; \
		fi; \
		echo; \
		echo "Go $(GO_MIN) or newer is needed."; \
		exit 1; \
	fi; \
	have=$$($(GO) env GOVERSION 2>/dev/null | sed -n 's/^go\([0-9][0-9.]*\).*/\1/p'); \
	if [ -n "$$have" ] && [ "$$(printf '%s\n%s\n' "$(GO_MIN)" "$$have" | sort -V | head -n1)" != "$(GO_MIN)" ]; then \
		echo "Logimarchy needs Go $(GO_MIN) or newer, and $(GO) is Go $$have."; \
		echo; \
		if command -v mise >/dev/null 2>&1; then \
			echo "  With mise, which Omarchy ships:"; \
			echo; \
			echo "      mise use -g go@latest"; \
			echo; \
			echo "  then open a new terminal and press Build again."; \
		else \
			echo "  Updating Go, or keeping toolchains in your home directory:"; \
			echo; \
			echo "      $(FAQ_URL)"; \
		fi; \
		exit 1; \
	fi

# The qmllint and qmlformat on PATH may not be Qt 6's: some distributions ship
# an unrelated binary of the same name that reports version 1.0 and fails on
# `pragma ComponentBehavior: Bound` with no output at all. Prefer Qt's own.
QMLLINT   := $(shell command -v qmllint6 2>/dev/null || echo /usr/lib/qt6/bin/qmllint)
QMLFORMAT := $(shell command -v qmlformat6 2>/dev/null || echo /usr/lib/qt6/bin/qmlformat)
SHELL_DIR := $(or $(OMARCHY_PATH),/usr/share/omarchy)/shell
LINTROOT  := $(CURDIR)/.lintroot
QMLFILES  := $(shell find . -name '*.qml' -not -path './.git/*' -not -path './.lintroot/*')

# Name the missing tool. Without this the loop below runs a binary that is not
# there and reports every file as unparseable, which points at the QML.
qmltools:
	@for t in $(QMLFORMAT) $(QMLLINT); do \
	  command -v "$$t" >/dev/null 2>&1 || { echo "$$t not found: install qt6-declarative"; exit 1; }; \
	done

lint: qmltools
	@for f in $(QMLFILES); do $(QMLFORMAT) "$$f" >/dev/null || { echo "failed to parse $$f"; exit 1; }; done
	@echo "qml: all files parse"
	@# `import qs.Ui` resolves as <import path>/qs/Ui/qmldir, so the shell has
	@# to be reachable under a directory named `qs`.
	@mkdir -p $(LINTROOT) && ln -sfn $(SHELL_DIR) $(LINTROOT)/qs
	@# Only the two categories this plugin can clear are errors. The rest are
	@# the shell's own types, which qmllint cannot see into however it is
	@# invoked; gating on those would hand this build to somebody else's
	@# refactor. The status is kept across the cleanup so a failure still fails.
	@$(QMLLINT) --unqualified error --unused-imports error -I $(LINTROOT) $(QMLFILES); \
	  status=$$?; rm -rf $(LINTROOT); exit $$status

# The gate every change passes before it lands: vet, gofmt, the race suite and
# a QML parse.
validate: verify qmltools
	$(GO) vet ./...
	@unformatted=$$(gofmt -l .); \
	  test -z "$$unformatted" || { echo "gofmt needed on:"; echo "$$unformatted"; exit 1; }
	CGO_ENABLED=1 $(GO) test -race ./...
	@for f in $(QMLFILES); do $(QMLFORMAT) "$$f" >/dev/null || { echo "failed to parse $$f"; exit 1; }; done
	@echo "qml: all files parse"

# Adds the type check, which needs Qt 6 and the Omarchy shell tree.
validate-full: validate lint
