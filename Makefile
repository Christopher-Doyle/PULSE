# PULSE build targets. Windows users can run the matching scripts/*.ps1.
GO          ?= go
VERSION     ?= dev
COMMIT      ?= $(shell git rev-parse --short=12 HEAD 2>/dev/null || echo unknown)
PKG         := github.com/Christopher-Doyle/PULSE/internal/version
LDFLAGS     := -s -w -X $(PKG).Version=$(VERSION) -X $(PKG).Commit=$(COMMIT)
BIN         := bin
EXE         := $(if $(filter windows,$(shell $(GO) env GOOS)),.exe,)
STATICCHECK := honnef.co/go/tools/cmd/staticcheck@v0.8.2
GOVULNCHECK := golang.org/x/vuln/cmd/govulncheck@v1.11.0

.PHONY: all build web server agent test test-go test-web lint demo benchmark screenshots release-local clean

all: build

web:
	cd web && npm ci && npm run build

server:
	$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN)/pulse-server$(EXE) ./cmd/server

agent:
	$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN)/pulse-agent$(EXE) ./cmd/agent

build: web server agent

test: test-go test-web

test-go:
	$(GO) test ./...

test-web:
	cd web && npm test

lint:
	test -z "$$(gofmt -l .)" || (gofmt -l . && exit 1)
	$(GO) vet ./...
	$(GO) run $(STATICCHECK) ./...
	$(GO) run $(GOVULNCHECK) ./...
	cd web && npm run lint && npm run typecheck && npm run format:check

demo: build
	$(BIN)/pulse-server$(EXE) demo

# Load benchmark; override DEVICES, DURATION, SPEED or PORT. See docs/benchmark.md.
benchmark: build
	sh scripts/benchmark.sh

# README screenshots of the synthetic demo, into docs/screenshots.
screenshots: web
	cd web && README_SHOTS=1 npx playwright test e2e/readme.spec.ts

# Archives for every release target plus SHA256SUMS, into dist/.
release-local:
	VERSION=$(VERSION) sh scripts/release.sh

clean:
	$(GO) clean ./...
	rm -f $(BIN)/pulse-server$(EXE) $(BIN)/pulse-agent$(EXE)
