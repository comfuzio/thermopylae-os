package compile

import (
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/lists"
)

// Conn is an open connection, as its first packet arrived.
type Conn struct {
	Protocol string // tcp, udp or a name such as icmp
	From, To netip.Addr
	Port     int
	Target   netip.Addr // who answers: another than To behind a port forward
}

// Judge tells what the firewall of one configuration says about a connection.
// The ruleset lets open connections pass before it looks at any rule, so after
// a change those that the new rules refuse have to be ended. See chain forward,
// chain input and chain dstnat in Ruleset: a change there belongs here, too.
type Judge struct {
	c      *config.Config
	nets6  map[string][]netip.Prefix
	preset func(string) []netip.Prefix
	lists  map[string][]netip.Prefix
	forced []string // networks whose DNS goes to the router only
	// Countries, see CountryTable.
	country func(netip.Addr) string
	abroad  []CountryRule
	never   []netip.Prefix
}

// NewJudge needs the IPv6 ranges of each network, the premade lists, and in
// which country an address is.
func NewJudge(c *config.Config, nets6 map[string][]netip.Prefix, preset func(string) []netip.Prefix, country func(netip.Addr) string) *Judge {
	j := &Judge{c: c, nets6: nets6, preset: preset, lists: map[string][]netip.Prefix{}, country: country, abroad: CountryRules(c), never: CountryAllow(c)}
	j.forced, _ = forced(c)
	return j
}

func (j *Judge) network(a netip.Addr) *config.Network {
	for i := range j.c.Networks {
		n := &j.c.Networks[i]
		if n.Address.Contains(a) || slices.ContainsFunc(j.nets6[n.Name], func(p netip.Prefix) bool { return p.Contains(a) }) {
			return n
		}
	}
	return nil
}

func (j *Judge) listed(name string, a netip.Addr) bool {
	all, ok := j.lists[name]
	if !ok {
		for _, l := range j.c.Lists {
			if l.Name != name {
				continue
			}
			for _, e := range l.Entries {
				if p, err := lists.ParseEntry(e); err == nil {
					all = append(all, p)
				}
			}
			for _, p := range l.Presets {
				all = append(all, j.preset(p)...)
			}
		}
		j.lists[name] = all
	}
	return slices.ContainsFunc(all, func(p netip.Prefix) bool { return p.Contains(a) })
}

func (j *Judge) anyList(names []string, a netip.Addr) bool {
	return slices.ContainsFunc(names, func(l string) bool { return j.listed(l, a) })
}

// refused tells whether the countries of a rule keep this address out.
func (j *Judge) refused(r *CountryRule, a netip.Addr) bool {
	return !slices.ContainsFunc(j.never, func(p netip.Prefix) bool { return p.Contains(a) }) && r.Refuses(j.country(a))
}

// Allows tells whether the connection may begin. The port of a WireGuard server
// is not here: the firewall looks at each of its packets.
func (j *Judge) Allows(x Conn) bool {
	if !j.allows(x) {
		return false
	}
	from := j.network(x.From)
	if from == nil || x.Target != x.To || j.network(x.To) != nil {
		return true
	}
	return !slices.ContainsFunc(j.abroad, func(r CountryRule) bool {
		return r.Kind == "network" && r.Name == from.Name && j.refused(&r, x.To)
	})
}

// tunnel tells whether this is the network of the Cloudflare tunnel.
func (j *Judge) tunnel(n *config.Network) bool {
	return n != nil && j.c.Tunnel != nil && j.c.Container(j.c.Tunnel.Container).Network == n.Name
}

