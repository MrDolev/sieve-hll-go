APP_NAME := sieve-hll-go
BIN_DIR  := bin
CMD_DIR  := ./cmd
MAIN_PKG := $(CMD_DIR)/main.go

GO            := go
GOFLAGS       :=
GOLANGCI_LINT := $(shell go env GOPATH)/bin/golangci-lint
GOSEC         := $(shell go env GOPATH)/bin/gosec

RACE_FLAGS	  := -race

COMPOSE := docker compose

ENV_FILE    := .env
ENV_EXAMPLE := .env.example

# Loads config for recipes that run the Go binary directly (not via
# docker compose, which handles its own env_file loading natively).
#
# This uses real shell sourcing, NOT `make -include`. `-include` does
# naive textual parsing and will NOT strip quotes -- a line like
# REDIS_ADDR="redis:6379" in your .env ends up as the literal value
# `"redis:6379"` (quotes included), which breaks hostname resolution.
# Sourcing with `.` parses the file the way a real shell would.
#
# Precedence: .env.example provides defaults, .env overlays on top
# (sourced second, so it wins on any key present in both).
LOAD_ENV = set -a; \
	[ -f $(ENV_EXAMPLE) ] && . ./$(ENV_EXAMPLE); \
	[ -f $(ENV_FILE) ] && . ./$(ENV_FILE); \
	set +a;

.PHONY: all build bin test test-race lint security validate clean run tools env \
        local-up local-down local-logs local-run local-test local-load-test \
        integration-up integration-down integration-test integration-test-container \
        dev-build dev-up dev-down dev-logs compose-build compose-up compose-down compose-logs compose-redis-cli compose-load-test compose-deploy \
        stage-build stage-up stage-down stage-logs stage-redis-cli stage-load-test \
        clients-up clients-down load-test cidr-test

all: validate build

## Create .env from .env.example if it doesn't exist yet (never overwrites)
env:
	@if [ ! -f $(ENV_FILE) ]; then \
		if [ ! -f $(ENV_EXAMPLE) ]; then \
			echo "$(ENV_EXAMPLE) not found, cannot bootstrap $(ENV_FILE)"; \
			exit 1; \
		fi; \
		cp $(ENV_EXAMPLE) $(ENV_FILE); \
		echo "Created $(ENV_FILE) from $(ENV_EXAMPLE) -- review/edit values before use."; \
	else \
		echo "$(ENV_FILE) already exists, leaving it untouched."; \
	fi

## ---- Build & test (no environment attached) ---------------------------

## Compile the code (check it builds, no binary output)
build:
	$(GO) build $(GOFLAGS) -o /dev/null ./...

## Generate the binary into bin/
bin:
	mkdir -p $(BIN_DIR)
	$(GO) build $(GOFLAGS) -o $(BIN_DIR)/$(APP_NAME) $(MAIN_PKG)

## Run unit tests (no external dependencies required)
test:
	$(GO) test $(GOFLAGS) -v ./...

test-race:
	$(GO) test $(RACE_FLAGS) -v ./...

## Run static analysis / linting (golangci-lint)
lint:
	@if [ ! -x "$(GOLANGCI_LINT)" ]; then \
		echo "golangci-lint not found, installing..."; \
		$(GO) install github.com/golangci/golangci-lint/cmd/golangci-lint@latest; \
	fi
	$(GOLANGCI_LINT) run ./...

## Run security scan (gosec) + Go's built-in vulnerability check
security:
	@if [ ! -x "$(GOSEC)" ]; then \
		echo "gosec not found, installing..."; \
		$(GO) install github.com/securego/gosec/v2/cmd/gosec@latest; \
	fi
	$(GOSEC) ./...
	$(GO) vet ./...

## Install lint/security tools upfront
tools:
	$(GO) install github.com/golangci/golangci-lint/cmd/golangci-lint@latest
	$(GO) install github.com/securego/gosec/v2/cmd/gosec@latest

