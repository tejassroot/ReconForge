package crawler

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/tejassroot/reconforge/internal/scope"
)

type Options struct {
	MaxPages  int
	Delay     time.Duration
	Timeout   time.Duration
	UserAgent string
}
type Page struct {
	URL         string `json:"url"`
	Status      int    `json:"status"`
	ContentType string `json:"content_type"`
	Title       string `json:"title,omitempty"`
	Error       string `json:"error,omitempty"`
}
type Result struct {
	StartedAt    time.Time `json:"started_at"`
	FinishedAt   time.Time `json:"finished_at"`
	PagesFetched int       `json:"pages_fetched"`
	URLs         []string  `json:"urls"`
	Pages        []Page    `json:"pages"`
}

var hrefRE = regexp.MustCompile(`(?i)href\s*=\s*["']([^"'#]+)["']`)
var titleRE = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)

func Run(cfg scope.Config, opt Options) (Result, error) {
	if err := cfg.Validate(); err != nil {
		return Result{}, err
	}
	if opt.MaxPages < 1 || opt.MaxPages > 500 {
		return Result{}, fmt.Errorf("max-pages must be between 1 and 500")
	}
	if opt.Timeout <= 0 {
		opt.Timeout = 10 * time.Second
	}
	client := &http.Client{Timeout: opt.Timeout, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return fmt.Errorf("redirect limit reached")
		}
		if !cfg.Allows(req.URL.Hostname()) {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	queue := append([]string{}, cfg.SeedURLs...)
	seen := map[string]bool{}
	result := Result{StartedAt: time.Now(), URLs: []string{}, Pages: []Page{}}
	for len(queue) > 0 && result.PagesFetched < opt.MaxPages {
		raw := queue[0]
		queue = queue[1:]
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" || !cfg.Allows(u.Hostname()) {
			continue
		}
		u.Fragment = ""
		canonical := u.String()
		if seen[canonical] {
			continue
		}
		seen[canonical] = true
		if opt.Delay > 0 && result.PagesFetched > 0 {
			time.Sleep(opt.Delay)
		}

		req, err := http.NewRequest(http.MethodGet, canonical, nil)
		if err != nil {
			continue
		}
		req.Header.Set("User-Agent", opt.UserAgent)
		req.Header.Set("Accept", "text/html,application/json;q=0.9,*/*;q=0.5")
		resp, err := client.Do(req)
		page := Page{URL: canonical}
		if err != nil {
			page.Error = err.Error()
			result.Pages = append(result.Pages, page)
			continue
		}
		page.Status = resp.StatusCode
		page.ContentType = resp.Header.Get("Content-Type")
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		resp.Body.Close()
		if readErr != nil {
			page.Error = readErr.Error()
		}
		result.PagesFetched++
		result.URLs = append(result.URLs, canonical)

		if strings.Contains(strings.ToLower(page.ContentType), "text/html") {
			if m := titleRE.FindSubmatch(body); len(m) > 1 {
				page.Title = strings.TrimSpace(string(m[1]))
			}
			for _, m := range hrefRE.FindAllSubmatch(body, -1) {
				ref := strings.TrimSpace(string(m[1]))
				next, err := u.Parse(ref)
				if err != nil || (next.Scheme != "http" && next.Scheme != "https") {
					continue
				}
				next.Fragment = ""
				if cfg.Allows(next.Hostname()) && !seen[next.String()] {
					queue = append(queue, next.String())
				}
			}
		}
		result.Pages = append(result.Pages, page)
	}
	result.FinishedAt = time.Now()
	return result, nil
}
