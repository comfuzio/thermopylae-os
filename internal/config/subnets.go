package config

// Subnets: addresses that a provider sends to a WAN in addition to its own.

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
)

// MaxSubnetAddresses is how many of them the router watches, together.
const MaxSubnetAddresses = 4096

// Outgoing lets devices go out with an address of their own.
type Outgoing struct {
	Address netip.Addr `json:"address"`
	// From are networks by name, and devices by address. A device comes before
	// its network.
	From []string `json:"from"`
}

// Extra are the addresses of a WAN's subnets that something uses. The router
// takes these as its own, and no other.
func (c *Config) Extra(w *WAN) (out []netip.Addr) {
	for _, o := range w.Outgoing {
		out = append(out, o.Address)
	}
	for _, f := range c.Forwards {
		if f.WAN == w.ID() && f.Address.IsValid() {
			out = append(out, f.Address)
		}
	}
	slices.SortFunc(out, netip.Addr.Compare)
	return slices.Compact(out)
}

// usable tells why an address cannot be used in addition to a WAN's own.
func (c *Config) usable(w *WAN, a netip.Addr) error {
	if w == nil {
		return errors.New("only an internet connection has several addresses")
	}
	if !slices.ContainsFunc(w.Subnets, func(s netip.Prefix) bool { return s.Contains(a) }) {
		return fmt.Errorf("%s is not in the subnets of WAN %s", a, w.ID())
	}
	if w.Addressing != "static" {
		return nil
	}
	if a == w.Address.Addr() {
		return fmt.Errorf("%s is WAN %s's own address, which is used without naming it", a, w.ID())
	}
	if a == w.Gateway {
		return fmt.Errorf("%s is the gateway of WAN %s", a, w.ID())
	}
	if n := w.Address.Masked(); n.Contains(a) && n.Bits() < 31 && (a == n.Addr() || !n.Contains(a.Next())) {
		return fmt.Errorf("%s is the first or the last address of %s, which no device can have", a, n)
	}
	return nil
}

func (c *Config) validateOutgoing(w *WAN) (errs []error) {
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf(f, a...)) }
	who, seen := map[string]bool{}, map[netip.Addr]bool{}
	for _, o := range w.Outgoing {
		if err := c.usable(w, o.Address); err != nil {
			bad("WAN %s: outgoing: %w", w.ID(), err)
		}
		if seen[o.Address] {
			bad("WAN %s: outgoing: %s is there twice", w.ID(), o.Address)
		}
		seen[o.Address] = true
		if len(o.From) == 0 {
			bad("WAN %s: outgoing: nobody uses %s", w.ID(), o.Address)
		}
		for _, f := range o.From {
			if who[f] {
				bad("WAN %s: outgoing: %s is there twice", w.ID(), f)
			}
			who[f] = true
			if a, err := netip.ParseAddr(f); err != nil {
				if c.Network(f) == nil {
					bad("WAN %s: outgoing: %q is neither a network nor an address", w.ID(), f)
				}
			} else if a.String() != f || !slices.ContainsFunc(c.Networks, func(n Network) bool { return n.Address.Contains(a) && n.Address.Addr() != a }) {
				bad("WAN %s: outgoing: %s is not a device in one of your networks", w.ID(), f)
			}
		}
	}
	return errs
}

func (c *Config) validateSubnets() (errs []error) {
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf(f, a...)) }
	var seen []netip.Prefix
	n := 0
	for _, w := range c.WANs {
		errs = append(errs, c.validateOutgoing(&w)...)
		if len(w.Subnets) > 0 && w.Service() {
			bad("WAN %s: subnets are only for an internet connection", w.ID())
		}
		for _, s := range w.Subnets {
			if !s.IsValid() || !s.Addr().Is4() || s != s.Masked() || s.Bits() < 20 {
				bad("WAN %s: subnet %s must be IPv4, start at its first address, and be a /20 or smaller", w.ID(), s)
				continue
			}
			for _, o := range seen {
				if o.Overlaps(s) {
					bad("WAN %s: subnets %s and %s overlap", w.ID(), o, s)
				}
			}
			for _, l := range c.Networks {
				if l.Address.IsValid() && l.Address.Overlaps(s) {
					bad("WAN %s: subnet %s overlaps with your network %s", w.ID(), s, l.Name)
				}
			}
			seen = append(seen, s)
			n += 1 << (32 - s.Bits())
		}
	}
	if n > MaxSubnetAddresses {
		bad("subnets: at most %d addresses together", MaxSubnetAddresses)
	}
	return errs
}
