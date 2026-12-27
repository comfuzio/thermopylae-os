package config

import (
	"fmt"
	"net/netip"
	"slices"
)

// IPv6 of a network: the same subnet number in every prefix the providers delegate.
type NetIPv6 struct {
	// Subnet picks the /64: with a delegated 2001:db8:100::/56, subnet 10 is
	// 2001:db8:100:a::/64. A provider that delegates a /64 serves only subnet 0.
	Subnet int `json:"subnet"`
}

// IPv6 values of a WAN.
const (
	IPv6Auto   = "auto"   // router advertisements, and DHCPv6 for an address and a prefix
	IPv6Static = "static" // address6, gateway6 and prefix6, as hosting providers assign them
)

// HasIPv6 tells whether a WAN is to carry IPv6.
func (w *WAN) HasIPv6() bool { return w.IPv6 != "" }

// Subnet64 is subnet n of a delegated prefix, if it fits.
func Subnet64(delegated netip.Prefix, n int) (netip.Prefix, bool) {
	if !delegated.IsValid() || !delegated.Addr().Is6() || delegated.Bits() > 64 || n < 0 || n >= 1<<(64-delegated.Bits()) {
		return netip.Prefix{}, false
	}
	a := delegated.Masked().Addr().As16()
	// The subnet number fills the bits between the delegation and /64.
	v := uint64(a[0])<<56 | uint64(a[1])<<48 | uint64(a[2])<<40 | uint64(a[3])<<32 | uint64(a[4])<<24 | uint64(a[5])<<16 | uint64(a[6])<<8 | uint64(a[7])
	v |= uint64(n)
	for i := range 8 {
		a[i] = byte(v >> (56 - 8*i))
	}
	return netip.PrefixFrom(netip.AddrFrom16(a), 64), true
}

// HasIPv6 tells whether a WAN or VPN can carry IPv6.
func (c *Config) HasIPv6(name string) bool {
	if w := c.WAN(name); w != nil {
		return w.HasIPv6()
	}
	if v := c.VPN(name); v != nil {
		return v.Address6.IsValid()
	}
	return false
}

// NoIPv6 explains why a network gets no IPv6, or is empty if it gets it.
// A network that uses a VPN must never send IPv6 past the tunnel.
func (c *Config) NoIPv6(n *Network) string {
	if n.IPv6 == nil {
		return "IPv6 is off for this network"
	}
	if !slices.ContainsFunc(c.WANs, func(w WAN) bool { return w.HasIPv6() }) {
		return "no internet connection has IPv6"
	}
	for _, r := range c.Rules {
		if !c.UsesVPN(r.Via) || (r.Network != "" && r.Network != n.Name) {
			continue
		}
		if r.Source.IsValid() {
			if n.Address.Overlaps(r.Source) {
				// Its devices' IPv6 addresses are unknown, so their IPv6 would pass the tunnel.
				return fmt.Sprintf("some of its devices use the VPN %s by their IPv4 address", r.Via)
			}
			continue
		}
		if r.whole() && !c.viaIPv6(r.Via) {
			return fmt.Sprintf("it uses the VPN %s, which has no IPv6", r.Via)
		}
	}
	return ""
}

// viaIPv6 tells whether every VPN a rule target can use carries IPv6.
func (c *Config) viaIPv6(via string) bool {
	if c.VPN(via) != nil {
		return c.HasIPv6(via)
	}
	for _, g := range c.Groups {
		if g.Name != via {
			continue
		}
		for _, m := range g.Members {
			if c.VPN(m.WAN) != nil && !c.HasIPv6(m.WAN) {
				return false
			}
		}
	}
	return true
}

// Target is where the whole traffic of a network goes: the first rule that
// covers all of it, or the default group.
func (c *Config) Target(n *Network) string {
	for _, r := range c.Rules {
		if r.whole() && !r.Source.IsValid() && (r.Network == "" || r.Network == n.Name) {
			return r.Via
		}
	}
	return DefaultGroup
}

