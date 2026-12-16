#!/usr/bin/make -f

BRANCH := $(shell git rev-parse --abbrev-ref HEAD)
COMMIT := $(shell git log -1 --format='%H')

ifeq (,$(VERSION))
  VERSION := $(shell git describe --exact-match 2>/dev/null)
  ifeq (,$(VERSION))
    VERSION := $(BRANCH)-$(COMMIT)
  endif
endif

LEDGER_ENABLED ?= true
TM_VERSION := $(shell go list -m github.com/cometbft/cometbft | sed 's:.* ::')
BUILDDIR ?= $(CURDIR)/build
HERMES ?= $(CURDIR)/build/hermes/hermes

GO_SYSTEM_VERSION = $(shell go env GOVERSION | sed 's/^go//')
REQUIRE_GO_VERSION = 1.27.5

export GO111MODULE = on

###############################################################################
###                               Build Tags                                ###
###############################################################################

build_tags = netgo
ifeq ($(LEDGER_ENABLED),true)
  ifeq ($(OS),Windows_NT)
    GCCEXE = $(shell where gcc.exe 2> NUL)
    ifeq ($(GCCEXE),)
      $(error gcc.exe not installed for ledger support, please install or set LEDGER_ENABLED=false)
    else
      build_tags += ledger
    endif
  else
    UNAME_S = $(shell uname -s)
    ifeq ($(UNAME_S),OpenBSD)
      $(warning OpenBSD detected, disabling ledger support (https://github.com/cosmos/cosmos-sdk/issues/1988))
    else
      GCC = $(shell command -v gcc 2> /dev/null)
      ifeq ($(GCC),)
        $(error gcc not installed for ledger support, please install or set LEDGER_ENABLED=false)
      else
        build_tags += ledger
      endif
    endif
  endif
endif

build_tags += $(BUILD_TAGS)
build_tags := $(strip $(build_tags))

whitespace :=
whitespace := $(whitespace) $(whitespace)
comma := ,
build_tags_comma_sep := $(subst $(whitespace),$(comma),$(build_tags))

###############################################################################
###                              Linker Flags                               ###
###############################################################################

ldflags = -X github.com/cosmos/cosmos-sdk/version.Name=structs \
		  -X github.com/cosmos/cosmos-sdk/version.AppName=structsd \
		  -X github.com/cosmos/cosmos-sdk/version.Version=$(VERSION) \
		  -X github.com/cosmos/cosmos-sdk/version.Commit=$(COMMIT) \
		  -X "github.com/cosmos/cosmos-sdk/version.BuildTags=$(build_tags_comma_sep)" \
		  -X github.com/cometbft/cometbft/version.TMCoreSemVer=$(TM_VERSION)

ifeq ($(LINK_STATICALLY),true)
  ldflags += -linkmode=external -extldflags "-Wl,-z,muldefs -static"
endif
ldflags += -w -s
ldflags += $(LDFLAGS)
ldflags := $(strip $(ldflags))

BUILD_FLAGS := -tags "$(build_tags)" -ldflags '$(ldflags)' -trimpath

###############################################################################
###                                  Help                                   ###
###############################################################################

.DEFAULT_GOAL := help
help:
	@echo "Structs Chain Makefile"
	@echo ""
	@echo "Usage:  make [target]"
	@echo ""
	@echo "Build:"
	@echo "  build                Build structsd for current platform"
	@echo "  install              Install structsd to GOPATH/bin"
	@echo "  build-all            Build for all supported platforms"
	@echo "  build-linux-amd64    Cross-compile for linux/amd64"
	@echo "  build-linux-arm64    Cross-compile for linux/arm64"
	@echo "  build-darwin-amd64   Cross-compile for darwin/amd64 (Intel Mac)"
	@echo "  build-darwin-arm64   Cross-compile for darwin/arm64 (Apple Silicon)"
	@echo "  build-windows-amd64  Cross-compile for windows/amd64"
	@echo "  clean                Remove build artifacts"
	@echo ""
	@echo "Unicode:"
	@echo "  check_unicode        Compare this toolchain's Unicode version to the pinned one"
	@echo "  unicode-tables       Regenerate the pinned tables (consensus-breaking)"
	@echo ""
	@echo "Proto:"
	@echo "  proto-all            Format, lint, and generate all proto outputs"
	@echo "  proto-gen            Generate Go protobuf files (gogo + pulsar)"
	@echo "  proto-gen-ts         Generate TypeScript proto bindings"
	@echo "  proto-swagger        Generate OpenAPI/Swagger spec"
	@echo "  proto-format         Format .proto files"
	@echo "  proto-lint           Lint .proto files"
	@echo ""
	@echo "Test:"
	@echo "  test                 Run all tests"
	@echo "  test-unit            Run Go package tests with timeout and norace tag"
	@echo "  test-race            Run tests with race detector"
	@echo "  test-cover           Run tests with coverage report"
	@echo "  test-integration     Run live-chain tests (optional TEST_CHAIN_FLAGS)"
	@echo "  build-hermes         Build and test the pinned Hermes detector"
	@echo "  build-cosmovisor     Build the isolated upgrade supervisor"
	@echo "  test-cosmovisor      Verify the operator module and local switch fixtures"
	@echo "  test-ibc-recovery    Run signed evidence tests and the two-node Hermes rehearsal"
	@echo "  test-ante-regression Replay incident 2026-05 ante shape (needs PLAYER_KEY + struct IDs)"
	@echo ""
	@echo "Lint:"
	@echo "  lint                 Run golangci-lint"
	@echo "  lint-fix             Run golangci-lint with auto-fix"
	@echo "  format               Format Go source files"
	@echo ""
	@echo "Dev:"
	@echo "  serve                Start chain via Ignite CLI"
	@echo "  serve-reset          Start chain via Ignite CLI (reset state)"
	@echo "  serve-reset-verbose  Start chain via Ignite CLI (reset + verbose)"
	@echo ""
	@echo "Release:"
	@echo "  release-dry-run      Test release locally (no publish)"
	@echo "  release              Create a release (requires GITHUB_TOKEN)"
	@echo ""
	@echo "Misc:"
	@echo "  go.sum               Verify and tidy Go dependencies"

###############################################################################
###                                 Build                                   ###
###############################################################################

check_version:
	@awk -v actual='$(GO_SYSTEM_VERSION)' -v required='$(REQUIRE_GO_VERSION)' 'BEGIN { \
		if (actual !~ /^[0-9]+\.[0-9]+\.[0-9]+$$/) exit 1; \
		split(actual, a, "."); split(required, r, "."); \
		for (i = 1; i <= 3; i++) { if (a[i]+0 > r[i]+0) exit 0; if (a[i]+0 < r[i]+0) exit 1 } \
	}' || { echo "ERROR: Go version $(REQUIRE_GO_VERSION)+ is required (found $(GO_SYSTEM_VERSION))"; exit 1; }

all: build lint test

build: check_version go.sum
	@mkdir -p $(BUILDDIR)
	go build -mod=readonly $(BUILD_FLAGS) -o $(BUILDDIR)/structsd ./cmd/structsd
	@echo "Built: $(BUILDDIR)/structsd"

install: check_version go.sum
	go install -mod=readonly $(BUILD_FLAGS) ./cmd/structsd
	@echo "Installed: structsd"

clean:
	rm -rf $(BUILDDIR)/

###############################################################################
###                            Unicode Tables                               ###
###############################################################################

# The chain's accepted character set for names and pfps is fixed by the
# checked-in Unicode 15.0.0 tables in x/structs/types/unicode_tables.go, not by
# the Unicode tables of whichever toolchain builds the binary. See AGENTS.md.
#
# Neither target is wired into build, and unicode-tables must not be run to make
# a test pass: regenerating the tables changes which names the chain accepts and
# is a consensus-breaking change requiring an upgrade handler.

# Reports whether this toolchain still ships the pinned Unicode version.
# A mismatch does not affect consensus -- the binary uses the checked-in tables
# either way -- it only means TestPinnedTablesMatchToolchain can no longer
# compare them against the standard library and silently skips.
check_unicode:
	@go run ./x/structs/types/internal/maketables -check

# Regenerate the pinned tables. Only correct when deliberately moving the pinned
# Unicode version, on a toolchain shipping the version being moved to.
unicode-tables:
	@cd x/structs/types && go generate ./...
	@echo ""
	@echo "WARNING: the pinned Unicode tables changed. This alters the character set"
	@echo "the chain accepts for names and re-keys the guild name index. It needs an"
	@echo "upgrade handler, a new digest in TestPinnedTablesChecksum, and a bump of"
	@echo "PinnedUnicodeVersion in x/structs/types/unicode_pinned.go."

###############################################################################
###                          Cross-Compilation                              ###
###############################################################################

PLATFORMS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64

build-all: $(foreach p,$(PLATFORMS),build-$(subst /,-,$(p)))
	@echo "All platform builds complete. Artifacts in $(BUILDDIR)/"

define BUILD_PLATFORM
build-$(subst /,-,$(1)): check_version go.sum
	@echo "Building structsd for $(1)..."
	@mkdir -p $(BUILDDIR)
	CGO_ENABLED=0 GOOS=$(word 1,$(subst /, ,$(1))) GOARCH=$(word 2,$(subst /, ,$(1))) \
		go build -mod=readonly $(BUILD_FLAGS) \
		-o $(BUILDDIR)/structsd-$(subst /,-,$(1))$(if $(findstring windows,$(1)),.exe) \
		./cmd/structsd
	@echo "Built: $(BUILDDIR)/structsd-$(subst /,-,$(1))$(if $(findstring windows,$(1)),.exe)"
endef
$(foreach p,$(PLATFORMS),$(eval $(call BUILD_PLATFORM,$(p))))

###############################################################################
###                             Dependencies                                ###
###############################################################################

go.sum: go.mod
	@echo "--> Verifying dependencies"
	go mod verify
	go mod tidy
	@echo "--> Downloading dependencies"
	go mod download

###############################################################################
###                               Protobuf                                  ###
###############################################################################

proto-all: proto-format proto-lint proto-gen proto-gen-ts
	@echo "Proto generation complete."

proto-gen:
	@echo "--> Generating Go protobuf files (gogo)..."
	buf generate --template proto/buf.gen.gogo.yaml
	@echo "--> Relocating gogo output to canonical package path..."
	@# gogo emits under a module-name-prefixed path (./structs/x/structs/types)
	@# because the proto go_package is the full module path while out is the repo
	@# root. Move the generated files to their real location and drop the stray
	@# tree. The cosmos module descriptor at ./structs/structs/module is unused
	@# (and does not compile), so it is discarded with the rest of the prefix dir.
	@if [ -d structs/x/structs/types ]; then \
		cp -Rf structs/x/structs/types/. x/structs/types/; \
	fi
	@rm -rf structs
	@echo "--> Generating Go protobuf files (pulsar)..."
	buf generate --template proto/buf.gen.pulsar.yaml

proto-gen-ts:
	@echo "--> Generating TypeScript proto bindings..."
	buf generate --template proto/buf.gen.ts.yaml

proto-swagger:
	@echo "--> Generating OpenAPI/Swagger spec..."
	python3 -B proto/update_openapi.py

proto-format:
	@echo "--> Formatting proto files..."
	buf format -w

proto-lint:
	@echo "--> Linting proto files..."
	buf lint

.PHONY: proto-all proto-gen proto-gen-ts proto-swagger proto-format proto-lint

###############################################################################
###                                 Tests                                   ###
###############################################################################

TEST_PACKAGES := ./...
TEST_CHAIN_FLAGS ?=
# Real-app signed transactions and large state fixtures exceed 15m under -race.
RACE_TIMEOUT ?= 45m

test:
	@echo "--> Running all tests"
	go test -mod=readonly $(TEST_PACKAGES)

test-unit:
	@echo "--> Running Go package tests with timeout and norace tag"
	go test -mod=readonly -timeout=5m -tags='norace' $(TEST_PACKAGES)

test-race:
	@echo "--> Running tests with race detector"
	go test -mod=readonly -timeout=$(RACE_TIMEOUT) -race $(TEST_PACKAGES)

test-cover:
	@echo "--> Running tests with coverage"
	go test -mod=readonly -timeout=5m -tags='norace' \
		-coverprofile=coverage.txt -covermode=atomic $(TEST_PACKAGES)
	@echo "Coverage report: coverage.txt"

test-integration:
	@echo "--> Running integration tests"
	bash tests/test_chain.sh $(TEST_CHAIN_FLAGS)

build-cosmovisor: check_version
	@mkdir -p "$(BUILDDIR)"
	cd tools/cosmovisor && GOWORK=off go build -mod=readonly -trimpath -o "$(abspath $(BUILDDIR))/cosmovisor" cosmossdk.io/tools/cosmovisor/cmd/cosmovisor
	@shasum -a 256 "$(BUILDDIR)/cosmovisor"

test-cosmovisor: check_version
	bash tests/test_cosmovisor.sh

build-hermes:
	bash tools/hermes/build.sh

test-ibc-recovery:
	@mkdir -p "$(BUILDDIR)/ibc-recovery"
	go test -mod=readonly -count=1 ./tools/ibc_monitor
	go test -mod=readonly -count=1 ./app -run '^TestIBCMisbehaviourEvidence$$'
	python3 -B -m unittest discover -s tests -p test_hermes_recovery.py
	python3 -B -m unittest discover -s tests -p test_operator_dependencies.py
	python3 -B tests/run_hermes_recovery.py --hermes "$(HERMES)" --output-root "$(BUILDDIR)/ibc-recovery"

# test-ante-regression: replays the 2026-05 ante incident shape (two
# struct-defense-set msgs in a single tx) against a running chain. Verifies the
# ThrottleDecorator rejects with structs-ante/2020 (ErrDuplicateChargeInTx).
#
# Requires a running chain and live struct IDs (typically produced by
# tests/test_chain.sh phase 1+). Invoke with:
#
#   PLAYER_KEY=player_3 \
#   DEFENDER_STRUCT_ID=5-1702 \
#   PROTECTED_STRUCT_ID_1=5-1657 \
#   PROTECTED_STRUCT_ID_2=5-1658 \
#   make test-ante-regression
test-ante-regression:
	@echo "--> Running ante regression (incident 2026-05)"
	@test -n "$$PLAYER_KEY" || (echo "ERROR: set PLAYER_KEY (and DEFENDER_STRUCT_ID, PROTECTED_STRUCT_ID_1, PROTECTED_STRUCT_ID_2); see tests/ante_regression.sh"; exit 2)
	bash tests/ante_regression.sh

.PHONY: test test-unit test-race test-cover test-integration build-cosmovisor test-cosmovisor build-hermes test-ibc-recovery test-ante-regression

###############################################################################
###                            Linting & Format                             ###
###############################################################################

golangci_version = v2.1.6

lint:
	@echo "--> Running linter"
	@go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(golangci_version)
	golangci-lint run --timeout=10m

lint-fix:
	@echo "--> Running linter with auto-fix"
	@go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(golangci_version)
	golangci-lint run --fix --issues-exit-code=0

format:
	@echo "--> Formatting Go source files"
	@go install mvdan.cc/gofumpt@latest
	find . -name '*.go' -type f \
		-not -path "./vendor/*" \
		-not -path "./.git/*" \
		-not -name "*.pb.go" \
		-not -name "*.pb.gw.go" \
		-not -name "*.pulsar.go" \
		| xargs gofumpt -w -l

.PHONY: lint lint-fix format

###############################################################################
###                          Local Development                              ###
###############################################################################

serve:
	ignite chain serve

serve-reset:
	ignite chain serve --reset-once

serve-reset-verbose:
	ignite chain serve --reset-once --verbose

.PHONY: serve serve-reset serve-reset-verbose

###############################################################################
###                                Release                                  ###
###############################################################################

release-dry-run:
	@echo "--> Running release dry run..."
	TM_VERSION=$(TM_VERSION) goreleaser release --snapshot --clean
	@echo "Dry run complete. Artifacts in dist/"

ifdef GITHUB_TOKEN
release:
	@echo "--> Creating release..."
	TM_VERSION=$(TM_VERSION) goreleaser release --clean
else
release:
	@echo "Error: GITHUB_TOKEN is not set."
	@echo "Usage: GITHUB_TOKEN=<token> make release"
	@echo ""
	@echo "Or push a tag to trigger the GitHub Actions release workflow:"
	@echo "  git tag v1.0.0 && git push origin v1.0.0"
	@exit 1
endif

.PHONY: release release-dry-run

###############################################################################
###                              Phony Targets                              ###
###############################################################################

.PHONY: all build install clean check_version check_unicode unicode-tables help go.sum build-all
