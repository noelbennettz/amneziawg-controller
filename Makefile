# Setting SHELL to bash allows bash commands to be executed in recipes.
SHELL = /usr/bin/env bash -o pipefail
.SHELLFLAGS = -ec

##@ General

.PHONY: help
help: ## List all available commands
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage:\n  make \033[36m<target>\033[0m\n"} /^[a-zA-Z_0-9-]+:.*?##/ { printf "  \033[36m%-15s\033[0m %s\n", $$1, $$2 } /^##@/ { printf "\n\033[1m%s\033[0m\n", substr($$0, 5) } ' $(MAKEFILE_LIST)

##@ Build and test

# The build's identity: it goes into the binary through the linker, so /status
# answers with it, and onto the image as labels.
VERSION    ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT     ?= $(shell git rev-parse --short=8 HEAD 2>/dev/null || echo unknown)
BUILD_TIME ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS = -s -w -X main.Version=$(VERSION) -X main.Commit=$(COMMIT) -X main.BuildTime=$(BUILD_TIME)

.PHONY: build
build: ## Build the binary into ./awg-controller
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o awg-controller ./cmd/awg-controller

.PHONY: test
test: ## Run the unit and in-process conformance tests
	go test ./...

.PHONY: fmt
fmt: ## Format every Go file
	gofmt -w cmd internal

.PHONY: vet
vet: ## go vet, plus gofmt's opinion
	go vet ./...
	@out=$$(gofmt -l cmd internal); if [ -n "$$out" ]; then echo "not gofmt'd:"; echo "$$out"; exit 1; fi

.PHONY: licences
licences: ## Check every Go dependency's licence (needs go-licenses)
	scripts/check-licences.sh

.PHONY: check
check: vet test ## Everything CI runs without Docker

##@ Docker

IMAGE ?= amneziawg-controller:local

.PHONY: image
image: ## Build the container image locally
	docker buildx build --load -t $(IMAGE) \
		--build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) --build-arg BUILD_TIME=$(BUILD_TIME) .

.PHONY: run
run: image ## Build the image and run it with the repository's compose file
	IMAGE=$(IMAGE) docker compose up -d
	@docker compose ps

.PHONY: down
down: ## Stop the containers this repository started
	docker compose down

.PHONY: logs
logs: ## Follow the controller's log
	docker compose logs -f app

##@ End to end

# The conformance run: the real image, a scripted installation from
# internal/harness compiled as a test, and the negative cases from CONTRACT.md.
# Docker only, no outside network: the installation is a client of this service,
# and the wire is what is under test.
.PHONY: e2e
e2e: ## Run the conformance suite against the built image
	scripts/e2e.sh

.PHONY: clean
clean: ## Remove the built binary
	rm -f awg-controller
