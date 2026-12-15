package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tejassroot/reconforge/internal/crawler"
	"github.com/tejassroot/reconforge/internal/scope"
)

func TestDashboardListenAddressMustBeLoopback(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:8080", "[::1]:8080", "localhost:8080"} {
		if _, err := normalizeLoopbackAddr(addr); err != nil {
			t.Errorf("expected %s to be accepted: %v", addr, err)
		}
	}
	for _, addr := range []string{":8080", "0.0.0.0:8080", "192.0.2.10:8080", "localhost:99999"} {
		if _, err := normalizeLoopbackAddr(addr); err == nil {
			t.Errorf("expected %s to be rejected", addr)
		}
	}
}

func TestWriteReportCreatesCustomParentDirectory(t *testing.T) {
	outPath := filepath.Join(t.TempDir(), "nested", "custom", "scan.json")
	if err := writeReport(outPath, crawler.Result{URLs: []string{}, Pages: []crawler.Page{}}); err != nil {
		t.Fatalf("writeReport failed: %v", err)
	}
	if _, err := os.Stat(outPath); err != nil {
		t.Fatalf("expected report file at %s: %v", outPath, err)
	}
	if err := writeReport("   ", crawler.Result{}); err == nil {
		t.Fatal("expected empty report path to fail")
	}
}

func TestExampleScopeConfigValidates(t *testing.T) {
	cfg, err := scope.Load(filepath.Join("..", "..", "configs", "scope.example.json"))
	if err != nil {
		t.Fatalf("failed to load scope.example.json: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("scope.example.json failed validation: %v", err)
	}
}
