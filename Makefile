# Local testing. `make check` runs everything; `make help` lists the targets.

# Keep in step with the build step in .github/workflows/release.yml.
TAGS := grammar_subset,grammar_subset_typescript,grammar_subset_tsx,grammar_subset_javascript,grammar_subset_python,grammar_subset_swift
VERSION := v0.0.0
OUT := $(CURDIR)/.build
BIN := $(OUT)/droids-mem
BOMBADIL := $(OUT)/bombadil
FUZZ_SECONDS ?= 60

.DELETE_ON_ERROR:
.PHONY: help check build lint test smoke e2e fuzz fuzz-tui fuzz-web clean

help: ## List the targets
	@grep -E '^[a-z0-9-]+:.*## ' Makefile | awk -F ':.*## ' '{printf "  %-10s %s\n", $$1, $$2}'

check: lint test smoke e2e fuzz ## Run everything

build: ## Build the binary with the release grammar tags
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -tags "$(TAGS)" -o "$(BIN)" ./cmd/droids-mem

lint: ## Lint the Go code, workflows and scripts
	golangci-lint run --timeout 5m
	actionlint
	zizmor --offline .github/workflows
	shellcheck install.sh scripts/*.sh test/fuzz/run.sh

test: ## Run the Go tests with the race detector
	go test -race -shuffle=on ./...

smoke: build ## Smoke-test the built binary
	scripts/smoke.sh "$(BIN)" $(VERSION)

e2e: build ## Run the end-to-end suite against the built binary
	DROIDS_MEM_E2E_BIN="$(BIN)" go test -count=1 ./cmd/droids-mem

fuzz: fuzz-tui fuzz-web ## Fuzz both UIs, FUZZ_SECONDS each (default 60)

fuzz-tui: build $(BOMBADIL) ## Fuzz the TUI
	BOMBADIL="$(BOMBADIL)" test/fuzz/run.sh tui "$(BIN)" $(FUZZ_SECONDS) "$(OUT)/fuzz"

fuzz-web: build $(BOMBADIL) ## Fuzz the graph viewer (needs Chrome)
	BOMBADIL="$(BOMBADIL)" test/fuzz/run.sh web "$(BIN)" $(FUZZ_SECONDS) "$(OUT)/fuzz"

$(BOMBADIL): scripts/bombadil.sh
	mkdir -p "$(OUT)"
	scripts/bombadil.sh "$@"
	touch "$@"

clean: ## Remove build output
	rm -rf "$(OUT)"