## Run lint, security, and unit tests together (use before build/release)
validate: lint security test

## Remove build artifacts
clean:
	rm -rf $(BIN_DIR)

## Alias: build the binary and run it (loads .env/.env.example via real shell sourcing)
run: env bin
	@$(LOAD_ENV) ./$(BIN_DIR)/$(APP_NAME)

## ================= LOCAL: Redis only, compile/run Go directly =================
## Use this while writing/testing code -- no app container, fastest loop.

LOCAL_COMPOSE := docker-compose.redis.yaml
LOCAL_PROJECT := sieve-hll-go-local

## Start local Redis (reads .env.example, overlaid by .env if present)
local-up: env
	$(COMPOSE) -p $(LOCAL_PROJECT) -f $(LOCAL_COMPOSE) up -d

## Stop local Redis
local-down:
	$(COMPOSE) -p $(LOCAL_PROJECT) -f $(LOCAL_COMPOSE) down -v

## Tail local Redis logs
local-logs:
	$(COMPOSE) -p $(LOCAL_PROJECT) -f $(LOCAL_COMPOSE) logs -f

## Build the binary and run it against local Redis (loads .env/.env.example)
local-run: local-up bin
	@$(LOAD_ENV) ./$(BIN_DIR)/$(APP_NAME)

## Unit tests only, no containers required
local-test: test

## Redis cli access
local-redis-cli:
	$(COMPOSE) -p $(LOCAL_PROJECT) exec -it redis redis-cli

## Simulate curl clients against the locally-running (non-containerized)
## binary from `local-run`. No Docker involved on the client side either --
## just curl loops on the host. Run `make local-run` in another terminal first.
local-load-test:
	@$(LOAD_ENV) ./scripts/load_test.sh http://localhost:8081

## ================= INTEGRATION: Redis + go test -tags=integration =============

INTEGRATION_COMPOSE := docker-compose.test.yml
INTEGRATION_PROJECT := sieve-hll-go-integration

## Start Redis for integration tests
integration-up:
	$(COMPOSE) -p $(INTEGRATION_PROJECT) -f $(INTEGRATION_COMPOSE) up -d redis-test

## Stop the integration Redis instance
integration-down:
	$(COMPOSE) -p $(INTEGRATION_PROJECT) -f $(INTEGRATION_COMPOSE) down -v

## Bring up Redis, run integration tests from the host against it, tear down
integration-test: integration-up
	@echo "Waiting for redis-test to be healthy..."
	@until [ "$$($(COMPOSE) -p $(INTEGRATION_PROJECT) -f $(INTEGRATION_COMPOSE) ps -q redis-test | xargs docker inspect -f '{{.State.Health.Status}}')" = "healthy" ]; do sleep 1; done
	REDIS_ADDR=localhost:6380 $(GO) test -tags=integration -v ./test/integration/... ; \
	status=$$?; \
	$(MAKE) integration-down; \
	exit $$status

## Run integration tests fully inside Docker (no local Go toolchain needed), then tear down
integration-test-container:
	$(COMPOSE) -p $(INTEGRATION_PROJECT) -f $(INTEGRATION_COMPOSE) run --rm test-runner ; \
	status=$$?; \
	$(COMPOSE) -p $(INTEGRATION_PROJECT) -f $(INTEGRATION_COMPOSE) down -v; \
	exit $$status

## ================= DEV: full local stack (app + redis) =========================

DEV_COMPOSE := docker-compose.yml
DEV_PROJECT := sieve-hll-go-dev

## Build the app image for dev (compiles from source, uses build/Dockerfile)
dev-build:
	./build/build.sh source

## Start app + redis for local dev (reads .env.example, overlaid by .env)
dev-up: env
	$(COMPOSE) -p $(DEV_PROJECT) -f $(DEV_COMPOSE) up -d --build

## Build the app image for local Docker Compose deployment
compose-build:
	./build/build.sh source

