# Common tasks. `make check` runs the same checks as CI (see .github/workflows/ci.yml).
BIN ?= bin/ucr
PKG := ./cmd/ucr
VERSION ?= dev
LDFLAGS := -s -w -X github.com/zippy1981/ucrecords-go/internal/cli.Version=$(VERSION)

.PHONY: build test lint check hooks dist clean

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) $(PKG)

# A Claude Desktop extension (.mcpb) for this machine's platform, in dist/. VERSION must be semver
# for the bundle (the default is a development version). See packaging/mcpb/README.md.
MCPB_PLATFORM := $(if $(filter windows,$(shell go env GOOS)),win32,$(shell go env GOOS))
mcpb: build
	mkdir -p dist
	packaging/mcpb/pack.sh $(BIN) $(VERSION) $(MCPB_PLATFORM) dist/ucrecords-$(VERSION)-$(MCPB_PLATFORM).mcpb

test:
	go test -race ./...

# gofmt must print nothing, and go vet must pass.
lint:
	@unformatted="$$(gofmt -l .)"; if [ -n "$$unformatted" ]; then echo "not gofmt'd:"; echo "$$unformatted"; exit 1; fi
	go vet ./...

# Runs the same checks as CI. Markdown is checked on git-tracked files only, which is what a
# clean CI checkout contains, so untracked local files (worktrees, agent notes) cannot cause findings.
check: lint test
	npx -y markdownlint-cli@0.49.1 --dot $$(git ls-files '*.md')

# Install the git pre-commit hook that formats Markdown (once per clone).
hooks:
	uvx pre-commit install

# Cross-compiled binaries for the release platforms, in dist/.
dist:
	mkdir -p dist
	GOOS=linux   GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/ucr-linux-amd64 $(PKG)
	GOOS=linux   GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/ucr-linux-arm64 $(PKG)
	GOOS=darwin  GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/ucr-darwin-arm64 $(PKG)
	GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/ucr-windows-amd64.exe $(PKG)

clean:
	rm -rf bin dist
