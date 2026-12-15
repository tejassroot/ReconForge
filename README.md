# ReconForge

Go-based Web + API reconnaissance framework. Version 0.1.0 is a foundation release.

## Safety model
- Scans only hosts listed in `allowed_hosts` (including their subdomains).
- Seed URLs must be in scope.
- Crawler follows only same-scope HTTP(S) links.
- GET requests only; bounded response reads; configurable delay and page cap.
- Use only on systems you own or have written permission to test.

## Requirements
- Go 1.22+
- Kali Linux or another Linux distribution

## Build
```bash
go test ./...
go build -o bin/reconforge ./cmd/reconforge
./bin/reconforge version
```

## Configure scope
Edit `configs/scope.example.json`. Replace the example host with a domain you are authorized to test. Keep the hostname in `allowed_hosts` and the seed URL on that host.

## Run a crawl
```bash
./bin/reconforge scan -scope configs/scope.example.json -out reports/scan.json -max-pages 50 -delay 750ms
```

## Start dashboard
```bash
./bin/reconforge serve -listen 127.0.0.1:8080
```
Open http://127.0.0.1:8080 and verify:
```bash
curl -i http://127.0.0.1:8080/api/health
```

## Current limitations
This release is a scoped crawler foundation, not a full vulnerability scanner. DNS, subdomain enumeration, port scanning, JavaScript parsing, API classification, persistent storage, authentication, and report UI are planned modules. Findings must be manually verified before reporting.
