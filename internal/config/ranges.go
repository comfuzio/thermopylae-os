package config

// Addresses that the router itself, the provider or a package brings along.
// Every check of whether two of them collide is here, and so is the choice of
// a free range for whatever the router may place itself. The web interface has
// the same rules in web/src/lib/ranges.ts; testdata/ranges.json keeps the two
// in step. SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"fmt"
	"net/netip"
)

// The kinds of Use.
const (
	UseNetwork   = "network"   // one of your networks (a LAN or VLAN)
	UseWAN       = "wan"       // the fixed address of a WAN
	UseService   = "service"   // what a service of the provider, such as TV, is for
	UseVPN       = "vpn"       // an address in a tunnel to a VPN provider
	UseTailscale = "tailscale" // the range of the tailnet
	UseNetBird   = "netbird"   // the range of the NetBird network
	UseZeroTier  = "zerotier"  // the range of a ZeroTier network
	UseWGServer  = "wgserver"  // the range of one of the router's own WireGuard servers
)

// Use is one range that something on the router needs for itself.
type Use struct {
	Kind  string       `json:"kind"`
	Name  string       `json:"name,omitempty"` // of the network, WAN, VPN or server
	Range netip.Prefix `json:"range"`
}

func (u Use) String() string {
	switch u.Kind {
	case UseNetwork:
		return "network " + u.Name
	case UseWAN:
		return "WAN " + u.Name
	case UseService:
		return "the service of WAN " + u.Name
	case UseVPN:
		return "VPN " + u.Name
	case UseTailscale:
		return "Tailscale"
	case UseNetBird:
		return "NetBird"
	case UseZeroTier:
		return "ZeroTier network " + u.Name
	case UseWGServer:
		return "WireGuard server " + u.Name
	}
	return u.Kind
}

// fix tells how a range can be changed, and how easily: the side with the
// higher number is the one to change.
func (u Use) fix() (int, string) {
	switch u.Kind {
	case UseNetwork:
		return 4, "change the address of network " + u.Name
	case UseWGServer:
		return 4, "change the range of WireGuard server " + u.Name
	case UseNetBird:
		return 3, "give NetBird another range in its dashboard, under Settings, Networks, then enter it here as the range of netbird"
	case UseZeroTier:
		return 3, "give ZeroTier network " + u.Name + " another range in its controller"
	case UseTailscale:
		return 1, "limit Tailscale to another part of 100.64.0.0/10 with an IP pool in its admin console, then enter it here as the range of tailscale"
	case UseVPN:
		return 2, "ask your VPN provider for a configuration with other addresses"
	}
	return 0, "this range is fixed"
}

// clash tells whether two kinds may not share addresses. Most may not. These may:
// - VPN providers: they often give every customer the same address, and each
// tunnel is a path of its own;
// - WANs and services: a provider's lines and services can be in one network;
// - Tailscale and the provider: Tailscale gives each device one address, so the
// provider's carrier-grade NAT addresses (100.64.0.0/10) can share the range.
func clash(a, b string) bool {
	if a > b {
		a, b = b, a
	}
	switch a + "/" + b {
	case "vpn/vpn", "wan/wan", "service/wan", "service/service", "tailscale/wan", "service/tailscale":
		return false
	}
	return true
}

// Conflict is two uses of the same addresses.
type Conflict struct{ A, B Use }

func (x Conflict) Error() string {
	ra, fa := x.A.fix()
	rb, fb := x.B.fix()
	f := fb
	if ra > rb {
		f = fa
	}
	if x.is(UseTailscale, UseNetBird) {
		// Both take a part of the same large range, so often there is room for both.
		f = "enter the range that each of them really uses. NetBird's is in its dashboard, under Settings, Networks. Tailscale can be limited to a part of 100.64.0.0/10 with an IP pool in its admin console"
	}
	return fmt.Sprintf("%s (%s) and %s (%s) overlap: %s", x.A, short(x.A.Range), x.B, short(x.B.Range), f)
}

func (x Conflict) is(a, b string) bool {
	return x.A.Kind == a && x.B.Kind == b || x.A.Kind == b && x.B.Kind == a
}

// short writes a single address without its /32.
func short(p netip.Prefix) string {
	if p.IsSingleIP() {
		return p.Addr().String()
	}
	return p.String()
}

