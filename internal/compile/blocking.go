package compile

// Blocking by DNS: response policy zones in unbound, tagged by network, and
// firewall rules that keep devices from going around the router's DNS.
// SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

// BlockDir holds the zones thermo-netd writes from the lists.
const BlockDir = "/run/thermopylae/services/block"

// DNSTap is where unbound tells thermo-netd every answer, for the counters.
const DNSTap = "/run/thermopylae/dnstap.sock"

// Zone is one response policy zone.
type Zone struct {
	Name string // in unbound, and the file's name without .zone
	List string // the list it is made of; "" for allow, own and bypass
	Pass bool   // its names get their real answer
	Tags []string
}

func tag(network string) string { return "n_" + network }

func (z Zone) File() string { return BlockDir + "/" + z.Name + ".zone" }

// Zones returns the zones, in the order unbound applies them: the first that
// knows a name decides.
func Zones(c *config.Config) []Zone {
	var out []Zone
	if HasBlocking(c) {
		var all, bypass []string
		for _, n := range c.DNS.Blocking.Networks {
			all = append(all, tag(n.Network))
			if n.Bypass {
				bypass = append(bypass, tag(n.Network))
			}
		}
		out = []Zone{{Name: "allow", Pass: true, Tags: all}, {Name: "own", Tags: all}}
		if len(bypass) > 0 {
			out = append(out, Zone{Name: "bypass", Tags: bypass})
		}
	}
	// Before the lists: some have a name that a game downloads from.
	if g := c.GameCache; g != nil {
		var tags []string
		for _, n := range g.Networks {
			tags = append(tags, tag(n))
		}
		out = append(out, Zone{Name: CacheZone, Tags: tags})
	}
	for _, l := range c.BlockLists() {
		var tags []string
		for _, n := range c.DNS.Blocking.Networks {
			for _, x := range n.Lists {
				if x == l.Name {
					tags = append(tags, tag(n.Network))
				}
			}
		}
		out = append(out, Zone{Name: "list_" + l.Name, List: l.Name, Tags: tags})
	}
	return out
}

// CacheZone has the names that lead to the game cache.
const CacheZone = "gamecache"

// HasBlocking tells whether a network blocks names.
func HasBlocking(c *config.Config) bool {
	return c.DNS.Blocking != nil && len(c.DNS.Blocking.Networks) > 0
}

// Paused are the zones a pause turns off. Allowed names and the bypass stay.
func Paused(c *config.Config) []string {
	var out []string
	for _, z := range Zones(c) {
		if z.Name == "own" || z.List != "" {
			out = append(out, z.Name)
		}
	}
	return out
}

// unboundBlocking is the part of the server clause for the zones.
func unboundBlocking(c *config.Config, p func(string, ...any)) {
	zones := Zones(c)
	if len(zones) == 0 {
		return
	}
	p("  # Blocking and the game cache: the respip module applies the zones, each to the networks with its tag.")
	modules := "respip validator iterator"
	if len(c.DNS.Servers) > 0 {
		modules = "respip iterator" // see unbound
	}
	p("  module-config: %q", modules)
	var tags, access []string
	for _, n := range c.Networks {
		if t := tag(n.Name); slices.ContainsFunc(zones, func(z Zone) bool { return slices.Contains(z.Tags, t) }) {
			tags = append(tags, t)
			access = append(access, fmt.Sprintf("  access-control-tag: %s %q", n.Address.Masked(), t))
		}
	}
	p("  define-tag: %q\n%s", strings.Join(tags, " "), strings.Join(access, "\n"))
}

// unboundZones are the clauses after the server clause.
func unboundZones(c *config.Config, p func(string, ...any)) {
	zones := Zones(c)
	if len(zones) == 0 {
		return
	}
	for _, z := range zones {
		p("rpz:\n  name: \"%s.rpz.thermopylae\"\n  zonefile: %q\n  tags: %q", z.Name, z.File(), strings.Join(z.Tags, " "))
		if !z.Pass && z.Name != CacheZone {
			// Blocked answers carry no "recursion available": that is how the counters know them.
			p("  rpz-signal-nxdomain-ra: yes")
		}
	}
	if !HasBlocking(c) {
		return // nothing to count
	}
	p("dnstap:\n  dnstap-enable: yes\n  dnstap-socket-path: %q\n  dnstap-bidirectional: yes", DNSTap)
	p("  dnstap-send-identity: no\n  dnstap-send-version: no\n  dnstap-log-client-response-messages: yes")
}

// others matches the devices that must use the router's DNS: all but your own
// DNS servers. A Pi-hole asks servers on the internet itself, and would get its
// own answers back: the router asks the Pi-hole.
func others(c *config.Config) []string {
	if len(c.DNS.Servers) == 0 {
		return []string{""}
	}
	var own []string
	for _, a := range c.DNS.Servers {
		own = append(own, a.String())
	}
	return []string{fmt.Sprintf("ip saddr != { %s } ", strings.Join(own, ", ")), "meta nfproto ipv6 "}
}

// forced lists the gateway interfaces whose DNS questions go to the router.
func forced(c *config.Config) (devs, gateways []string) {
	if b := c.DNS.Blocking; b != nil {
		for _, n := range b.Networks {
			if n.Force {
				net := c.Network(n.Network)
				devs = append(devs, net.Dev())
				gateways = append(gateways, fmt.Sprintf("%q : %s", net.Dev(), net.Address.Addr()))
			}
		}
	}
	return devs, gateways
}

func bypassDevs(c *config.Config) (devs []string) {
	if b := c.DNS.Blocking; b != nil {
		for _, n := range b.Networks {
			if n.Bypass {
				devs = append(devs, c.Network(n.Network).Dev())
			}
		}
	}
	return devs
}

// BypassUpdate fills the addresses of encrypted DNS services.
func BypassUpdate(c *config.Config, addrs []netip.Prefix) string {
	if len(bypassDevs(c)) == 0 {
		return ""
	}
	var v4, v6 []string
	for _, a := range addrs {
		if a.Addr().Is4() {
			v4 = append(v4, a.String())
		} else {
			v6 = append(v6, a.String())
		}
	}
	s := "flush set inet thermopylae bypass4\nflush set inet thermopylae bypass6\n"
	if len(v4) > 0 {
		s += fmt.Sprintf("add element inet thermopylae bypass4 { %s }\n", strings.Join(v4, ", "))
	}
	if len(v6) > 0 {
		s += fmt.Sprintf("add element inet thermopylae bypass6 { %s }\n", strings.Join(v6, ", "))
	}
	return s
}
