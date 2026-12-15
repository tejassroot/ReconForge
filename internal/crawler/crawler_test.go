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

type fixedResolver struct{ ips []net.IPAddr }

func (r fixedResolver) LookupIPAddr(context.Context, string) ([]net.IPAddr, error) {
    return r.ips, nil
}

func testScope(t *testing.T, seed string, ports ...int) scope.Config {
    t.Helper()
    u, err := url.Parse(seed)
    if err != nil { t.Fatal(err) }
    return scope.Config{
        AllowedHosts: []string{u.Hostname()},
        AllowedPorts: ports,
        AllowedCIDRs: []string{"127.0.0.0/8"},
        SeedURLs: []string{seed},
    }
}

func mustPort(t *testing.T, raw string) int {
    t.Helper()
    u, err := url.Parse(raw)
    if err != nil { t.Fatal(err) }
    var p int
    if _, err := fmt.Sscanf(u.Port(), "%d", &p); err != nil { t.Fatal(err) }
    return p
}

func closedPort(t *testing.T) int {
    t.Helper()
    ln, err := net.Listen("tcp", "127.0.0.1:0")
    if err != nil { t.Fatal(err) }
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
    if err != nil { t.Fatal(err) }
    if res.RequestsAttempted != 2 {
        t.Fatalf("expected two attempts including connection failure, got %d", res.RequestsAttempted)
    }
    if hits.Load() != 1 { t.Fatalf("expected one successful server hit, got %d", hits.Load()) }
}

func TestOutOfScopeRedirectIsBlocked(t *testing.T) {
    var secondHits atomic.Int32
    second := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { secondHits.Add(1) }))
    defer second.Close()
    first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        http.Redirect(w, r, second.URL, http.StatusFound)
    }))
    defer first.Close()

    cfg := testScope(t, first.URL+"/", mustPort(t, first.URL))
    res, err := Run(cfg, Options{MaxPages: 5, MaxRequests: 5, Timeout: time.Second})
    if err != nil { t.Fatal(err) }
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
        SeedURLs: []string{"https://user:secret@example.com/"},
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
    if err != nil { t.Fatal(err) }
    if childHits.Load() != 1 || res.RequestsAttempted != 2 {
        t.Fatalf("duplicate URL requested: child=%d attempts=%d", childHits.Load(), res.RequestsAttempted)
    }
}