func (j *Judge) allows(x Conn) bool {
	from := j.network(x.From)
	if x.Target != x.To {
		return j.forwarded(x, from)
	}
	if from == nil {
		return true // from outside only port forwards get in; VPN devices see cutOff
	}
	to := j.network(x.To)
	if j.tunnel(from) {
		if x.To == from.Address.Addr() {
			return x.Port == 53
		}
		return x.Protocol == "tcp" && slices.Contains(j.c.Tunnel.To, config.TunnelTarget{Address: x.To, Port: x.Port}) ||
			to == nil && !slices.ContainsFunc(private4, func(p netip.Prefix) bool { return p.Contains(x.To) })
	}
	// Devices of one network do not need the router to talk to each other, so
	// what it knows of there is a connection to itself.
	if to == from || slices.ContainsFunc(j.c.Networks, func(n config.Network) bool { return n.Address.Addr() == x.To }) {
		return x.Protocol != "tcp" || x.Port != 22 && x.Port != 443 || from.Management
	}
	if slices.Contains(j.forced, from.Dev()) && (x.Port == 53 || x.Port == 853) && !slices.Contains(j.c.DNS.Servers, x.From) {
		return false
	}
	for _, r := range j.c.Firewall {
		if j.matches(r, x, from, to) {
			return r.Action == "accept"
		}
	}
	if to == nil {
		return true
	}
	for _, k := range j.c.Containers {
		if k.Address != x.To || k.Stopped || !slices.Contains(k.From, from.Name) {
			continue
		}
		for _, p := range containerPorts(k.Ports) {
			if p.Protocol == x.Protocol && inPorts(strings.Split(p.Ports, ", "), x.Port) {
				return true
			}
		}
	}
	return false
}

func (j *Judge) matches(r config.FirewallRule, x Conn, from, to *config.Network) bool {
	if r.From != "any" && r.From != from.Name {
		return false
	}
	switch {
	case r.To == "any":
	case r.To == "internet":
		if to != nil {
			return false
		}
	case to == nil || r.To != to.Name:
		return false
	}
	if len(r.ToLists) > 0 && !j.anyList(r.ToLists, x.To) {
		return false
	}
	return r.Protocol == "" || r.Protocol == x.Protocol && (len(r.Ports) == 0 || inPorts(r.Ports, x.Port))
}

// forwarded judges a connection that was sent on to another address.
func (j *Judge) forwarded(x Conn, from *config.Network) bool {
	if x.Port == 53 && from != nil {
		return true // a DNS question that the router took over
	}
	for _, f := range j.c.Forwards {
		if f.Protocol != x.Protocol || f.Port != x.Port || f.To != x.Target || !j.reaches(f, x.To) {
			continue
		}
		// Countries count only for who comes from the internet.
		if from == nil && slices.ContainsFunc(j.abroad, func(r CountryRule) bool {
			return r.Kind == "forward" && r.forward.WAN == f.WAN && r.forward.Address == f.Address && r.forward.Protocol == f.Protocol && r.port == f.Port && j.refused(&r, x.From)
		}) {
			continue
		}
		if j.tunnel(from) && !slices.Contains(j.c.Tunnel.To, config.TunnelTarget{Address: f.To, Port: f.ToPort}) {
			continue
		}
		if len(f.From) == 0 || from != nil && from.Management || j.anyList(f.From, x.From) {
			return true
		}
	}
	return false
}

// reaches tells whether a forward answers on this address of the router. Which
// one is the WAN's own can be the provider's choice, so that is not judged.
func (j *Judge) reaches(f config.Forward, a netip.Addr) bool {
	if f.Address.IsValid() {
		return f.Address == a
	}
	w := j.c.WAN(f.WAN)
	return w == nil || !slices.Contains(j.c.Extra(w), a)
}

// inPorts reads ports as a rule has them: 443 or 8000-8100.
func inPorts(ports []string, n int) bool {
	return slices.ContainsFunc(ports, func(s string) bool {
		first, last, ranged := strings.Cut(s, "-")
		if !ranged {
			last = first
		}
		a, _ := strconv.Atoi(first)
		b, _ := strconv.Atoi(last)
		return a <= n && n <= b
	})
}
