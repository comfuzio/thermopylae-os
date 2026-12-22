package config

// ZeroTier, an optional package: the networks the router joins, and what each
// may reach. SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"fmt"
	"net/netip"
	"regexp"
)

// ZeroTierNet is one ZeroTier network that the router is in. Its controller
// decides who may join and which addresses they get; the router only checks
// that they are inside Range, and leaves the network otherwise.
type ZeroTierNet struct {
	Name string `json:"name"` // ours; also its interface, zt-NAME
	ID   string `json:"id"`   // the network ID, 16 hexadecimal digits
	// Range is where its controller gives out addresses, as set there.
	Range    netip.Prefix `json:"range"`
	Manage   bool         `json:"manage,omitempty"`   // SSH and the web interface, from this network
	Networks []string     `json:"networks,omitempty"` // that its members may reach
}

// Dev is its interface.
func (z *ZeroTierNet) Dev() string { return "zt-" + z.Name }

// ZeroTierNetwork finds a joined network by its name.
func (c *Config) ZeroTierNetwork(name string) *ZeroTierNet {
	for i := range c.ZeroTier {
		if c.ZeroTier[i].Name == name {
			return &c.ZeroTier[i]
		}
	}
	return nil
}

var (
	zeroTierID   = regexp.MustCompile(`^[0-9a-f]{16}$`)
	zeroTierName = regexp.MustCompile(`^[a-z][a-z0-9]{0,11}$`)
)

const maxZeroTier = 8

func (c *Config) validateZeroTier(installed bool) (errs []error) {
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf("zerotier: "+f, a...)) }
	if len(c.ZeroTier) > 0 && !installed {
		bad("the package is not installed")
	}
	if len(c.ZeroTier) > maxZeroTier {
		bad("at most %d networks", maxZeroTier)
	}
	names, ids := map[string]bool{}, map[string]bool{}
	for _, z := range c.ZeroTier {
		if !zeroTierName.MatchString(z.Name) || names[z.Name] {
			bad("the name %q is not valid or used twice: up to 12 lower-case letters and digits, starting with a letter", z.Name)
		}
		if !zeroTierID.MatchString(z.ID) || ids[z.ID] {
			bad("%s: %q is not a network ID of 16 digits and letters a to f, or it is there twice", z.Name, z.ID)
		}
		names[z.Name], ids[z.ID] = true, true
		if !privateRange(z.Range, 30) {
			bad("%s: the range %s must be a private network, such as 10.147.17.0/24, as set in its controller", z.Name, z.Range)
		}
		on := map[string]bool{}
		for _, n := range z.Networks {
			if c.Network(n) == nil || on[n] {
				bad("%s: network %q does not exist, or is there twice", z.Name, n)
			}
			on[n] = true
		}
	}
	return errs
}

// privateRange tells whether r is a network (not an address in it) of at most
// /most bits inside the private ranges or 100.64.0.0/10. Anything else would
// take a part of the internet away from the router.
func privateRange(r netip.Prefix, most int) bool {
	if !r.IsValid() || !r.Addr().Is4() || r != r.Masked() || r.Bits() > most {
		return false
	}
	for _, p := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", Tailnet.String()} {
		q := netip.MustParsePrefix(p)
		if q.Bits() <= r.Bits() && q.Contains(r.Addr()) {
			return true
		}
	}
	return false
}
