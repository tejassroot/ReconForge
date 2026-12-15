package crawler

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tejassroot/reconforge/internal/scope"
)

type fixedResolver struct {
	ips []net.IPAddr
}

func (r fixedResolver) LookupIPAddr(context.Context, string) ([]net.IPAddr, error) {
	return r.ips, nil
}

func testScope(t *testing.T, seed string, ports ...int) scope.Config {
	t.Helper()
	u, err := url.Parse(seed)
	if err != nil {
		t.Fatal(err)
	}
	return scope.Config{
		AllowedHosts: []string{u.Hostname()},
		AllowedPorts: ports,
		AllowedCIDRs: []string{"127.0.0.0/8"},
		SeedURLs:     []string{seed},
	}
}

func mustPort(t *testing.T, raw string) int {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	var p int
	if _, err := fmt.Sscanf(u.Port(), "%d", &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func closedPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return p
}

func TestRequestLimitCountsFailedAttempts(t *testing.T) {
	var hits atomic.Int32
	badPort := closedPort(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path == "/" {
			fmt.Fprintf(w, "<a href=\"http://127.0.0.1:%d/fail\">fail</a><a href=\"/ok\">ok</a>", badPort)
		}
	}))
	defer server.Close()
	cfg := testScope(t, server.URL+"/", mustPort(t, server.URL), badPort)
	res, err := Run(cfg, Options{MaxPages: 10, MaxRequests: 2, Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if res.RequestsAttempted != 2 {
		t.Fatalf("expected two attempts including connection failure, got %d", res.RequestsAttempted)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected one successful server hit, got %d", hits.Load())
	}
}

func TestOutOfScopeRedirectIsBlocked(t *testing.T) {
	var secondHits atomic.Int32
	second := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		secondHits.Add(1)
	}))
	defer second.Close()
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, second.URL, http.StatusFound)
	}))
	defer first.Close()
	cfg := testScope(t, first.URL+"/", mustPort(t, first.URL))
	res, err := Run(cfg, Options{MaxPages: 5, MaxRequests: 5, Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if secondHits.Load() != 0 || res.RequestsAttempted != 1 {
		t.Fatalf("out-of-scope redirect followed: hits=%d attempts=%d", secondHits.Load(), res.RequestsAttempted)
	}
	if len(res.Pages) != 1 || !strings.Contains(res.Pages[0].Error, "redirect blocked") {
		t.Fatalf("missing redirect block evidence: %+v", res.Pages)
	}
}

func TestPrivateDNSAnswerIsBlocked(t *testing.T) {
	cfg := scope.Config{AllowedHosts: []string{"owned.example"}, AllowedPorts: []int{80}}
	dial := safeDialContext(cfg, fixedResolver{ips: []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}})
	_, err := dial(context.Background(), "tcp", "owned.example:80")
	if err == nil || !strings.Contains(err.Error(), "blocked by destination policy") {
		t.Fatalf("expected private DNS answer blocked, got %v", err)
	}
}

func TestCredentialedURLIsRejected(t *testing.T) {
	cfg := scope.Config{
		AllowedHosts: []string{"example.com"},
		SeedURLs:     []string{"https://user:secret@example.com/"},
	}
	_, err := Run(cfg, Options{MaxPages: 1, MaxRequests: 1})
	if err == nil || !strings.Contains(err.Error(), "credentials") {
		t.Fatalf("expected URL credentials rejected, got %v", err)
	}
}

