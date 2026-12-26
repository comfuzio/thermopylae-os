package config

// Subnets: addresses that a provider sends to a WAN in addition to its own.

import (
	"fmt"
	"net/netip"
)

// MaxSubnetAddresses is how many of them the router watches, together.
const MaxSubnetAddresses = 4096

func (c *Config) validateSubnets() (errs []error) {
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf(f, a...)) }
	var seen []netip.Prefix
	n := 0
	for _, w := range c.WANs {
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
