package crawler

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tejassroot/reconforge/internal/scope"
	"github.com/tejassroot/reconforge/internal/version"
)

const maxResponseBytes = 2 << 20
const maxURLLength = 2048

type IPResolver interface {
	LookupIPAddr(context.Context, string) ([]net.IPAddr, error)
}

type Options struct {
	MaxPages, MaxRequests, MaxQueue, MaxRedirects int
	DisableRedirects                              bool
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
	if opt.DisableRedirects {
		opt.MaxRedirects = 0
	} else if opt.MaxRedirects == 0 {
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
		opt.UserAgent = fmt.Sprintf("ReconForge/%s (authorized security testing)", version.Version)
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
		if finalURL == nil {
			continue
		}
		res.PagesFetched++
		res.URLs = append(res.URLs, raw)
		queued[finalURL.String()] = true
		if !isHTMLContentType(page.ContentType) {
			continue
		}
		title, baseHref, links := extractHTMLMetadata(body)
		if title != "" {
			res.Pages[len(res.Pages)-1].Title = title
		}
		linkBase := finalURL
		if baseHref != "" {
			if parsedBase, err := finalURL.Parse(baseHref); err == nil && (parsedBase.Scheme == "http" || parsedBase.Scheme == "https") {
				linkBase = parsedBase
			}
		}
		for _, ref := range links {
			if len(ref) > maxURLLength {
				continue
			}
			next, err := linkBase.Parse(ref)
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
			dialHost := candidate.IP.String()
			if candidate.Zone != "" {
				dialHost += "%" + candidate.Zone
			}
			conn, dialErr := d.DialContext(ctx, network, net.JoinHostPort(dialHost, portText))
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
	if u == nil {
		return "", errors.New("only absolute HTTP(S) URLs are allowed")
	}
	normalized := *u
	normalized.Scheme = strings.ToLower(normalized.Scheme)
	normalized.Fragment = ""
	normalized.RawFragment = ""
	if normalized.Host != "" {
		host := strings.ToLower(normalized.Hostname())
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		port := normalized.Port()
		if (normalized.Scheme == "http" && port == "80") || (normalized.Scheme == "https" && port == "443") {
			port = ""
		}
		if port != "" {
			normalized.Host = host + ":" + port
		} else {
			normalized.Host = host
		}
	}
	if normalized.Path == "" && normalized.RawPath == "" {
		normalized.Path = "/"
	}
	if err := cfg.ValidateURL(&normalized); err != nil {
		return "", err
	}
	s := normalized.String()
	if len(s) > maxURLLength {
		return "", errors.New("URL exceeds maximum length")
	}
	return s, nil
}

func isRedirect(s int) bool { return s == 301 || s == 302 || s == 303 || s == 307 || s == 308 }

func isHTMLContentType(raw string) bool {
	if raw == "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(raw)
	if err != nil {
		lower := strings.ToLower(raw)
		return strings.Contains(lower, "text/html") || strings.Contains(lower, "application/xhtml+xml")
	}
	return mediaType == "text/html" || mediaType == "application/xhtml+xml"
}

func extractHTMLMetadata(body []byte) (title string, baseHref string, links []string) {
	s := string(body)
	for i := 0; i < len(s); {
		lt := strings.IndexByte(s[i:], '<')
		if lt < 0 {
			break
		}
		i += lt
		if strings.HasPrefix(s[i:], "<!--") {
			end := strings.Index(s[i+4:], "-->")
			if end < 0 {
				break
			}
			i += 4 + end + 3
			continue
		}
		if i+1 < len(s) && (s[i+1] == '!' || s[i+1] == '?') {
			end := strings.IndexByte(s[i+2:], '>')
			if end < 0 {
				break
			}
			i += 2 + end + 1
			continue
		}
		p := i + 1
		for p < len(s) && isASCIIWhitespace(s[p]) {
			p++
		}
		if p < len(s) && s[p] == '/' {
			end := strings.IndexByte(s[p:], '>')
			if end < 0 {
				break
			}
			i = p + end + 1
			continue
		}
		nameStart := p
		for p < len(s) && isTagNameChar(s[p]) {
			p++
		}
		if p == nameStart {
			i++
			continue
		}
		tagName := strings.ToLower(s[nameStart:p])
		tagEnd := findTagEnd(s, p)
		if tagEnd < 0 {
			break
		}
		attrs := s[p:tagEnd]
		selfClosing := tagEnd > p && s[tagEnd-1] == '/'
		i = tagEnd + 1

		if !selfClosing && (tagName == "script" || tagName == "style" || tagName == "svg") {
			_, closeEnd := findClosingTag(s[i:], tagName)
			if closeEnd < 0 {
				break
			}
			i += closeEnd
			continue
		}
		if tagName == "title" && !selfClosing && title == "" {
			closeStart, closeEnd := findClosingTag(s[i:], "title")
			if closeStart >= 0 {
				rawTitle := html.UnescapeString(s[i : i+closeStart])
				title = strings.Join(strings.Fields(rawTitle), " ")
				i += closeEnd
			}
			continue
		}
		if tagName == "base" && baseHref == "" {
			if val, ok := findHTMLAttr(attrs, "href"); ok {
				baseHref = val
			}
			continue
		}
		if tagName == "a" || tagName == "area" {
			if val, ok := findHTMLAttr(attrs, "href"); ok {
				links = append(links, val)
			}
		}
	}
	return title, baseHref, links
}

func findTagEnd(s string, start int) int {
	var quote byte
	for i := start; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '>' {
			return i
		}
	}
	return -1
}

func findClosingTag(s, tagName string) (int, int) {
	lower := strings.ToLower(s)
	needle := "</" + tagName
	offset := 0
	for offset < len(lower) {
		idx := strings.Index(lower[offset:], needle)
		if idx < 0 {
			return -1, -1
		}
		pos := offset + idx
		after := pos + len(needle)
		for after < len(lower) && isASCIIWhitespace(lower[after]) {
			after++
		}
		if after < len(lower) && lower[after] == '>' {
			return pos, after + 1
		}
		offset = pos + len(needle)
	}
	return -1, -1
}

func findHTMLAttr(attrs, target string) (string, bool) {
	for p := 0; p < len(attrs); {
		for p < len(attrs) && (isASCIIWhitespace(attrs[p]) || attrs[p] == '/') {
			p++
		}
		nameStart := p
		for p < len(attrs) && !isASCIIWhitespace(attrs[p]) && attrs[p] != '=' && attrs[p] != '/' {
			p++
		}
		if p == nameStart {
			if p < len(attrs) {
				p++
			}
			continue
		}
		name := attrs[nameStart:p]
		for p < len(attrs) && isASCIIWhitespace(attrs[p]) {
			p++
		}
		if p >= len(attrs) || attrs[p] != '=' {
			continue
		}
		p++
		for p < len(attrs) && isASCIIWhitespace(attrs[p]) {
			p++
		}
		var val string
		if p < len(attrs) && (attrs[p] == '"' || attrs[p] == '\'') {
			q := attrs[p]
			p++
			end := strings.IndexByte(attrs[p:], q)
			if end < 0 {
				val = attrs[p:]
				p = len(attrs)
			} else {
				val = attrs[p : p+end]
				p += end + 1
			}
		} else {
			valStart := p
			for p < len(attrs) && !isASCIIWhitespace(attrs[p]) && attrs[p] != '>' {
				p++
			}
			val = attrs[valStart:p]
		}
		if strings.EqualFold(name, target) {
			cleaned := strings.TrimSpace(html.UnescapeString(val))
			if cleaned != "" {
				return cleaned, true
			}
		}
	}
	return "", false
}

func isASCIIWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n' || b == '\f'
}

func isTagNameChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '-' || b == ':'
}
