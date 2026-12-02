MODULE := github.com/gomnium/gomlin
STAMP := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
REVISION := $(shell cat REVISION 2>/dev/null)
ifeq ($(REVISION),)
REVISION := $(shell git rev-parse --verify HEAD 2>/dev/null)
endif
BUILD_FLAGS := -trimpath -ldflags="-s -w -X $(MODULE)/internal/buildinfo.timestamp=$(STAMP) -X $(MODULE)/internal/buildinfo.revision=$(REVISION)"
.PHONY: build verify fmt-check vet generate
build:
	mkdir -p dist
	go build $(BUILD_FLAGS) -o dist/gomlin ./cmd/gomlin
	CGO_ENABLED=1 go build $(BUILD_FLAGS) -o dist/gomlin-server ./cmd/gomlin-server
fmt-check:
	@test -z "$$(gofmt -l cmd internal generate.go)"
vet:
	go vet ./...
verify: fmt-check vet
	go test -race -count=1 -timeout 2m ./...
generate:
	go run generate.go

.PHONY: coverage
coverage:
	go test -count=1 -coverpkg=$(MODULE)/... -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out
