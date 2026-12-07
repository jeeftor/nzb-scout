.PHONY: help lint test build docker docker-smoke ci

help:
	@printf '%s\n' \
	  'make lint          Run Go vet' \
	  'make test          Run Go tests with the race detector' \
	  'make build         Build bin/nzb-scout' \
	  'make docker        Build the scratch image' \
	  'make docker-smoke  Build and check the read-only container' \
	  'make ci            Run the M1 CI checks'

IMAGE ?= nzb-scout:local
VERSION ?= dev
COMMIT ?= $(shell git rev-parse HEAD 2>/dev/null || printf unknown)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
CLI_PACKAGE := github.com/jeeftor/nzb-scout/internal/cli
LDFLAGS = -s -w -X $(CLI_PACKAGE).version=$(VERSION) -X $(CLI_PACKAGE).commit=$(COMMIT) -X $(CLI_PACKAGE).buildDate=$(BUILD_DATE)

lint:
	go vet ./...

test:
	go test -race ./...

build:
	mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)' -o bin/nzb-scout .

docker:
	docker build --build-arg VERSION='$(VERSION)' --build-arg COMMIT='$(COMMIT)' \
	  --build-arg BUILD_DATE='$(BUILD_DATE)' -t '$(IMAGE)' .

docker-smoke: docker
	sh scripts/container-smoke.sh '$(IMAGE)'

ci: lint test docker-smoke
