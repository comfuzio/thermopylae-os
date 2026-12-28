package compile

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

// Keep is who stays connected in an emergency. Without a device nobody does,
// only the console is left.
type Keep struct {
	Dev       string       `json:"dev,omitempty"` // the interface they come through
	Addresses []netip.Addr `json:"addresses,omitempty"`
	// MAC recognises a device in a network of the router, whose addresses change.
	MAC string `json:"mac,omitempty"`
	// Port is that of the WireGuard server that carries them.
	Port int `json:"port,omitempty"`
}

const emergencyTable = "table inet thermopylae_emergency"

// NoEmergency opens the router again.
const NoEmergency = emergencyTable + "\ndelete " + emergencyTable + "\n"

// Emergency is a table of its own, so that it holds whatever happens to the
// configuration. It refuses everything except the router's web interface, SSH
// and DNS for one device, and what the router itself asks for: its health
// checks, alerts, and the connections of a VPN that carries the administrator.
func Emergency(k Keep) string {
	var b strings.Builder
	p := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	var who, back []string
	if k.MAC != "" {
		who = append(who, fmt.Sprintf("iifname %q ether saddr %s ", k.Dev, k.MAC))
	}
	for _, a := range k.Addresses {
		f := map[bool]string{true: "ip", false: "ip6"}[a.Is4()]
		if k.MAC == "" {
			who = append(who, fmt.Sprintf("iifname %q %s saddr %s ", k.Dev, f, a))
		}
		back = append(back, fmt.Sprintf("oifname %q %s daddr %s ", k.Dev, f, a))
	}
	p("%s%s {", NoEmergency, emergencyTable)
	p("  counter refused { }")
	p("  # After connection tracking, before addresses are translated.")
	p("  chain in {\n    type filter hook prerouting priority -150; policy drop;")
	p("    iifname \"lo\" accept")
	p("    # The addresses of the router and of its devices must not run out.")
	p("    icmpv6 type { nd-router-solicit, nd-router-advert, nd-neighbor-solicit, nd-neighbor-advert } accept")
	p("    udp sport . udp dport { 67 . 68, 68 . 67, 547 . 546 } accept")
	for _, w := range who {
		p("    %sfib daddr type local tcp dport { 22, 443 } accept", w)
		p("    %sfib daddr type local meta l4proto { tcp, udp } th dport 53 accept", w)
		p("    %sfib daddr type local meta l4proto { icmp, ipv6-icmp } accept", w)
	}
	if k.Port > 0 {
		p("    # WireGuard answers only to devices it knows.")
		p("    fib daddr type local udp dport %d accept", k.Port)
	}
	p("    # Answers to the router itself. Those to others end in the next chain.")
	p("    ct state established,related ct direction reply accept")
	p("    counter name refused\n  }")
	p("  chain through {\n    type filter hook forward priority -150; policy drop;\n  }")
	p("  # Where a connection to the router was cut, its side must not begin it again.")
	p("  chain out {\n    type filter hook output priority -150; policy accept;")
	for _, w := range back {
		p("    %saccept", w)
	}
	p("    ct state new tcp flags & (fin | syn | rst | ack) != syn drop\n  }\n}")
	return b.String()
}

// Manages tells whether the interface is that of a VPN whose devices may
// manage the router.
func Manages(c *config.Config, dev string) bool {
	return slices.ContainsFunc(overlays(c), func(o overlay) bool { return o.dev == dev && o.manage })
}
