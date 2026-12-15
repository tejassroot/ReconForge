# ReconForge

Go-based Web + API reconnaissance framework. Version 0.1.1 is a security-hardening release focused on safe, bounded crawling.

## Safety model

- Hosts match exactly by default. Add `*.example.com` only when the authorization explicitly covers subdomains.
- Only HTTP and HTTPS URLs are accepted.
- Ports are restricted by `allowed_ports`; if omitted, only ports 80 and 443 are accepted.
- URL user information (embedded usernames/passwords) is rejected.
- DNS is resolved at connection time. Loopback, private, link-local, multicast, unspecified, and selected special-use IP ranges are blocked unless covered by an explicit `allowed_cidrs` entry.
- The validated IP address is used for the socket connection to avoid a second DNS lookup between validation and connection.
- Redirects are followed manually and rechecked against host and port scope.
- The crawler has independent page, total-request, queue, response-size, redirect, and timeout limits.
- The dashboard binds to loopback only. Remote binding is rejected.
- Use only on systems you own or have written permission to test.

## Requirements

- Go 1.22+
- Kali Linux or another Linux distribution

## Build and test

```bash
gofmt -w .
go vet ./...
go test ./...
go test -race ./...
go build -o bin/reconforge ./cmd/reconforge
./bin/reconforge version
```

## Configure scope

Edit `configs/scope.example.json` and replace the example host with a domain explicitly authorized for testing.

```json
{
  "allowed_hosts": ["app.example.com", "*.api.example.com"],
  "allowed_ports": [80, 443, 8443],
  "allowed_cidrs": [],
  "seed_urls": ["https://app.example.com/"]
}
```

Wildcard entries are explicit and do not include the apex domain. Do not add `allowed_cidrs` unless the relevant internal or private network ranges are part of the written authorization. For an authorized local lab, a narrow entry such as `127.0.0.1/32` can permit a loopback test target.

## Run a crawl

```bash
./bin/reconforge scan \
  -scope configs/scope.example.json \
  -out reports/scan.json \
  -max-pages 50 \
  -max-requests 100 \
  -delay 750ms \
  -timeout 10s
```

`-max-requests` counts every outbound HTTP attempt, including failed requests and each redirect hop. The cap is independent of `-max-pages`.

## Start dashboard

```bash
./bin/reconforge serve -listen 127.0.0.1:8080
```

The dashboard is loopback-only and includes baseline browser security headers. It is not an authenticated multi-user service and must not be exposed through a reverse proxy or port forward without adding authentication and access controls.

Verify:

```bash
curl -i http://127.0.0.1:8080/api/health
```

## Current limitations

This release is a scoped crawler foundation, not a full vulnerability scanner. DNS enumeration, subdomain discovery, port scanning, JavaScript parsing, API classification, persistent scan storage, authentication, and a full interactive reporting UI remain planned modules. Findings must be manually verified before reporting.
