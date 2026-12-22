package config

import (
	"fmt"
	"net/netip"
	"net/url"
	"slices"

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

// NetBird is what the router offers to a NetBird network. As with Tailscale,
// logging in is not part of the configuration, and a setup key is never kept.
type NetBird struct {
	ManagementURL string   `json:"management_url,omitempty"` // your own server; empty: NetBird's
	Hostname      string   `json:"hostname,omitempty"`       // when it joins; empty: the router's
	Manage        bool     `json:"manage,omitempty"`         // SSH and the web interface, from NetBird
	Networks      []string `json:"networks,omitempty"`       // that NetBird peers may reach
	// Range is where the NetBird network takes its addresses from, as set in
	// its dashboard. Left out: Tailnet, NetBird's default.
	Range netip.Prefix `json:"range,omitzero"`
}

// NetBirdRange is Range with its default.
func (c *Config) NetBirdRange() netip.Prefix {
	if c.NetBird == nil || !c.NetBird.Range.IsValid() {
		return Tailnet
	}
	return c.NetBird.Range
}

// CrowdSec is whom the router keeps out, besides those it notices itself.
type CrowdSec struct {
	// Community is the list of addresses that other users of CrowdSec noticed:
	// off (default): CrowdSec talks to nobody; receive: the short list;
	// share: also tell CrowdSec whom this router noticed, for the full list.
	Community string   `json:"community,omitempty"`
	Allow     []string `json:"allow,omitempty"` // addresses and networks it never blocks
}

// CommunityMode is Community with its default.
func (c *Config) CommunityMode() string {
	if c.CrowdSec == nil || c.CrowdSec.Community == "" {
		return "off"
	}
	return c.CrowdSec.Community
}

// Suricata looks into the traffic for known attacks and malware.
type Suricata struct {
	// Mode ids (default): it reads a copy of the traffic and tells. ips: the
	// traffic waits for it, and it also stops connections of malware and
	// attacks. If Suricata stops, traffic flows without it.
	Mode   string `json:"mode,omitempty"`
	Ignore []int  `json:"ignore,omitempty"` // rules turned off, by their number (sid)
}

// SuricataMode is Mode with its default.
func (c *Config) SuricataMode() string {
	if c.Suricata == nil || c.Suricata.Mode == "" {
		return "ids"
	}
	return c.Suricata.Mode
}

// AllowEntry reads an address or a network.
func AllowEntry(s string) (netip.Prefix, error) {
	if a, err := netip.ParseAddr(s); err == nil && a.Zone() == "" {
		a = a.Unmap()
		return netip.PrefixFrom(a, a.BitLen()), nil
	}
	p, err := netip.ParsePrefix(s)
	if err != nil || p.Bits() == 0 || p.Addr().Is4In6() {
		return p, fmt.Errorf("%q is not an address or a network", s)
	}
	return p.Masked(), nil
}

const (
	TailscaleDev = "tailscale0"
	NetBirdDev   = "wt0"
	NetBirdCloud = "https://api.netbird.io:443"
)

// Tailnet is where tailnets take their addresses from. NetBird does, too,
// unless its network has another range.
var Tailnet = netip.MustParsePrefix("100.64.0.0/10")

// TailnetV6 is where Tailscale, and Headscale unless told otherwise, take
// IPv6 addresses from. NetBird runs without IPv6 here.
var TailnetV6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")

// serverURL accepts https://host[:port] and http://host[:port], nothing else.
// Without TLS is possible, as both programs encrypt this connection themselves.
func serverURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && (u.Path == "" || u.Path == "/")
}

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
	if seen["tailscale"] && seen["netbird"] && c.NetBirdRange().Overlaps(Tailnet) {
		bad("Tailscale and NetBird both use addresses in %s: give NetBird another range in its dashboard, under Settings, Networks, then enter it here as the range of netbird", Tailnet)
	}
	for name, r := range map[string]netip.Prefix{"tailscale": Tailnet, "netbird": c.NetBirdRange()} {
		if !seen[name] {
			continue
		}
		for _, n := range c.Networks {
			if n.Address.IsValid() && n.Address.Overlaps(r) {
				bad("network %s uses addresses that %s needs (%s), please change that network", n.Name, packages.Find(name).Title, r)
			}
		}
	}
	errs = append(errs, c.validateNetBird(seen["netbird"])...)
	if x := c.CrowdSec; x != nil {
		if !seen["crowdsec"] {
			bad("crowdsec: the package is not installed")
		}
		if !slices.Contains([]string{"", "off", "receive", "share"}, x.Community) {
			bad("crowdsec: community must be off, receive or share")
		}
		if len(x.Allow) > 200 {
			bad("crowdsec: at most 200 addresses to never block")
		}
		for _, a := range x.Allow {
			if _, err := AllowEntry(a); err != nil {
				bad("crowdsec: %v", err)
			}
		}
	}
	if x := c.Suricata; x != nil {
		if !seen["suricata"] {
			bad("suricata: the package is not installed")
		}
		if !slices.Contains([]string{"", "ids", "ips"}, x.Mode) {
			bad("suricata: mode must be ids or ips")
		}
		if len(x.Ignore) > 1000 {
			bad("suricata: at most 1000 rules turned off")
		}
		for i, n := range x.Ignore {
			if n < 1 || n > 1<<31-1 || slices.Contains(x.Ignore[:i], n) {
				bad("suricata: %d is not the number of a rule, or is there twice", n)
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
	if t.ControlURL != "" && !serverURL(t.ControlURL) {
		bad("tailscale: the server must look like https://headscale.example.eu")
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

func (c *Config) validateNetBird(installed bool) (errs []error) {
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf(f, a...)) }
	b := c.NetBird
	if b == nil {
		return nil
	}
	if !installed {
		bad("netbird: the package is not installed")
	}
	if b.Hostname != "" && !hostRe.MatchString(b.Hostname) {
		bad("netbird: the name %q is not valid", b.Hostname)
	}
	if b.ManagementURL != "" && !serverURL(b.ManagementURL) {
		bad("netbird: the server must look like https://netbird.example.eu")
	}
	if r := b.Range; r.IsValid() {
		errs = append(errs, c.validateRange(r)...)
	}
	on := map[string]bool{}
	for _, n := range b.Networks {
		if c.Network(n) == nil || on[n] {
			bad("netbird: network %q does not exist, or is there twice", n)
		}
		on[n] = true
	}
	return errs
}

// validateRange checks a range that a NetBird network was moved to. NetBird
// itself takes /24 or larger. Private addresses only: anything else would take
// a part of the internet away from the router.
func (c *Config) validateRange(r netip.Prefix) (errs []error) {
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf("netbird: the range "+f, a...)) }
	private := false
	for _, p := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", Tailnet.String()} {
		q := netip.MustParsePrefix(p)
		private = private || q.Bits() <= r.Bits() && q.Contains(r.Addr())
	}
	if !private || r.Bits() > 24 || r != r.Masked() {
		bad("%s must be a private one of /24 or larger, like 10.100.0.0/16", r)
		return errs
	}
	for _, w := range c.WANs {
		if w.Address.IsValid() && w.Address.Overlaps(r) {
			bad("%s overlaps WAN %s", r, w.ID())
		}
		for _, p := range w.Only {
			if p.IsValid() && p.Overlaps(r) {
				bad("%s overlaps what WAN %s is for", r, w.ID())
			}
		}
	}
	for _, v := range c.VPNs {
		if r.Contains(v.Address) || r.Contains(v.DNS) {
			bad("%s contains an address of VPN %s", r, v.Name)
		}
	}
	return errs
}
