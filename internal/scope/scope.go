package scope

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// Config describes the explicit network scope for a scan. Host entries are
// exact matches unless prefixed with "*.". Private and special-use destination
// IPs are denied unless they fall within an explicitly configured AllowedCIDR.
type Config struct {
	AllowedHosts []string `json:"allowed_hosts"`
	AllowedPorts []int    `json:"allowed_ports,omitempty"`
	AllowedCIDRs []string `json:"allowed_cidrs,omitempty"`
	SeedURLs     []string `json:"seed_urls"`
}

func Load(path string) (Config, error) {
	var c Config
	b, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("decode scope: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return c, fmt.Errorf("decode scope: unexpected trailing JSON data")
	}
	return c, nil
}

// Validate checks scope entries and all seed URLs before any network request.
func (c Config) Validate() error {
	if len(c.AllowedHosts) == 0 || len(c.SeedURLs) == 0 {
		return fmt.Errorf("scope must contain allowed_hosts and seed_urls")
	}
	for _, raw := range c.AllowedHosts {
		host := strings.TrimSpace(raw)
		if host == "" || host != raw {
			return fmt.Errorf("invalid allowed host %q", raw)
		}
		if strings.HasPrefix(host, "*.") {
			host = strings.TrimPrefix(host, "*.")
		} else if strings.Contains(host, "*") {
			return fmt.Errorf("wildcard must use the form *.example.com: %q", raw)
		}
		if err := validateHost(host); err != nil {
			return fmt.Errorf("invalid allowed host %q: %w", raw, err)
		}
	}
	for _, port := range c.AllowedPorts {
		if port < 1 || port > 65535 {
			return fmt.Errorf("invalid allowed port %d", port)
		}
	}
	for _, raw := range c.AllowedCIDRs {
		if _, _, err := net.ParseCIDR(raw); err != nil {
			return fmt.Errorf("invalid allowed_cidrs entry %q: %w", raw, err)
		}
	}
	for _, raw := range c.SeedURLs {
		u, err := url.Parse(raw)
		if err != nil {
			return fmt.Errorf("invalid seed URL %q: %w", raw, err)
		}
		if err := c.ValidateURL(u); err != nil {
			return fmt.Errorf("invalid seed URL %q: %w", raw, err)
		}
	}
	return nil
}

// AllowsHost performs exact matching by default. Wildcards must be explicit.
func (c Config) AllowsHost(host string) bool {
	host = normalizeHost(host)
	if host == "" {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		for _, raw := range c.AllowedHosts {
			if allowedIP := net.ParseIP(normalizeHost(raw)); allowedIP != nil && ip.Equal(allowedIP) {
				return true
			}
		}
		return false
	}
	for _, raw := range c.AllowedHosts {
		allowed := normalizeHost(raw)
		if strings.HasPrefix(allowed, "*.") {
			suffix := strings.TrimPrefix(allowed, "*")
			if strings.HasSuffix(host, suffix) && host != strings.TrimPrefix(suffix, ".") {
				return true
			}
			continue
		}
		if host == allowed {
			return true
		}
	}
	return false
}

// AllowsPort applies an explicit allowlist. If no ports are configured, only
// the standard HTTP and HTTPS ports are permitted.
func (c Config) AllowsPort(port int) bool {
	if port < 1 || port > 65535 {
		return false
	}
	allowed := c.AllowedPorts
	if len(allowed) == 0 {
		allowed = []int{80, 443}
	}
	for _, candidate := range allowed {
		if candidate == port {
			return true
		}
	}
	return false
}

// ValidateURL verifies scheme, userinfo, hostname, and destination port.
func (c Config) ValidateURL(u *url.URL) error {
	if u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return fmt.Errorf("only absolute HTTP(S) URLs are allowed")
	}
	if u.User != nil {
		return fmt.Errorf("URLs containing credentials are not allowed")
	}
	if !c.AllowsHost(u.Hostname()) {
		return fmt.Errorf("host %q is outside allowed_hosts", u.Hostname())
	}
	port := 80
	if u.Scheme == "https" {
		port = 443
	}
	if u.Port() != "" {
		if !isASCIIUint(u.Port()) {
			return fmt.Errorf("invalid URL port %q", u.Port())
		}
		parsed, err := strconv.Atoi(u.Port())
		if err != nil || parsed < 1 || parsed > 65535 {
			return fmt.Errorf("invalid URL port %q", u.Port())
		}
		port = parsed
	}
	if !c.AllowsPort(port) {
		return fmt.Errorf("port %d is outside allowed_ports", port)
	}
	return nil
}

// AllowsIP blocks private, loopback, link-local, multicast, unspecified, and
// selected special-use ranges unless the address is explicitly authorized by
// AllowedCIDRs. Public unicast IPs are allowed when the hostname is in scope.
func (c Config) AllowsIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	if !ip.IsGlobalUnicast() || ip.IsUnspecified() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsPrivate() {
		return c.inAllowedCIDR(ip)
	}
	for _, block := range specialUseNets {
		if block.Contains(ip) {
			return c.inAllowedCIDR(ip)
		}
	}
	return true
}

func (c Config) inAllowedCIDR(ip net.IP) bool {
	if ip == nil {
		return false
	}
	for _, raw := range c.AllowedCIDRs {
		_, network, err := net.ParseCIDR(raw)
		if err == nil && network.Contains(ip) {
			return true
		}
	}
	return false
}

func validateHost(host string) error {
	host = normalizeHost(host)
	if host == "" {
		return fmt.Errorf("host is empty")
	}
	if net.ParseIP(host) != nil {
		return nil
	}
	if strings.ContainsAny(host, "/:@% []\t\r\n") {
		return fmt.Errorf("host contains invalid characters")
	}
	if len(host) > 253 {
		return fmt.Errorf("DNS name is too long")
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return fmt.Errorf("invalid DNS label")
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '-' {
				return fmt.Errorf("DNS names must use ASCII letters, digits, and hyphens")
			}
		}
	}
	return nil
}

func normalizeHost(host string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
}

func isASCIIUint(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

var specialUseNets = func() []*net.IPNet {
	cidrs := []string{
		"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24",
		"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
		"192.88.99.0/24", "100::/64", "2001::/23", "2001:db8::/32",
		"2002::/16", "64:ff9b::/96", "64:ff9b:1::/48", "fec0::/10",
	}
	nets := make([]*net.IPNet, 0, len(cidrs))
	for _, raw := range cidrs {
		_, block, err := net.ParseCIDR(raw)
		if err != nil {
			panic(fmt.Sprintf("invalid built-in CIDR %q: %v", raw, err))
		}
		nets = append(nets, block)
	}
	return nets
}()