// Uses lists every range the configuration takes. Only valid IPv4 ranges are
// there: anything else is refused elsewhere.
func (c *Config) Uses() (out []Use) {
	add := func(kind, name string, p netip.Prefix) {
		if p.IsValid() && p.Addr().Is4() {
			out = append(out, Use{kind, name, p.Masked()})
		}
	}
	host := func(a netip.Addr) netip.Prefix {
		if !a.IsValid() {
			return netip.Prefix{}
		}
		return netip.PrefixFrom(a, a.BitLen())
	}
	for _, n := range c.Networks {
		add(UseNetwork, n.Name, n.Address)
	}
	for _, w := range c.WANs {
		if w.Addressing == "static" {
			add(UseWAN, w.ID(), w.Address)
		}
		for _, p := range w.Only {
			if p.Bits() > 0 {
				add(UseService, w.ID(), p)
			}
		}
	}
	for _, v := range c.VPNs {
		add(UseVPN, v.Name, host(v.Address))
		if v.DNS != v.Address {
			add(UseVPN, v.Name, host(v.DNS))
		}
	}
	if c.Package("tailscale") != "" {
		add(UseTailscale, "", c.TailscaleRange())
	}
	if c.Package("netbird") != "" {
		add(UseNetBird, "", c.NetBirdRange())
	}
	for _, z := range c.ZeroTier {
		add(UseZeroTier, z.Name, z.Range)
	}
	for _, w := range c.WireGuard {
		add(UseWGServer, w.Name, w.Range)
	}
	return out
}

// Conflicts finds every pair of uses that collide, each pair once.
func Conflicts(uses []Use) (out []Conflict) {
	for i, a := range uses {
		for _, b := range uses[i+1:] {
			if collide(a, b) {
				out = append(out, Conflict{a, b})
			}
		}
	}
	return out
}

// Conflicts finds every pair of ranges in the configuration that collide.
func (c *Config) Conflicts() []Conflict { return Conflicts(c.Uses()) }

// Fits tells whether a use could be added without a conflict.
func Fits(uses []Use, u Use) bool { return len(Against(uses, u)) == 0 }

// Against lists the uses that a use collides with.
func Against(uses []Use, u Use) (out []Use) {
	for _, b := range uses {
		if collide(u, b) {
			out = append(out, b)
		}
	}
	return out
}

func collide(a, b Use) bool {
	return a.Range.Overlaps(b.Range) && clash(a.Kind, b.Kind) && (a.Kind != b.Kind || a.Name != b.Name)
}

// free is where FreeRange looks, in this order. 10.0.0.0/16 and 192.168.0.0/16
// are left for last: home networks and other routers like them most.
var free = []netip.Prefix{
	netip.MustParsePrefix("10.100.0.0/14"), netip.MustParsePrefix("10.104.0.0/13"), netip.MustParsePrefix("10.112.0.0/12"),
	netip.MustParsePrefix("10.128.0.0/9"), netip.MustParsePrefix("10.64.0.0/11"), netip.MustParsePrefix("10.1.0.0/16"),
	netip.MustParsePrefix("10.2.0.0/15"), netip.MustParsePrefix("10.4.0.0/14"), netip.MustParsePrefix("10.8.0.0/13"),
	netip.MustParsePrefix("10.16.0.0/12"), netip.MustParsePrefix("10.32.0.0/11"), netip.MustParsePrefix("10.96.0.0/14"),
	netip.MustParsePrefix("172.16.0.0/12"), netip.MustParsePrefix("10.0.0.0/16"), netip.MustParsePrefix("192.168.0.0/16"),
}

// FreeRange picks a range of the given size, such as 24 for a /24, that a use
// of this kind can take without a conflict. It is the lowest one in the first
// area above that has room, so that it stays the same as long as nothing
// changes. ok is false if there is none, or the size is not between 8 and 30.
func FreeRange(uses []Use, kind string, bits int) (p netip.Prefix, ok bool) {
	if bits < 8 || bits > 30 {
		return p, false
	}
	areas := free
	if kind == UseTailscale {
		areas = []netip.Prefix{Tailnet} // it has addresses nowhere else
	}
	for _, area := range areas {
		if area.Bits() > bits {
			continue
		}
		step := uint32(1) << (32 - bits)
		first := v4(area.Addr())
		for n := uint64(0); n < 1<<(bits-area.Bits()); n++ {
			a := first + uint32(n)*step
			p = netip.PrefixFrom(netip.AddrFrom4([4]byte{byte(a >> 24), byte(a >> 16), byte(a >> 8), byte(a)}), bits)
			if Fits(uses, Use{Kind: kind, Range: p}) {
				return p, true
			}
		}
	}
	return netip.Prefix{}, false
}

// FreeRange picks a free range of the given size in this configuration.
func (c *Config) FreeRange(kind string, bits int) (netip.Prefix, bool) {
	return FreeRange(c.Uses(), kind, bits)
}

func v4(a netip.Addr) uint32 {
	b := a.As4()
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}
