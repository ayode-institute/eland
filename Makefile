.PHONY: check test build fmt

check: fmt
	go vet ./...
	go test ./...
	$(MAKE) build

fmt:
	test -z "$$(gofmt -l cmd internal)"

test:
	go test ./...

build:
	go build -trimpath -o bin/eland ./cmd/eland
	go build -trimpath -o bin/eland-notify ./cmd/eland-notify
