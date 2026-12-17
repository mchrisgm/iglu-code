# Iglu build entry points. CI runs exactly `make lint test audit`.

# Pinned tool versions (docs/DECISIONS.md, D-003).
GOLANGCI_LINT_VERSION := 2.16.0
GOVULNCHECK_VERSION   := v1.11.0

export CGO_ENABLED := 0
GOFLAGS_BUILD := -trimpath

.PHONY: build lint test audit

build: ## Static binaries in ./bin
	go build $(GOFLAGS_BUILD) -o bin/ ./cmd/...

lint: ## golangci-lint (includes gosec and gofmt)
	@golangci-lint version 2>/dev/null | grep -q "version $(GOLANGCI_LINT_VERSION) " || \
		{ echo "golangci-lint $(GOLANGCI_LINT_VERSION) is required: https://golangci-lint.run/docs/welcome/install/"; exit 1; }
	golangci-lint run ./...

test: ## Go tests with the race detector (which needs cgo)
	CGO_ENABLED=1 go test -race ./...

audit: ## Known vulnerabilities that are reachable from our code
	@# Build govulncheck with this module's Go, or it cannot load our packages.
	GOTOOLCHAIN=$$(go env GOVERSION) go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...
