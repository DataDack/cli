# The command's name has one home: internal/brand/brand.go.
BINARY  := $(shell sed -n 's/^const Binary = "\(.*\)"/\1/p' internal/brand/brand.go)
VERSION ?= 0.1.0-dev
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build test check sync snapshot
build:
	CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)' -o bin/$(BINARY) ./cmd/cli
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
