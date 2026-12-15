package crawler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/tejassroot/reconforge/internal/scope"
)

const maxResponseBytes = 2 << 20
const maxURLLength = 2048

type IPResolver interface {
	LookupIPAddr(context.Context, string) ([]net.IPAddr, error)
}

type Options struct {
	MaxPages, MaxRequests, MaxQueue, MaxRedirects int
	Delay, Timeout                                time.Duration
	UserAgent                                     string
	Resolver                                      IPResolver
}

type Page struct {
	URL         string `json:"url"`
	FinalURL    string `json:"final_url,omitempty"`
	Status      int    `json:"status"`
	ContentType string `json:"content_type"`
	Title       string `json:"title,omitempty"`
	Error       string `json:"error,omitempty"`
}

type Result struct {
	StartedAt         time.Time `json:"started_at"`
	FinishedAt        time.Time `json:"finished_at"`
	RequestsAttempted int       `json:"requests_attempted"`
	PagesFetched      int       `json:"pages_fetched"`
	QueueLimitReached bool      `json:"queue_limit_reached"`
	URLs              []string  `json:"urls"`
	Pages             []Page    `json:"pages"`
}

var hrefRE = regexp.MustCompile(`(?i)href\s*=\s*["']([^"']+)["']`)
var titleRE = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)

func Run(cfg scope.Config, opt Options) (Result, error) {
	return RunContext(context.Background(), cfg, opt)
}

func RunContext(ctx context.Context, cfg scope.Config, opt Options) (Result, error) {
	if err := cfg.Validate(); err != nil {
		return Result{}, err
	}
	if opt.MaxPages < 1 || opt.MaxPages > 500 {
		return Result{}, errors.New("max-pages must be between 1 and 500")
	}
	if opt.MaxRequests == 0 {
		opt.MaxRequests = 100
	}
	if opt.MaxRequests < 1 || opt.MaxRequests > 2000 {
		return Result{}, errors.New("max-requests must be between 1 and 2000")
	}
	if opt.MaxQueue == 0 {
		opt.MaxQueue = 1000
	}
	if opt.MaxQueue < 1 || opt.MaxQueue > 5000 {
		return Result{}, errors.New("max-queue must be between 1 and 5000")
	}
	if opt.MaxRedirects == 0 {
		opt.MaxRedirects = 5
	}
	if opt.MaxRedirects < 0 || opt.MaxRedirects > 10 {
		return Result{}, errors.New("max-redirects must be between 0 and 10")
	}
	if opt.Delay < 0 || opt.Delay > time.Minute {
		return Result{}, errors.New("delay must be between 0 and 1m")
	}
	if opt.Timeout == 0 {
		opt.Timeout = 10 * time.Second
	}
	if opt.Timeout < 0 || opt.Timeout > 2*time.Minute {
		return Result{}, errors.New("timeout must be greater than zero and at most 2m")
	}
	if opt.UserAgent == "" {
		opt.UserAgent = "ReconForge/0.1.1 (authorized security testing)"
	}
	if opt.Resolver == nil {
		opt.Resolver = net.DefaultResolver
	}

	tr := &http.Transport{Proxy: nil, DisableKeepAlives: true, TLSHandshakeTimeout: opt.Timeout,
		ResponseHeaderTimeout: opt.Timeout, MaxResponseHeaderBytes: 1 << 20,
		DialContext: safeDialContext(cfg, opt.Resolver)}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: opt.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	res := Result{StartedAt: time.Now(), URLs: []string{}, Pages: []Page{}}
	queue := make([]string, 0, min(opt.MaxQueue, len(cfg.SeedURLs)))
	queued := make(map[string]bool)
	for _, seed := range cfg.SeedURLs {
		canonical, err := canonicalURL(seed, cfg)
		if err != nil {
			return Result{}, fmt.Errorf("invalid seed URL %q: %w", seed, err)
		}
		if !queued[canonical] {
			if len(queued) >= opt.MaxQueue {
				res.QueueLimitReached = true
				continue
			}
			queued[canonical] = true
			queue = append(queue, canonical)
		}
	}
	lastRequest := time.Time{}
	for len(queue) > 0 && res.PagesFetched < opt.MaxPages && res.RequestsAttempted < opt.MaxRequests {
		if err := ctx.Err(); err != nil {
			res.FinishedAt = time.Now()
			return res, err
		}
		raw := queue[0]
		queue = queue[1:]
		page, body, finalURL := fetchPage(ctx, client, cfg, raw, opt, &res, &lastRequest)
		res.Pages = append(res.Pages, page)
		if page.Status == 0 {
			continue
		}
		res.PagesFetched++
		res.URLs = append(res.URLs, raw)
		if finalURL == nil || !strings.Contains(strings.ToLower(page.ContentType), "text/html") {
			continue
		}
		if m := titleRE.FindSubmatch(body); len(m) > 1 {
			res.Pages[len(res.Pages)-1].Title = strings.TrimSpace(string(m[1]))
		}
		for _, m := range hrefRE.FindAllSubmatch(body, -1) {
			ref := strings.TrimSpace(string(m[1]))
			if ref == "" || len(ref) > maxURLLength {
				continue
			}
			next, err := finalURL.Parse(ref)
			if err != nil {
				continue
			}
			canonical, err := canonicalParsedURL(next, cfg)
			if err != nil || queued[canonical] {
				continue
			}
			if len(queued) >= opt.MaxQueue {
				res.QueueLimitReached = true
				continue
			}
			queued[canonical] = true
			queue = append(queue, canonical)
		}
	}
	res.FinishedAt = time.Now()
	return res, nil
}

