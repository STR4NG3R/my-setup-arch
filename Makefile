BIN := bin/arch-setup
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: build test vet fmt clean check-packages
build:
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o $(BIN) ./cmd/arch-setup

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w cmd internal *.go

clean:
	rm -rf bin

check-packages:
	./scripts/check-packages.sh
