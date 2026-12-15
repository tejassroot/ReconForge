package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/tejassroot/reconforge/internal/crawler"
	"github.com/tejassroot/reconforge/internal/dashboard"
	"github.com/tejassroot/reconforge/internal/scope"
)

const version = "0.1.0"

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
  reconforge serve [-listen 127.0.0.1:8080]

Commands:
  scan    Crawl explicitly scoped seed URLs and map same-host links
  serve   Start the local dashboard
  version Show version`)
}

func scanCmd(args []string) {
	fs := flag.NewFlagSet("scan", flag.ExitOnError)
	scopePath := fs.String("scope", "configs/scope.example.json", "scope JSON file")
	outPath := fs.String("out", "reports/scan.json", "output JSON file")
	maxPages := fs.Int("max-pages", 50, "maximum pages to request")
	delay := fs.Duration("delay", 500*time.Millisecond, "minimum delay between requests")
	timeout := fs.Duration("timeout", 10*time.Second, "HTTP request timeout")
	_ = fs.Parse(args)

	cfg, err := scope.Load(*scopePath)
	fatalIf(err)
	if err := cfg.Validate(); err != nil {
		fatalIf(err)
	}
	result, err := crawler.Run(cfg, crawler.Options{
		MaxPages: *maxPages, Delay: *delay, Timeout: *timeout,
		UserAgent: "ReconForge/0.1.0 (authorized security testing)",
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
	fmt.Printf("Completed: %d URLs discovered, %d pages fetched\n", len(result.URLs), result.PagesFetched)
	fmt.Println("Report:", *outPath)
}

func serveCmd(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("listen", "127.0.0.1:8080", "dashboard listen address")
	_ = fs.Parse(args)
	srv := &http.Server{
		Addr: *addr, Handler: dashboard.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("ReconForge dashboard: http://%s", *addr)
	log.Fatal(srv.ListenAndServe())
}

func fatalIf(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
