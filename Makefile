.PHONY: lint lint-install test build build-nofuse web web-install docker-build docker-up docker-down docker-save

GOLANGCI_LINT_VERSION ?= v2.15.0
GOLANGCI_LINT ?= $(shell command -v golangci-lint 2>/dev/null || echo "$(shell go env GOPATH)/bin/golangci-lint")

DOCKER_IMAGE ?= litepan-go:dev
DOCKER_PLATFORM ?= linux/amd64
DOCKER_EXPORT ?= dist/$(DOCKER_IMAGE).tar.gz

web-install:
	@cd web && npm ci --allow-remote=root

web:
	@test -d web/node_modules || $(MAKE) web-install
	@cd web && npm run type-check && npm run build

lint: web
	@GOWORK=off "$(GOLANGCI_LINT)" run -c .golangci.yml ./...

lint-install:
	@go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)

test: web
	@GOWORK=off go test -race ./...

build: web
	@GOWORK=off go build -tags fuse -o litepan ./cmd/litepan

build-nofuse: web
	@GOWORK=off go build -o litepan ./cmd/litepan

docker-build:
	@mkdir -p dist
	docker build --load --platform $(DOCKER_PLATFORM) -t $(DOCKER_IMAGE) .

docker-up: docker-build
	LITEPAN_IMAGE="$(DOCKER_IMAGE)" docker compose up -d --pull never

docker-down:
	docker compose down

docker-save: docker-build
	@mkdir -p dist
	docker save $(DOCKER_IMAGE) | gzip > $(DOCKER_EXPORT)
