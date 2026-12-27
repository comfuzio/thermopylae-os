package compile

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/countries"
)

// CountryRule is one place where countries matter.
type CountryRule struct {
	Kind    string   `json:"kind"` // forward, wireguard or network
	Name    string   `json:"name"`
	Codes   []string `json:"codes"`
	Only    bool     `json:"only"` // these may, instead of may not
	forward config.Forward
	devs    []string
	port    int
}

// Refuses tells whether somebody in this country is refused. Unknown is "".
func (r *CountryRule) Refuses(code string) bool { return slices.Contains(r.Codes, code) != r.Only }

// Counter counts what a rule refused.
func (r *CountryRule) Counter(i int) string { return fmt.Sprintf("rule%d", i+1) }

// CountryRules are all of them, in the order of their counters.
func CountryRules(c *config.Config) (out []CountryRule) {
	add := func(r CountryRule, x config.CountryRule) {
		if r.Only = len(x.Only) > 0; r.Only {
			r.Codes = countries.Sorted(x.Only)
		} else {
			r.Codes = countries.Sorted(x.Except)
		}
		if len(r.Codes) > 0 && len(r.devs) > 0 {
			out = append(out, r)
		}
	}
	for _, f := range c.Forwards {
		dev := f.WAN
		if w := c.WAN(f.WAN); w != nil {
			dev = w.Dev()
		}
		name := fmt.Sprintf("%s %s %d", f.WAN, strings.ToUpper(f.Protocol), f.Port)
		if f.Address.IsValid() {
			name = fmt.Sprintf("%s %s %s %d", f.WAN, f.Address, strings.ToUpper(f.Protocol), f.Port)
		}
		add(CountryRule{Kind: "forward", Name: name, forward: f, devs: []string{dev}, port: f.Port}, f.Countries)
	}
	for _, w := range c.Servers() {
		add(CountryRule{Kind: "wireguard", Name: w.Name, devs: wanDevs(c, w), port: w.Port}, w.Countries)
	}
	if c.Countries != nil {
		for _, n := range c.Countries.Networks {
			add(CountryRule{Kind: "network", Name: n.Network, devs: []string{c.Network(n.Network).Dev()}}, config.CountryRule{Except: n.Block})
		}
	}
	return out
}

// CountryAllow lists whom a country never matters for.
func CountryAllow(c *config.Config) []netip.Prefix {
	out := own(c)
	if c.Countries != nil {
		for _, a := range c.Countries.Allow {
			p, _ := config.AllowEntry(a) // validated
			out = append(out, p)
		}
	}
	return out
}

const NoCountries = "table inet thermopylae_countries\ndelete table inet thermopylae_countries\n"

// Sets of what was refused lately.
const (
	CountryIn  = "refused_in"  // sender, protocol, port
	CountryOut = "refused_out" // device, address on the internet, protocol, port
)