func fetchPage(ctx context.Context, client *http.Client, cfg scope.Config, raw string, opt Options, result *Result, last *time.Time) (Page, []byte, *url.URL) {
	page := Page{URL: raw}
	current, _ := url.Parse(raw)
	for redirects := 0; ; redirects++ {
		if result.RequestsAttempted >= opt.MaxRequests {
			page.Error = "maximum request attempts reached"
			return page, nil, nil
		}
		if opt.Delay > 0 && !last.IsZero() {
			wait := opt.Delay - time.Since(*last)
			if wait > 0 {
				t := time.NewTimer(wait)
				select {
				case <-ctx.Done():
					t.Stop()
					page.Error = ctx.Err().Error()
					return page, nil, nil
				case <-t.C:
				}
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, current.String(), nil)
		if err != nil {
			page.Error = err.Error()
			return page, nil, nil
		}
		req.Header.Set("User-Agent", opt.UserAgent)
		req.Header.Set("Accept", "text/html,application/json;q=0.9,*/*;q=0.5")
		result.RequestsAttempted++
		*last = time.Now()
		resp, err := client.Do(req)
		if err != nil {
			page.Error = err.Error()
			return page, nil, nil
		}
		page.Status = resp.StatusCode
		page.ContentType = resp.Header.Get("Content-Type")
		if isRedirect(resp.StatusCode) && resp.Header.Get("Location") != "" {
			location := resp.Header.Get("Location")
			resp.Body.Close()
			if redirects >= opt.MaxRedirects {
				page.Error = "maximum redirect count reached"
				return page, nil, nil
			}
			next, parseErr := current.Parse(location)
			if parseErr != nil {
				page.Error = "invalid redirect location"
				return page, nil, nil
			}
			canonical, checkErr := canonicalParsedURL(next, cfg)
			if checkErr != nil {
				page.Error = "redirect blocked: " + checkErr.Error()
				return page, nil, nil
			}
			current, _ = url.Parse(canonical)
			page.FinalURL = canonical
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
		resp.Body.Close()
		if readErr != nil {
			page.Error = readErr.Error()
			return page, nil, nil
		}
		if len(body) > maxResponseBytes {
			body = body[:maxResponseBytes]
			page.Error = "response body truncated at configured size limit"
		}
		page.FinalURL = current.String()
		return page, body, current
	}
}

func safeDialContext(cfg scope.Config, resolver IPResolver) func(context.Context, string, string) (net.Conn, error) {
	d := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, portText, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("invalid destination: %w", err)
		}
		port, err := strconv.Atoi(portText)
		if err != nil || !cfg.AllowsPort(port) || !cfg.AllowsHost(host) {
			return nil, fmt.Errorf("destination %q is outside configured scope", address)
		}
		var ips []net.IPAddr
		if ip := net.ParseIP(host); ip != nil {
			ips = []net.IPAddr{{IP: ip}}
		} else {
			ips, err = resolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, fmt.Errorf("resolve %s: %w", host, err)
			}
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("host %s resolved to no IP addresses", host)
		}
		var last error
		for _, candidate := range ips {
			if !cfg.AllowsIP(candidate.IP) {
				last = fmt.Errorf("resolved IP %s is blocked by destination policy", candidate.IP)
				continue
			}
			conn, dialErr := d.DialContext(ctx, network, net.JoinHostPort(candidate.IP.String(), portText))
			if dialErr == nil {
				return conn, nil
			}
			last = dialErr
		}
		if last == nil {
			last = errors.New("no permitted destination IP")
		}
		return nil, last
	}
}

func canonicalURL(raw string, cfg scope.Config) (string, error) {
	if len(raw) > maxURLLength {
		return "", errors.New("URL exceeds maximum length")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	return canonicalParsedURL(u, cfg)
}
func canonicalParsedURL(u *url.URL, cfg scope.Config) (string, error) {
	if err := cfg.ValidateURL(u); err != nil {
		return "", err
	}
	if len(u.String()) > maxURLLength {
		return "", errors.New("URL exceeds maximum length")
	}
	u.Fragment = ""
	return u.String(), nil
}
func isRedirect(s int) bool { return s == 301 || s == 302 || s == 303 || s == 307 || s == 308 }
