package config

import (
	"fmt"
	"net/netip"
	"net/url"

	"github.com/comfuzio/thermopylae-os/internal/packages"
)

// Package is an optional program that runs on the router, see package packages.
type Package struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// Tailscale is what the router offers to a tailnet. Logging in is not part of
// the configuration: the key it results in lives with the program's own data.
type Tailscale struct {
	ControlURL string   `json:"control_url,omitempty"` // a Headscale server; empty: Tailscale's
	Hostname   string   `json:"hostname,omitempty"`    // empty: the router's
	Manage     bool     `json:"manage,omitempty"`      // SSH and the web interface, from the tailnet
	Networks   []string `json:"networks,omitempty"`    // that the tailnet may reach
}

const TailscaleDev = "tailscale0"

// Tailnet is where tailnets take their addresses from. NetBird does, too.
var Tailnet = netip.MustParsePrefix("100.64.0.0/10")

// Package returns the version of a package the router should run, or "".
func (c *Config) Package(name string) string {
	for _, p := range c.Packages {
		if p.Name == name {
			return p.Version
		}
	}
	return ""
}

// SetPackage adds a package, or changes its version.
func (c *Config) SetPackage(name, version string) {
	for i := range c.Packages {
		if c.Packages[i].Name == name {
			c.Packages[i].Version = version
			return
		}
	}
	c.Packages = append(c.Packages, Package{name, version})
}

func (c *Config) validatePackages() (errs []error) {
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf(f, a...)) }
	seen := map[string]bool{}
	for _, p := range c.Packages {
		switch {
		case packages.Find(p.Name) == nil:
			bad("there is no package %q", p.Name)
		case seen[p.Name]:
			bad("package %s is there twice", p.Name)
		case !packages.Version.MatchString(p.Version):
			bad("package %s: %q is not a version", p.Name, p.Version)
		}
		seen[p.Name] = true
	}
	if seen["tailscale"] {
		for _, n := range c.Networks {
			if n.Address.IsValid() && n.Address.Overlaps(Tailnet) {
				bad("network %s uses addresses that Tailscale needs (%s), please change that network", n.Name, Tailnet)
			}
		}
	}
	t := c.Tailscale
	if t == nil {
		return errs
	}
	if !seen["tailscale"] {
		bad("tailscale: the package is not installed")
	}
	if t.Hostname != "" && !hostRe.MatchString(t.Hostname) {
		bad("tailscale: the name %q is not valid", t.Hostname)
	}
	if t.ControlURL != "" {
		// Without TLS is possible, as Tailscale encrypts this connection itself.
		u, err := url.Parse(t.ControlURL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
			bad("tailscale: the server must look like https://headscale.example.eu")
		}
	}
	on := map[string]bool{}
	for _, n := range t.Networks {
		if c.Network(n) == nil || on[n] {
			bad("tailscale: network %q does not exist, or is there twice", n)
		}
		on[n] = true
	}
	return errs
}