// CountryTable refuses by country. Like Blocks it is apart from the firewall and
// can only refuse: return and accept mean "let the firewall decide". ranges are
// the addresses of some countries. While there is no data, it returns nothing:
// then "only" refuses everybody, and the others nobody.
func CountryTable(c *config.Config, ranges func(codes []string) (v4, v6 []countries.Range)) string {
	var b strings.Builder
	p := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	b.WriteString(NoCountries)
	rules := CountryRules(c)
	if len(rules) == 0 {
		return b.String()
	}
	n4, n6 := split(CountryAllow(c))
	p("table inet thermopylae_countries {")
	p("  set never4 { type ipv4_addr; flags interval; auto-merge; elements = { %s } }", strings.Join(n4, ", "))
	p("  set never6 { type ipv6_addr; flags interval; auto-merge; elements = { %s } }", strings.Join(n6, ", "))
	// Rules with the same countries share their sets.
	sets, elements := map[string]int{}, strings.Builder{}
	set := func(r CountryRule) int {
		key := strings.Join(r.Codes, " ")
		if n := sets[key]; n > 0 {
			return n
		}
		n := len(sets) + 1
		sets[key] = n
		p("  # %s", key)
		p("  set c%d_4 { type ipv4_addr; flags interval; }\n  set c%d_6 { type ipv6_addr; flags interval; }", n, n)
		v4, v6 := ranges(r.Codes)
		for i, l := range [][]countries.Range{v4, v6} {
			if len(l) == 0 {
				continue
			}
			fmt.Fprintf(&elements, "add element inet thermopylae_countries c%d_%d { ", n, []int{4, 6}[i])
			for j, x := range l {
				if j > 0 {
					elements.WriteString(", ")
				}
				elements.WriteString(x.String())
			}
			elements.WriteString(" }\n")
		}
		return n
	}
	p("  # What was refused lately, for the web interface.")
	p("  set %s_4 { type ipv4_addr . inet_proto . inet_service; size 1000; flags dynamic,timeout; timeout 1h; }", CountryIn)
	p("  set %s_6 { type ipv6_addr . inet_proto . inet_service; size 1000; flags dynamic,timeout; timeout 1h; }", CountryIn)
	p("  set %s_4 { type ipv4_addr . ipv4_addr . inet_proto . inet_service; size 1000; flags dynamic,timeout; timeout 1h; }", CountryOut)
	p("  set %s_6 { type ipv6_addr . ipv6_addr . inet_proto . inet_service; size 1000; flags dynamic,timeout; timeout 1h; }", CountryOut)
	var in, out []string
	for i, r := range rules {
		n, side := set(r), "saddr"
		if r.Kind == "network" {
			side = "daddr"
		}
		p("  counter %s { }", r.Counter(i))
		p("  chain %s { # %s", r.Counter(i), r.Kind)
		p("    ip %s @never4 return\n    ip6 %s @never6 return", side, side)
		not := " !="
		if r.Only {
			not = ""
		}
		p("    ip %s%s @c%d_4 return\n    ip6 %s%s @c%d_6 return", side, not, n, side, not, n)
		p("    counter name %s", r.Counter(i))
		switch r.Kind {
		case "forward":
			in = append(in, fmt.Sprintf("iifname { %s } ct state new %s %s dport %d jump %s", quote(r.devs), reachedAt(c, r.forward), r.forward.Protocol, r.port, r.Counter(i)))
		case "wireguard":
			// Every packet: a device that is connected gets packets from the
			// router, too, so for the kernel its own are answers.
			in = append(in, fmt.Sprintf("iifname { %s } fib daddr type local udp dport %d jump %s", quote(r.devs), r.port, r.Counter(i)))
		case "network":
			out = append(out, fmt.Sprintf("iifname { %s } oifname @wans ct state new jump %s", quote(r.devs), r.Counter(i)))
			// The note may fail when the set is full. So the refusal is a rule of its own.
			p("    meta l4proto { tcp, udp } update @%s_4 { ip saddr . ip daddr . meta l4proto . th dport }", CountryOut)
			p("    meta l4proto { tcp, udp } update @%s_6 { ip6 saddr . ip6 daddr . meta l4proto . th dport }", CountryOut)
			p("    meta l4proto tcp reject with tcp reset\n    reject with icmpx admin-prohibited\n  }")
			continue
		}
		p("    update @%s_4 { ip saddr . meta l4proto . th dport }", CountryIn)
		p("    update @%s_6 { ip6 saddr . meta l4proto . th dport }", CountryIn)
		p("    drop\n  }")
	}
	if len(in) > 0 {
		p("  chain prerouting {\n    type filter hook prerouting priority -160; policy accept;\n    %s\n  }", strings.Join(in, "\n    "))
	}
	if len(out) > 0 {
		var wans []string
		for _, e := range c.Egress() {
			wans = append(wans, e.Dev)
		}
		el := ""
		if len(wans) > 0 {
			el = " elements = { " + quote(wans) + " }"
		}
		p("  set wans { type ifname;%s }", el)
		p("  chain forward {\n    type filter hook forward priority -10; policy accept;\n    %s\n  }", strings.Join(out, "\n    "))
	}
	p("}")
	b.WriteString(elements.String())
	return b.String()
}
