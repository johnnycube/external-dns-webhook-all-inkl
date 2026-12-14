# Task-runner contract (https://fleetlint.org/baseline/#task-runner-contract). `make check` is the definition of green.
SHELL := bash
.SHELLFLAGS := -euo pipefail -c
.ONESHELL:
.DEFAULT_GOAL := check-fast
MAIN_BRANCH ?= main
COVER_MIN   ?= 80
PKGS        := ./...
BIN         := bin/external-dns-webhook-allinkl
VERSION     ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
IMAGE       ?= ghcr.io/johnnycube/external-dns-webhook-all-inkl:dev
ENGINE      ?= $(shell command -v podman >/dev/null && echo podman || echo docker)
LICENSES    ?= MIT,Apache-2.0,BSD-2-Clause,BSD-3-Clause,ISC
# The workspace go.work does not list this module; build it on its own.
export GOWORK := off
# Each pin carries a `# renovate:` comment so Renovate bumps it (customManagers:makefileVersions).
# renovate: datasource=go depName=github.com/golangci/golangci-lint/v2
GOLANGCI_VERSION    ?= v2.16.0
# renovate: datasource=go depName=golang.org/x/vuln
GOVULNCHECK_VERSION ?= v1.10.0
# renovate: datasource=go depName=github.com/boumenot/gocover-cobertura
GOCOVER_VERSION     ?= v1.5.0
# renovate: datasource=go depName=github.com/rhysd/actionlint
ACTIONLINT_VERSION  ?= v1.7.12
# renovate: datasource=go depName=github.com/google/go-licenses/v2
GO_LICENSES_VERSION ?= v2.0.1
ACTIONLINT  := go run github.com/rhysd/actionlint/cmd/actionlint@$(ACTIONLINT_VERSION)
# Tools are built with this module's toolchain: golangci-lint refuses code that targets a newer Go than it was built with.
TOOLCHAIN   := $(shell go env GOVERSION)

.PHONY: help tools fmt lint test test-live cover audit build image check-fast check release

help: ## list targets
	@grep -E '^[a-z-]+:.*##' $(MAKEFILE_LIST) | awk -F':.*##' '{printf "  %-12s %s\n", $$1, $$2}'

tools: ## install the pinned Go tools the gates use (gitleaks and diff-cover come from their own installers; actionlint runs via go run)
	GOTOOLCHAIN=$(TOOLCHAIN) go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_VERSION)
	GOTOOLCHAIN=$(TOOLCHAIN) go install golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION)
	GOTOOLCHAIN=$(TOOLCHAIN) go install github.com/boumenot/gocover-cobertura@$(GOCOVER_VERSION)
	GOTOOLCHAIN=$(TOOLCHAIN) go install github.com/google/go-licenses/v2@$(GO_LICENSES_VERSION)

fmt: ## format in place
	golangci-lint fmt

lint: ## format check, linters, vet, workflow lint
	golangci-lint fmt --diff
	golangci-lint run
	go vet $(PKGS)
	go vet -tags live $(PKGS)
	$(ACTIONLINT)

test: ## unit tests with the race detector, shuffled
	go test -race -shuffle=on $(PKGS)

# GOWORK=off: the live test checks the kasapi version in go.mod, the one the image ships.
test-live: ## round-trip real records through a KAS zone (KAS_LOGIN, KAS_PASSWORD or KAS_PASSWORD_FILE; TEST_ZONE_NAME, TEST_RECORD_PREFIX); writes and deletes records
	GOWORK=off go test -tags live -run TestLiveRoundTrip -count=1 -v -timeout 20m ./internal/kasprovider

cover: ## total coverage >= COVER_MIN, plus changed lines >= COVER_MIN when diff-cover is installed
	mkdir -p coverage
	go test -race -coverprofile=coverage/cover.out $(PKGS)
	total=$$(go tool cover -func=coverage/cover.out | awk '/^total:/{sub("%","",$$3); print $$3}')
	echo "total coverage: $$total% (minimum $(COVER_MIN)%)"
	awk -v t="$$total" -v m="$(COVER_MIN)" 'BEGIN{exit !(t >= m)}' || { echo "coverage below $(COVER_MIN)%"; exit 1; }
	if command -v gocover-cobertura >/dev/null && command -v diff-cover >/dev/null; then
	  gocover-cobertura < coverage/cover.out > coverage/cobertura.xml
	  diff-cover coverage/cobertura.xml --compare-branch=origin/$(MAIN_BRANCH) --fail-under=$(COVER_MIN)
	else echo "diff-cover/gocover-cobertura not installed: changed-line gate skipped"; fi

# go-licenses spots stdlib packages by GOROOT; pass the active toolchain's, not the one it was built with
audit: ## vulnerabilities, licenses, tidy module graph, secrets
	govulncheck $(PKGS)
	GOROOT=$$(go env GOROOT) go-licenses check $(PKGS) --allowed_licenses=$(LICENSES)
	go mod tidy -diff
	gitleaks git --no-banner --redact .

build: ## build the webhook binary
	CGO_ENABLED=0 go build -trimpath -ldflags '-s -w -X main.version=$(VERSION)' -o $(BIN) .

image: ## build the container image locally (podman or docker)
	$(ENGINE) build --build-arg VERSION=$(VERSION) -t $(IMAGE) .

check-fast: ## before every commit (< 30 s)
	golangci-lint fmt --diff
	golangci-lint run --new-from-rev=origin/$(MAIN_BRANCH) || golangci-lint run
	go test -short $(PKGS)

check: lint test cover audit build ## definition of green (< 10 min)
	fleetlint check --fail-on error

release: ## on a clean main with a CHANGELOG section for V and after the live test passed (LIVE=passed): check, then sign tag vV (make release V=0.2.0 LIVE=passed); pushing the tag publishes the image and the GitHub Release
	@test -n "$(V)" || { echo "usage: make release V=x.y.z LIVE=passed"; exit 1; }
	@test "$(LIVE)" = passed || { echo "run make test-live against a KAS zone first (README.md), then: make release V=$(V) LIVE=passed"; exit 1; }
	@test -z "$$(git status --porcelain)" || { echo "dirty tree"; exit 1; }
	@test "$$(git branch --show-current)" = "$(MAIN_BRANCH)" || { echo "not on $(MAIN_BRANCH)"; exit 1; }
	@! git rev-parse -q --verify "refs/tags/v$(V)" >/dev/null || { echo "v$(V) exists"; exit 1; }
	@grep -q "^## \[$(V)\]" CHANGELOG.md || { echo "CHANGELOG.md has no section for $(V)"; exit 1; }
	$(MAKE) check
	git tag -s "v$(V)" -m "v$(V)"
	@echo "tagged v$(V); push with: git push origin v$(V) (release.yaml creates the GitHub Release once the image is published)"
