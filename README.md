# ReconForge

ReconForge is a pure-Go Web and API reconnaissance foundation (`v0.1.1`) built around explicit scope enforcement, SSRF-safe dialing, bounded crawling, and a loopback-only local status dashboard.

> [!IMPORTANT]
> Run ReconForge only against systems you own or have explicit written authorization to test.

## Safety Model

- **Exact-match host allowlist:** Entries in `allowed_hosts` match exact hostnames or IP literals by default. Subdomains require an explicit `*.example.com` prefix (which does not include the apex domain `example.com`).
- **Strict schema and URL checks:** Scope files reject unknown JSON fields and trailing data. Only `http://` and `https://` URLs without embedded credentials (`user:pass@`) are accepted.
- **Port allowlist:** Destination ports must appear in `allowed_ports` (defaults to `[80, 443]` when omitted).
- **DNS-pinned, private-IP-safe dialing:** Hostnames are resolved once per connection via `DialContext`. Loopback, private, link-local, multicast, unspecified, and special-use IPv4/IPv6 ranges (`0.0.0.0/8`, `100.64.0.0/10`, `192.0.2.0/24`, `100::/64`, `64:ff9b::/96`, `64:ff9b:1::/48`, `fec0::/10`, and related reserved blocks) are blocked unless explicitly authorized in `allowed_cidrs`. Proxy settings are disabled and the validated IP is dialed directly to prevent DNS rebinding between check and connect.
- **Manual redirect validation:** HTTP redirects are intercepted rather than auto-followed, rechecked against host/port/URL scope, capped by `-max-redirects` (or disabled via `-disable-redirects`), and deduplicated against the crawl queue.
- **Hard resource bounds:** Independent caps enforce maximum fetched pages (`-max-pages`), total outbound HTTP attempts including failures and redirect hops (`-max-requests`), queued URLs (`-max-queue`), URL length (`2048` bytes), response body reads (`2 MiB`), and request timeouts (`-timeout`).
- **Loopback-only dashboard:** `reconforge serve` binds strictly to `localhost` or a loopback IP, enforces `GET`/`HEAD`, sets server timeouts, handles `SIGINT`/`SIGTERM` cleanly, and emits baseline browser security headers.

## Requirements

- Go `1.22+` (zero external Go module dependencies; standard library only)
- Linux (tested on Kali Linux and Ubuntu CI)

## Build and Test

```bash
gofmt -w .
go vet ./...
go test -race ./...
go build -o bin/reconforge ./cmd/reconforge
./bin/reconforge version
```

`Makefile` shortcuts:

- `make build` — compile `./bin/reconforge`
- `make test` — run `go test ./...`
- `make security-check` — format with `gofmt -w .`, run `go vet ./...`, and run `go test -race ./...`
- `make run-dashboard` — start the local dashboard on `127.0.0.1:8080`

## Scope Configuration

Copy or edit [`configs/scope.example.json`](configs/scope.example.json) with an authorized target:

```json
{
  "allowed_hosts": [
    "app.example.com",
    "*.api.example.com"
  ],
  "allowed_ports": [
    80,
    443,
    8443
  ],
  "allowed_cidrs": [],
  "seed_urls": [
    "https://app.example.com/"
  ]
}
```

| Field | Required | Description |
| :--- | :---: | :--- |
| `allowed_hosts` | Yes | Exact hostnames, IPv4/IPv6 literals, or explicit `*.domain` wildcard patterns |
| `allowed_ports` | No | Permitted TCP ports (`1–65535`); defaults to `[80, 443]` when omitted or empty |
| `allowed_cidrs` | No | Explicit CIDR allowlist (e.g., `127.0.0.1/32`) required before private or special-use IPs can be dialed |
| `seed_urls` | Yes | Starting HTTP(S) URLs, each validated against `allowed_hosts` and `allowed_ports` |

## Usage

### Run a Scoped Crawl (`scan`)

```bash
./bin/reconforge scan \
  -scope configs/scope.example.json \
  -out reports/scan.json \
  -max-pages 50 \
  -max-requests 100 \
  -max-queue 1000 \
  -max-redirects 5 \
  -delay 750ms \
  -timeout 10s
```

| Flag | Default | Description |
| :--- | :--- | :--- |
| `-scope` | `configs/scope.example.json` | Path to scope JSON configuration |
| `-out` | `reports/scan.json` | Output JSON path (parent directories are created automatically) |
| `-max-pages` | `50` | Maximum completed HTTP page responses (`1–500`) |
| `-max-requests` | `100` | Maximum total HTTP request attempts, including failures and redirect hops (`1–2000`) |
| `-max-queue` | `1000` | Maximum distinct canonical URLs queued (`1–5000`) |
| `-max-redirects` | `5` | Maximum in-scope redirects followed per URL (`0–10`) |
| `-disable-redirects` | `false` | Refuse to follow any HTTP redirects |
| `-delay` | `500ms` | Minimum delay between outbound requests (`0–1m`) |
| `-timeout` | `10s` | Per-request, TLS handshake, and header timeout (`>0–2m`) |

During HTML parsing (`text/html` and `application/xhtml+xml`), the crawler extracts document `<title>` values and links from `<a href>` and `<area href>` (resolving `<base href>`, unescaping HTML entities, stripping `#fragments`, canonicalizing scheme/host/default ports/root path, and skipping comments, `<script>`, `<style>`, `<svg>`, and `<link>` tags).

### Start the Local Dashboard (`serve`)

```bash
./bin/reconforge serve -listen 127.0.0.1:8080
```

- Only loopback listen addresses (`127.0.0.1`, `[::1]`, `localhost`) are permitted; wildcard or remote interfaces are rejected.
- Endpoints: `GET`/`HEAD` `/` (status page) and `GET`/`HEAD` `/api/health` (`{"name":"ReconForge","status":"ok","version":"0.1.1"}`).
- Responses include `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, and `Content-Security-Policy`.
- Do not expose the dashboard behind a reverse proxy or port forward without adding authentication and access controls.

Verify health locally:

```bash
curl -i http://127.0.0.1:8080/api/health
```

## Project Structure

```text
cmd/reconforge/         CLI entrypoint, flag parsing, report writer, loopback server
internal/scope/         Scope JSON loader, host/port/URL/CIDR validation
internal/crawler/       SSRF-safe HTTP client, URL canonicalizer, HTML link/title extractor
internal/dashboard/     Loopback HTTP handlers and security header middleware
internal/version/       Shared release version constant
configs/                Example scope configuration
reports/                Default output directory for JSON scan reports
```

## Current Limitations

ReconForge `v0.1.1` is a scoped web crawler foundation rather than a full vulnerability scanner. DNS/subdomain enumeration, port scanning, JavaScript bundle analysis, API endpoint classification, persistent scan storage, authentication, and an interactive report UI remain planned modules. Verify all discovered endpoints and findings manually before reporting.
