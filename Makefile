build:
	go build -o orca ./cmd/orca

test:
	go test ./...

lint:
	golangci-lint run ./...
	golangci-lint run --build-tags e2e ./e2e/

e2e: build
	go test -c -tags e2e -o e2e.test ./e2e
	sudo ORCA_BIN=$(CURDIR)/orca ./e2e.test -test.v

.PHONY: build test lint e2e
