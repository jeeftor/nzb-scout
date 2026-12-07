.PHONY: help lint test web-deps web-build web-check dev build docker docker-smoke ci

help:
	@printf '%s\n' \
	  'make lint          Run Go vet' \
	  'make test          Run Go tests with the race detector' \
	  'make dev           Start the Vite development server' \
	  'make web-deps      Install locked web dependencies' \
	  'make web-build     Build the frontend into web/dist' \
	  'make web-check     Check the web UI with dependencies and Chromium installed' \
	  'make build         Embed the web UI in bin/nzb-scout' \
	  'make docker        Build the scratch image' \
	  'make docker-smoke  Build and check the read-only container' \
	  'make ci            Run CI checks with Playwright Chromium installed'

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

web-deps:
	npm --prefix web ci

web-build: web-deps
	npm --prefix web run build

web-check:
	npm --prefix web run generate
	git ls-files --error-unmatch web/src/lib/schema.ts >/dev/null
	git diff --exit-code -- web/src/lib/schema.ts
	npm --prefix web run check
	npm --prefix web run build
	go test -race -tags ui ./web
	npm --prefix web audit --omit=dev --audit-level=high
	npm --prefix web run test:e2e

dev: web-deps
	npm --prefix web run dev

build: web-build
	mkdir -p bin
	CGO_ENABLED=0 go build -tags ui -trimpath -ldflags '$(LDFLAGS)' -o bin/nzb-scout .

docker:
	docker build --build-arg VERSION='$(VERSION)' --build-arg COMMIT='$(COMMIT)' \
	  --build-arg BUILD_DATE='$(BUILD_DATE)' -t '$(IMAGE)' .

docker-smoke: docker
	sh scripts/container-smoke.sh '$(IMAGE)'

ci: lint test web-deps docker-smoke
	$(MAKE) web-check
