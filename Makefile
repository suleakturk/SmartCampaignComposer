# Smart Campaign Composer — developer entry points.
#
# Every target works with only Docker installed: when a local Go toolchain,
# golangci-lint or a recent enough Node.js is missing, the same pinned
# versions run inside containers instead.

SHELL := /bin/bash
.DEFAULT_GOAL := help

GO_VERSION            := 1.27
NODE_MAJOR            := 22
GOLANGCI_LINT_VERSION := v2.15.0

GO_IMAGE            := golang:$(GO_VERSION)
NODE_IMAGE          := node:$(NODE_MAJOR)-alpine
GOLANGCI_LINT_IMAGE := golangci/golangci-lint:$(GOLANGCI_LINT_VERSION)

ROOT := $(CURDIR)

# ── Toolchain selection ────────────────────────────────────────────────────────
DOCKER_RUN := docker run --rm -v "$(ROOT)":/src -w /src

# Integration tests create throwaway databases on the compose Postgres server.
COMPOSE_NETWORK    := smartcampaigncomposer_default
POSTGRES_HOST_PORT ?= 5432

ifneq ($(shell command -v go 2>/dev/null),)
  GO := go
  TEST_DATABASE_URL ?= postgres://scc:scc@localhost:$(POSTGRES_HOST_PORT)/postgres?sslmode=disable
  GO_INTEGRATION := TEST_DATABASE_URL='$(TEST_DATABASE_URL)' go
else
  GO_DOCKER := $(DOCKER_RUN) -v scc-gomod:/go/pkg/mod -v scc-gobuild:/root/.cache/go-build
  GO := $(GO_DOCKER) $(GO_IMAGE) go
  TEST_DATABASE_URL ?= postgres://scc:scc@postgres:5432/postgres?sslmode=disable
  GO_INTEGRATION := $(GO_DOCKER) --network $(COMPOSE_NETWORK) -e TEST_DATABASE_URL='$(TEST_DATABASE_URL)' $(GO_IMAGE) go
endif

ifneq ($(shell command -v golangci-lint 2>/dev/null),)
  GOLANGCI_LINT := golangci-lint
else
  GOLANGCI_LINT := $(DOCKER_RUN) -v scc-gomod:/go/pkg/mod -v scc-golangci:/root/.cache $(GOLANGCI_LINT_IMAGE) golangci-lint
endif

# Local Node.js is used only if its major version matches NODE_MAJOR. In the
# container, node_modules lives in a named volume so Linux-native binaries
# never end up in the host checkout.
NODE_LOCAL_MAJOR := $(shell node -p 'process.versions.node.split(".")[0]' 2>/dev/null)
ifeq ($(NODE_LOCAL_MAJOR),$(NODE_MAJOR))
  NPM := cd web && npm
else
  NPM := $(DOCKER_RUN) -v scc-web-node-modules:/src/web/node_modules -w /src/web $(NODE_IMAGE) npm
endif

# ── Help ───────────────────────────────────────────────────────────────────────
.PHONY: help
help: ## List targets
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2}'

.PHONY: toolchain
toolchain: ## Show which toolchain (local or Docker) each tool uses
	@echo "go:            $(firstword $(GO)) $(if $(findstring docker,$(GO)),($(GO_IMAGE)),)"
	@echo "golangci-lint: $(firstword $(GOLANGCI_LINT)) $(if $(findstring docker,$(GOLANGCI_LINT)),($(GOLANGCI_LINT_IMAGE)),)"
	@echo "npm:           $(if $(findstring docker,$(NPM)),docker ($(NODE_IMAGE)),local node $(NODE_LOCAL_MAJOR))"

# ── Aggregate targets ──────────────────────────────────────────────────────────
.PHONY: build test lint check
build: go-build web-build ## Build Go binaries and the frontend
test: test-integration web-test ## Run all tests: Go unit + integration (-race, needs Docker) and frontend
lint: go-lint web-lint ## Run all linters and type checks
check: lint build test compose-config test-inventory ## Everything CI runs

# ── Go ─────────────────────────────────────────────────────────────────────────
.PHONY: go-build go-vet go-lint go-test test-integration db-up go-fmt test-inventory
go-build: ## go build ./...
	$(GO) build ./...

go-vet: ## go vet ./... (including integration-tagged files)
	$(GO) vet -tags integration ./...

go-lint: go-vet ## golangci-lint run
	$(GOLANGCI_LINT) run ./...

go-test: ## Go unit tests only (no database), with -race
	$(GO) test -race -count=1 ./...

db-up: ## Start the compose Postgres and wait until it is healthy
	docker compose up -d --wait postgres

test-integration: db-up ## Go unit + integration tests against the compose Postgres, with -race
	$(GO_INTEGRATION) test -race -count=1 -tags integration ./...

go-fmt: ## gofmt -w on all Go files
	$(GO) fmt ./...

test-inventory: ## List Go packages that have no tests yet (unit or integration)
	@$(GO) list -tags integration -f '{{if and (not .TestGoFiles) (not .XTestGoFiles)}}{{.ImportPath}}{{end}}' ./... \
		| sed '/^$$/d' | scripts/test-inventory.sh

# ── End-to-end ─────────────────────────────────────────────────────────────────
# tests/e2e builds the api, worker and mock-provider binaries (-race) and runs
# them as processes against throwaway databases on the compose Postgres. It
# needs both build tags and is not part of test, lint or check: run it with
# test-e2e (CI has its own job for it).
E2E_TAGS := integration e2e

.PHONY: e2e-lint test-e2e
e2e-lint: ## go vet + golangci-lint on tests/e2e (build tags integration and e2e)
	$(GO) vet -tags '$(E2E_TAGS)' ./tests/e2e/...
	$(GOLANGCI_LINT) run --build-tags integration,e2e ./tests/e2e/...

test-e2e: db-up ## End-to-end tests: real binaries as processes against the compose Postgres (slow)
	$(GO_INTEGRATION) test -race -count=1 -timeout 20m -v -tags '$(E2E_TAGS)' ./tests/e2e/...

# ── Frontend ───────────────────────────────────────────────────────────────────
.PHONY: web-install web-lint web-test web-build
web-install: ## npm ci in web/
	$(NPM) ci --no-audit --no-fund

web-lint: web-install ## eslint + vue-tsc
	$(NPM) run lint
	$(NPM) run typecheck

web-test: web-install ## vitest run
	$(NPM) run test

web-build: web-install ## vite build
	$(NPM) run build

# ── Docker Compose ─────────────────────────────────────────────────────────────
.PHONY: up down logs compose-config images
up: ## docker compose up --build
	docker compose up --build

down: ## docker compose down -v
	docker compose down -v

logs: ## Follow compose logs
	docker compose logs -f

compose-config: ## Validate docker-compose.yml
	docker compose config --quiet

images: ## Build all service images
	docker compose build
