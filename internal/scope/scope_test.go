package scope

import (
	"net"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestHostMatchingIsExactUnlessWildcardConfigured(t *testing.T) {
	cfg := Config{AllowedHosts: []string{"example.com"}}
	if !cfg.AllowsHost("example.com") || cfg.AllowsHost("admin.example.com") || cfg.AllowsHost("notexample.com") {
		t.Fatal("exact host policy accepted an unexpected hostname")
	}
	wild := Config{AllowedHosts: []string{"*.example.com"}}
	if !wild.AllowsHost("admin.example.com") || !wild.AllowsHost("deep.admin.example.com") || wild.AllowsHost("example.com") || wild.AllowsHost("notexample.com") {
		t.Fatal("explicit wildcard matching is incorrect")
	}
}

func TestValidateURLRejectsCredentialsAndUnapprovedPorts(t *testing.T) {
	cfg := Config{AllowedHosts: []string{"example.com"}}
	withCredentials, _ := url.Parse("https://user:pass@example.com/")
	if err := cfg.ValidateURL(withCredentials); err == nil {
		t.Fatal("expected URL credentials to be rejected")
	}
	customPort, _ := url.Parse("https://example.com:8443/")
	if err := cfg.ValidateURL(customPort); err == nil {
		t.Fatal("expected unapproved port to be rejected")
	}
	cfg.AllowedPorts = []int{443, 8443}
	if err := cfg.ValidateURL(customPort); err != nil {
		t.Fatalf("expected explicitly allowed port: %v", err)
	}
}

func TestPrivateIPRequiresExplicitCIDR(t *testing.T) {
	ip := net.ParseIP("127.0.0.1")
	cfg := Config{}
	if cfg.AllowsIP(ip) {
		t.Fatal("loopback must be blocked by default")
	}
	cfg.AllowedCIDRs = []string{"127.0.0.0/8"}
	if !cfg.AllowsIP(ip) {
		t.Fatal("explicitly authorized loopback CIDR should be allowed")
	}
	if cfg.AllowsIP(net.ParseIP("169.254.169.254")) {
		t.Fatal("link-local metadata address should remain blocked without a matching CIDR")
	}
}

func TestValidateRejectsMalformedWildcardAndSeedOutsideScope(t *testing.T) {
	badWildcard := Config{AllowedHosts: []string{"api.*.example.com"}, SeedURLs: []string{"https://api.example.com/"}}
	if err := badWildcard.Validate(); err == nil {
		t.Fatal("expected malformed wildcard to be rejected")
	}
	outside := Config{AllowedHosts: []string{"example.com"}, SeedURLs: []string{"https://other.example.net/"}}
	if err := outside.Validate(); err == nil {
		t.Fatal("expected out-of-scope seed to be rejected")
	}
}

func TestIPv6AllowedHostValidation(t *testing.T) {
	cfg := Config{AllowedHosts: []string{"::1"}, AllowedPorts: []int{8080}, AllowedCIDRs: []string{"::1/128"}, SeedURLs: []string{"http://[::1]:8080/"}}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected IPv6 loopback scope to validate: %v", err)
	}
	if !cfg.AllowsHost("::1") || !cfg.AllowsIP(net.ParseIP("::1")) {
		t.Fatal("expected explicitly scoped IPv6 loopback to be allowed")
	}
}

func TestWildcardCannotTargetAnIP(t *testing.T) {
	cfg := Config{AllowedHosts: []string{"*.127.0.0.1"}, SeedURLs: []string{"http://127.0.0.1/"}}
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected wildcard IP scope to be rejected")
	}
}

func TestLoadRejectsUnknownFieldsAndTrailingData(t *testing.T) {
	dir := t.TempDir()
	typoPath := filepath.Join(dir, "typo.json")
	if err := os.WriteFile(typoPath, []byte(`{"allowed_hosts":["example.com"],"allowed_port":[8443],"seed_urls":["https://example.com/"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(typoPath); err == nil {
		t.Fatal("expected unknown field allowed_port to be rejected")
	}

	trailingPath := filepath.Join(dir, "trailing.json")
	if err := os.WriteFile(trailingPath, []byte(`{"allowed_hosts":["example.com"],"seed_urls":["https://example.com/"]}{}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(trailingPath); err == nil {
		t.Fatal("expected trailing JSON data to be rejected")
	}

	validPath := filepath.Join(dir, "valid.json")
	if err := os.WriteFile(validPath, []byte(`{"allowed_hosts":["example.com"],"allowed_ports":[443],"seed_urls":["https://example.com/"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(validPath); err != nil {
		t.Fatalf("expected valid scope to load: %v", err)
	}
}

func TestAllowsHostNormalizesIPv6AndBlocksAdditionalSpecialUseIPs(t *testing.T) {
	cfg := Config{AllowedHosts: []string{"2001:0db8::1"}}
	if !cfg.AllowsHost("2001:db8::1") {
		t.Fatal("expected canonical IPv6 equality match")
	}
	for _, rawIP := range []string{"64:ff9b::7f00:1", "100::1", "fec0::1"} {
		if cfg.AllowsIP(net.ParseIP(rawIP)) {
			t.Fatalf("expected special-use IP %s to be blocked without explicit CIDR", rawIP)
		}
	}
}
