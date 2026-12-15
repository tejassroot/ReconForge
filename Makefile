build:
	go build -o bin/reconforge ./cmd/reconforge

test:
	go test ./...

run-dashboard:
	go run ./cmd/reconforge serve

.PHONY: build test run-dashboard
