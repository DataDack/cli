# The command's name has one home: internal/brand/brand.go.
BINARY  := $(shell sed -n 's/^const Binary = "\(.*\)"/\1/p' internal/brand/brand.go)
VERSION ?= 0.1.0-dev
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build install test check sync snapshot
build:
	CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)' -o bin/$(BINARY) ./cmd/cli
# The command and its bash suggestions, for this user only.
install: build
	install -Dm755 bin/$(BINARY) $(HOME)/.local/bin/$(BINARY)
	mkdir -p $(HOME)/.local/share/bash-completion/completions
	bin/$(BINARY) completion bash > $(HOME)/.local/share/bash-completion/completions/$(BINARY)
	@echo "Installed. Open a new terminal, then type: $(BINARY) <Tab><Tab>"
test:
	go test ./...
check:
	@test -z "$$(gofmt -l cmd internal)" || { gofmt -l cmd internal; exit 1; }
	go vet ./...
	go test -race ./...
sync:
	scripts/sync-catalog.sh
snapshot:
	goreleaser release --snapshot --clean
