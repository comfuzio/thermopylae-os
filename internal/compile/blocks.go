package compile

import (
	"fmt"
	"net/netip"
	"strings"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/crowdsec"
)

// private are the addresses that never are somebody on the internet.
var private = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "224.0.0.0/3",
	"fe80::/10", "fc00::/7", "ff00::/8", "::/127"}

// own lists what is never a stranger: your own networks, the next hop of each
// provider, and VPN servers given by address.
func own(c *config.Config) []netip.Prefix {
	var out []netip.Prefix
	one := func(a netip.Addr) {
		if a.IsValid() {
			out = append(out, netip.PrefixFrom(a, a.BitLen()))
		}
	}
	for _, p := range private {
		out = append(out, netip.MustParsePrefix(p))
	}
	for _, n := range c.Networks {
		if n.Address.IsValid() {
			out = append(out, n.Address.Masked())
		}
	}
	for _, w := range c.WANs {
		one(w.Address.Addr())
		one(w.Gateway)
	}
	for _, v := range c.VPNs {
		if a, err := netip.ParseAddrPort(v.Endpoint); err == nil {
			one(a.Addr().Unmap())
		}
	}
	return out
}

// Never lists whom CrowdSec can never block: what is your own, and your list.
func Never(c *config.Config) []netip.Prefix {
	out := own(c)
	if c.CrowdSec != nil {
		for _, a := range c.CrowdSec.Allow {
			p, _ := config.AllowEntry(a) // validated
			out = append(out, p)
		}
	}
	return out
}

func split(all []netip.Prefix) (v4, v6 []string) {
	for _, p := range all {
		if p.Addr().Is4() {
			v4 = append(v4, p.String())
		} else {
			v6 = append(v6, p.String())
		}
	}
	return v4, v6
}

const NoBlocks = "table inet thermopylae_blocks\ndelete table inet thermopylae_blocks\n"

// Blocks is the table that keeps out whom CrowdSec names. It is apart from the
// firewall and can only refuse: accept here means "let the firewall decide".
func Blocks(c *config.Config, blocked []netip.Prefix) string {
	var b strings.Builder
	p := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	b.WriteString(NoBlocks)
	var wans []string
	for _, e := range c.Egress() {
		wans = append(wans, e.Dev)
	}
	if c.Package("crowdsec") == "" || len(wans) == 0 {
		return b.String()
	}
	n4, n6 := split(Never(c))
	p("table inet thermopylae_blocks {")
	p("  set never4 { type ipv4_addr; flags interval; auto-merge; elements = { %s } }", strings.Join(n4, ", "))
	p("  set never6 { type ipv6_addr; flags interval; auto-merge; elements = { %s } }", strings.Join(n6, ", "))
	p("  set blocked4 { type ipv4_addr; flags interval; auto-merge; }")
	p("  set blocked6 { type ipv6_addr; flags interval; auto-merge; }")
	p("  counter refused { }")
	p("  # After connection tracking: only what someone on the internet started is refused,")
	p("  # so a wrong entry never cuts your own devices off from a website.")
	p("  chain prerouting {\n    type filter hook prerouting priority -160; policy accept;")
	p("    iifname != { %s } accept", quote(wans))
	p("    ct direction reply accept")
	p("    ip saddr @never4 accept\n    ip6 saddr @never6 accept")
	p("    ip saddr @blocked4 counter name refused drop\n    ip6 saddr @blocked6 counter name refused drop\n  }")
	p("  # What CrowdSec reads. Nothing on the internet may open a connection to the router itself,")
	p("  # so whoever tries many ports is looking for a way in.")
	p("  chain input {\n    type filter hook input priority -10; policy accept;")
	p("    iifname { %s } ct state new tcp flags & (syn | ack) == syn fib daddr type local limit rate 5/second burst 100 packets log prefix %q level debug", quote(wans), crowdsec.LogPrefix)
	p("  }\n}")
	b.WriteString(BlocksUpdate(blocked))
	return b.String()
}

// BlocksUpdate replaces the list of blocked addresses, and nothing else.
func BlocksUpdate(blocked []netip.Prefix) string {
	var b strings.Builder
	v4, v6 := split(blocked)
	for i, all := range [][]string{v4, v6} {
		set := []string{"blocked4", "blocked6"}[i]
		fmt.Fprintf(&b, "flush set inet thermopylae_blocks %s\n", set)
		if len(all) > 0 {
			fmt.Fprintf(&b, "add element inet thermopylae_blocks %s { %s }\n", set, strings.Join(all, ", "))
		}
	}
	return b.String()
}