func TestQueueDeduplicatesURLs(t *testing.T) {
	var childHits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/" {
			fmt.Fprint(w, "<a href=\"/child\">one</a><a href=\"/child#fragment\">two</a>")
			return
		}
		childHits.Add(1)
	}))
	defer server.Close()
	cfg := testScope(t, server.URL+"/", mustPort(t, server.URL))
	res, err := Run(cfg, Options{MaxPages: 5, MaxRequests: 5, Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if childHits.Load() != 1 || res.RequestsAttempted != 2 {
		t.Fatalf("duplicate URL requested: child=%d attempts=%d", childHits.Load(), res.RequestsAttempted)
	}
}

func TestHTMLMetadataExtractionAndEntityUnescaping(t *testing.T) {
	var hits []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, r.URL.RequestURI())
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.URL.Path == "/" {
			fmt.Fprint(w, `<!doctype html><html><head>
				<base href="/docs/">
				<svg><title>Ignored SVG Title</title></svg>
				<title>Home &amp; Overview
				</title>
				<link rel="stylesheet" href="/ignored.css">
				<script>var bad = '<a href="/from-script">x</a>';</script>
				<!-- <a href="/from-comment">comment</a> -->
			</head><body>
				<a data-href="/ignored-attr" href=guide?a=1&amp;b=2>Guide</a>
				<area href=/docs/unquoted/>
			</body></html>`)
		}
	}))
	defer server.Close()

	cfg := testScope(t, server.URL, mustPort(t, server.URL))
	res, err := Run(cfg, Options{MaxPages: 10, MaxRequests: 10, Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Pages) == 0 || res.Pages[0].Title != "Home & Overview" {
		t.Fatalf("unexpected extracted title: %+v", res.Pages)
	}
	if res.PagesFetched != 3 {
		t.Fatalf("expected 3 fetched pages (/ + 2 links), got %d (%v)", res.PagesFetched, hits)
	}
	want := map[string]bool{"/": true, "/docs/guide?a=1&b=2": true, "/docs/unquoted/": true}
	for _, got := range hits {
		if !want[got] {
			t.Fatalf("unexpected link crawled: %s (all: %v)", got, hits)
		}
	}
}

func TestCanonicalURLDeduplicatesHostCaseDefaultPortAndRoot(t *testing.T) {
	cfg := scope.Config{
		AllowedHosts: []string{"example.com"},
		SeedURLs:     []string{"https://example.com"},
	}
	a, err := canonicalURL("https://example.com", cfg)
	if err != nil {
		t.Fatal(err)
	}
	b, err := canonicalURL("HTTPS://Example.COM:443/#top", cfg)
	if err != nil {
		t.Fatal(err)
	}
	if a != "https://example.com/" || a != b {
		t.Fatalf("canonical mismatch: a=%q b=%q", a, b)
	}
}

func TestRedirectDeduplicationAndBlockedRedirectCount(t *testing.T) {
	var targetHits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/":
			http.Redirect(w, r, "/target", http.StatusFound)
		case "/target":
			targetHits.Add(1)
			fmt.Fprint(w, `<a href="/target">self</a>`)
		}
	}))
	defer server.Close()

	cfg := testScope(t, server.URL+"/", mustPort(t, server.URL))
	res, err := Run(cfg, Options{MaxPages: 5, MaxRequests: 5, Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if targetHits.Load() != 1 || res.PagesFetched != 1 || res.RequestsAttempted != 2 {
		t.Fatalf("unexpected redirect deduplication counts: target=%d fetched=%d attempts=%d", targetHits.Load(), res.PagesFetched, res.RequestsAttempted)
	}

	offScope := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://outside.invalid/", http.StatusFound)
	}))
	defer offScope.Close()
	blockedCfg := testScope(t, offScope.URL+"/", mustPort(t, offScope.URL))
	blockedRes, err := Run(blockedCfg, Options{MaxPages: 5, MaxRequests: 5, Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if blockedRes.PagesFetched != 0 || len(blockedRes.URLs) != 0 {
		t.Fatalf("blocked redirect should not count as fetched page: %+v", blockedRes)
	}
}

func TestDisableRedirectsOption(t *testing.T) {
	var targetHits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/target", http.StatusFound)
			return
		}
		targetHits.Add(1)
	}))
	defer server.Close()

	cfg := testScope(t, server.URL+"/", mustPort(t, server.URL))
	res, err := Run(cfg, Options{MaxPages: 5, MaxRequests: 5, DisableRedirects: true, Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if targetHits.Load() != 0 || res.RequestsAttempted != 1 || res.PagesFetched != 0 {
		t.Fatalf("expected redirect not to be followed: hits=%d attempts=%d fetched=%d", targetHits.Load(), res.RequestsAttempted, res.PagesFetched)
	}
}
