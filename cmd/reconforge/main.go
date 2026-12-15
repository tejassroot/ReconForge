package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/tejassroot/reconforge/internal/crawler"
	"github.com/tejassroot/reconforge/internal/dashboard"
	"github.com/tejassroot/reconforge/internal/scope"
)

const version = "0.1.1"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "version":
		fmt.Println("ReconForge", version)
	case "scan":
		scanCmd(os.Args[2:])
	case "serve":
		serveCmd(os.Args[2:])
	case "help", "-h", "--help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Println(`ReconForge - Web & API reconnaissance framework

Usage:
  reconforge version
  reconforge scan  -scope configs/scope.example.json [-out reports/scan.json]
                   [-max-pages 50] [-max-requests 100] [-delay 500ms]
  reconforge serve [-listen 127.0.0.1:8080]

Commands:
  scan    Crawl explicitly scoped HTTP(S) URLs
  serve   Start the loopback-only dashboard
  version Show version`)
}

func scanCmd(args []string) {
	fs := flag.NewFlagSet("scan", flag.ExitOnError)
	scopePath := fs.String("scope", "configs/scope.example.json", "scope JSON file")
	outPath := fs.String("out", "reports/scan.json", "output JSON file")
	maxPages := fs.Int("max-pages", 50, "maximum pages with HTTP responses")
	maxRequests := fs.Int("max-requests", 100, "maximum total HTTP request attempts, including redirects and failures")
	delay := fs.Duration("delay", 500*time.Millisecond, "minimum delay between HTTP requests")
	timeout := fs.Duration("timeout", 10*time.Second, "HTTP request timeout")
	_ = fs.Parse(args)

	cfg, err := scope.Load(*scopePath)
	fatalIf(err)
	if err := cfg.Validate(); err != nil {
		fatalIf(err)
	}
	result, err := crawler.Run(cfg, crawler.Options{
		MaxPages: *maxPages, MaxRequests: *maxRequests,
		Delay: *delay, Timeout: *timeout,
		UserAgent: "ReconForge/0.1.1 (authorized security testing)",
	})
	fatalIf(err)

	if err := os.MkdirAll("reports", 0750); err != nil {
		fatalIf(err)
	}
	b, err := json.MarshalIndent(result, "", "  ")
	fatalIf(err)
	if err := os.WriteFile(*outPath, b, 0600); err != nil {
		fatalIf(err)
	}
	fmt.Printf("Completed: %d URLs discovered, %d pages fetched, %d requests attempted\n", len(result.URLs), result.PagesFetched, result.RequestsAttempted)
	if result.QueueLimitReached {
		fmt.Println("Warning: URL queue limit reached; some links were not scheduled.")
	}
	fmt.Println("Report:", *outPath)
}

func serveCmd(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("listen", "127.0.0.1:8080", "loopback-only dashboard listen address")
	_ = fs.Parse(args)
	normalizedAddr, err := normalizeLoopbackAddr(*addr)
	fatalIf(err)
	srv := &http.Server{
		Addr: normalizedAddr, Handler: dashboard.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	log.Printf("ReconForge dashboard: http://%s", *addr)
	fatalIf(srv.ListenAndServe())
}

func normalizeLoopbackAddr(addr string) (string, error) {
	host, portRaw, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("invalid listen address %q: %w", addr, err)
	}
	port, err := strconv.Atoi(portRaw)
	if err != nil || port < 1 || port > 65535 {
		return "", fmt.Errorf("dashboard port must be between 1 and 65535")
	}
	if strings.EqualFold(host, "localhost") {
		return net.JoinHostPort("127.0.0.1", portRaw), nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return "", fmt.Errorf("dashboard must bind to localhost or a loopback IP; remote binding is disabled")
	}
	return net.JoinHostPort(ip.String(), portRaw), nil
}

func fatalIf(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
