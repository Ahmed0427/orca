build:
	go build -o orca ./cmd/orca

test:
	go test ./...

# Compile as the normal user, run only the compiled binaries as root.
e2e: build
	go test -c -tags e2e -o e2e.test ./e2e
	sudo ORCA_BIN=$(CURDIR)/orca ./e2e.test -test.v

.PHONY: build test e2e
