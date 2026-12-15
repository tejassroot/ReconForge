build:
	go build -o bin/reconforge ./cmd/reconforge

test:
	go test ./...

security-check:
	gofmt -w .
	go vet ./...
	go test -race ./...

run-dashboard:
	go run ./cmd/reconforge serve

.PHONY: build test security-check run-dashboard