## Build and deploy the local Docker Compose stack
compose-up: env
	$(COMPOSE) -p $(DEV_PROJECT) -f $(DEV_COMPOSE) up -d --build

## Stop the local Docker Compose stack
compose-down:
	$(COMPOSE) -p $(DEV_PROJECT) -f $(DEV_COMPOSE) down -v

## Tail the local Docker Compose stack logs
compose-logs:
	$(COMPOSE) -p $(DEV_PROJECT) -f $(DEV_COMPOSE) logs -f redis app

## Run a Redis CLI inside the local Docker Compose stack
compose-redis-cli:
	$(COMPOSE) -p $(DEV_PROJECT) -f $(DEV_COMPOSE) exec -it redis redis-cli

## Run a load test against the local Docker Compose stack
compose-load-test:
	@$(LOAD_ENV) ./scripts/load_test.sh http://localhost:8081

## Alias for compose-based deployment
compose-deploy: compose-up

## Stop the dev stack
dev-down:
	$(COMPOSE) -p $(DEV_PROJECT) -f $(DEV_COMPOSE) down -v

## Tail dev stack logs
dev-logs:
	$(COMPOSE) -p $(DEV_PROJECT) -f $(DEV_COMPOSE) logs -f

## ================= STAGE: isolated staging-like local run =======================
## Same image/services as dev, but separate ports/network/container names so
## it can run alongside dev-up without colliding. Adds an optional .env.stage
## layer on top of .env.example -> .env for stage-only overrides.

STAGE_COMPOSE := -f docker-compose.yml -f docker-compose.stage.yaml
STAGE_PROJECT := sieve-hll-go-stage

## Build the app image for stage (same Dockerfile as dev)
stage-build:
	./build/build.sh source

## Start app + redis for a staging-like local run
stage-up: env
	$(COMPOSE) -p $(STAGE_PROJECT) $(STAGE_COMPOSE) up -d --build

## Stop the stage stack
stage-down:
	$(COMPOSE) -p $(STAGE_PROJECT) $(STAGE_COMPOSE) down -v

## Tail stage stack logs
stage-logs:
	$(COMPOSE) -p $(STAGE_PROJECT) $(STAGE_COMPOSE) logs -f

## Run a Redis CLI inside the stage Docker Compose stack
stage-redis-cli:
	$(COMPOSE) -p $(STAGE_PROJECT) $(STAGE_COMPOSE) exec -it redis redis-cli

## Run a load test against the stage Docker Compose stack
stage-load-test:
	@$(LOAD_ENV) ./scripts/load_test.sh http://localhost:8082

## ---- Multi-client emulation ---------------------------------------------

## Quick host-based emulation: concurrent curl calls, spoofed X-Forwarded-For.
## Works against ANY running instance, containerized or not -- pass the URL:
##   ./scripts/load_test.sh http://localhost:8081   (dev container or local-run)
##   ./scripts/load_test.sh http://localhost:8082   (stage container)
## Pick the fake client IP ranges with IP_CIDR to see which ones CIDR filters:
##   IP_CIDR=192.168.1.0/24,8.8.8.0/24 make load-test
load-test:
	@$(LOAD_ENV) ./scripts/load_test.sh http://localhost:8081

## End-to-end check of the CIDR filter against a running instance
## (`make local-run` or `make compose-up` first). Expectations come from the
## same CIDR value the app loads from .env.example/.env -- restart the app
## after changing it. Override the target with CIDR_TEST_URL=...
CIDR_TEST_URL ?= http://localhost:8081

cidr-test:
	@$(LOAD_ENV) ./scripts/cidr_test.sh $(CIDR_TEST_URL)

## Real multi-container clients with distinct Docker network IPs
## (requires `make dev-up` first)
clients-up:
	$(COMPOSE) -f docker-compose.clients.yml up --build

clients-down:
	$(COMPOSE) -f docker-compose.clients.yml down -v
