package scope

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
)

type Config struct {
	AllowedHosts []string `json:"allowed_hosts"`
	SeedURLs     []string `json:"seed_urls"`
}

func Load(path string) (Config, error) {
	var c Config
	b, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	err = json.Unmarshal(b, &c)
	return c, err
}

func (c Config) Validate() error {
	if len(c.AllowedHosts) == 0 || len(c.SeedURLs) == 0 {
		return fmt.Errorf("scope must contain allowed_hosts and seed_urls")
	}
	for _, host := range c.AllowedHosts {
		if strings.TrimSpace(host) == "" || strings.ContainsAny(host, "/:@") {
			return fmt.Errorf("invalid allowed host %q", host)
		}
	}
	for _, raw := range c.SeedURLs {
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
			return fmt.Errorf("invalid seed URL %q: use http(s) URL", raw)
		}
		if !c.Allows(u.Hostname()) {
			return fmt.Errorf("seed URL host %q is outside allowed_hosts", u.Hostname())
		}
	}
	return nil
}

func (c Config) Allows(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if ip := net.ParseIP(host); ip != nil {
		for _, allowed := range c.AllowedHosts {
			if strings.EqualFold(host, allowed) {
				return true
			}
		}
		return false
	}
	for _, allowed := range c.AllowedHosts {
		a := strings.ToLower(strings.TrimSuffix(allowed, "."))
		if host == a || strings.HasSuffix(host, "."+a) {
			return true
		}
	}
	return false
}