// validateStatic6 checks what a provider assigned for good. Many route a subnet to
// a server and are fe80::1 themselves: then an address of its own is not needed.
func (w *WAN) validateStatic6() (errs []error) {
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf(f, a...)) }
	real6 := func(a netip.Addr) bool { return a.Is6() && !a.Is4In6() && a.Zone() == "" }
	usable := func(a netip.Addr) bool { return real6(a) && a.IsGlobalUnicast() }
	if w.Addressing == "pppoe" {
		bad("static IPv6 needs a connection without PPPoE; use auto")
	}
	if !real6(w.Gateway6) || !usable(w.Gateway6) && !w.Gateway6.IsLinkLocalUnicast() {
		bad("static IPv6 needs gateway6, an address such as fe80::1")
		return errs
	}
	a := w.Address6
	if a.IsValid() && !usable(a.Addr()) && !(real6(a.Addr()) && a.Addr().IsLinkLocalUnicast()) {
		bad("address6 %s is not an IPv6 address for the router", a)
	} else if a.IsValid() && a.Addr() == w.Gateway6 {
		bad("address6 and gateway6 are the same")
	} else if !w.Gateway6.IsLinkLocalUnicast() && !(a.IsValid() && a.Contains(w.Gateway6)) {
		bad("gateway6 %s must begin with fe80, or be in the subnet of address6", w.Gateway6)
	}
	if p := w.Prefix6; p.IsValid() {
		if !usable(p.Addr()) || p.Bits() < 32 || p.Bits() > 64 {
			bad("prefix6 %s must be an IPv6 subnet of /32 to /64", p)
		} else if p != p.Masked() {
			bad("prefix6 %s has bits set after the prefix, use %s", p, p.Masked())
		}
	} else if !a.IsValid() || a.Addr().IsLinkLocalUnicast() || a.Addr().IsPrivate() {
		bad("static IPv6 needs prefix6, or an address6 that the internet reaches")
	}
	return errs
}

func (c *Config) validateIPv6() (errs []error) {
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf(f, a...)) }
	subnets := map[int]string{}
	for _, n := range c.Networks {
		if n.IPv6 == nil {
			continue
		}
		s := n.IPv6.Subnet
		if s < 0 || s > 0xffff {
			bad("network %s: the IPv6 subnet must be between 0 and 65535", n.Name)
		} else if o, dup := subnets[s]; dup {
			bad("networks %s and %s use the same IPv6 subnet %d", o, n.Name, s)
		}
		subnets[s] = n.Name
	}
	for i := range c.WANs {
		w := &c.WANs[i]
		switch w.IPv6 {
		case IPv6Static:
			for _, err := range w.validateStatic6() {
				bad("WAN %s: %w", w.ID(), err)
			}
			for _, o := range c.WANs[:i] {
				if o.Prefix6.IsValid() && w.Prefix6.IsValid() && o.Prefix6.Overlaps(w.Prefix6) {
					bad("WANs %s and %s have the same IPv6 addresses in prefix6", o.ID(), w.ID())
				}
			}
		case "", IPv6Auto:
			if w.Address6.IsValid() || w.Gateway6.IsValid() || w.Prefix6.IsValid() {
				bad("WAN %s: address6, gateway6 and prefix6 need \"ipv6\": \"static\"", w.ID())
			}
		default:
			bad("WAN %s: ipv6 must be auto or static, or left out", w.ID())
		}
	}
	for _, v := range c.VPNs {
		if a := v.Address6; a.IsValid() && (!a.Is6() || a.Is4In6() || a.IsLinkLocalUnicast() || a.IsMulticast() || a.IsUnspecified() || a.Zone() != "") {
			bad("VPN %s: address6 %s is not an IPv6 address the tunnel can use", v.Name, a)
		}
	}
	return errs
}
