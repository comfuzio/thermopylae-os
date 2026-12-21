package netd

import (
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/compile"
	"github.com/comfuzio/thermopylae-os/internal/config"
)

// A provider's telephone or TV service beside the internet: what its DHCP server
// says about addresses and DNS, kept away from everything else.

type route struct {
	to  netip.Prefix
	via netip.Addr
}

// serviceRoutesOf returns the routes a service may use. A provider must not
// take over the internet or your networks with them.
func serviceRoutesOf(c *config.Config, w *config.WAN, l Lease) (out []route) {
	if w.DHCP == nil || !w.DHCP.Routes {
		return nil
	}
	f := strings.Fields(l.Routes)
	for i := 0; i+1 < len(f) && len(out) < 64; i += 2 {
		to, err1 := netip.ParsePrefix(f[i])
		via, err2 := netip.ParseAddr(f[i+1])
		if err1 == nil && err2 == nil && via.Is4() && c.Usable(to) {
			out = append(out, route{to.Masked(), via})
		}
	}
	return out
}

// serviceServers returns the DNS servers for the names of a service.
func (d *Daemon) serviceServers(w *config.WAN) (out []netip.Addr) {
	if len(w.Domains) == 0 || !d.gateway(*w).IsValid() {
		return nil // not connected
	}
	if len(w.DNS) > 0 {
		return w.DNS
	}
	for _, s := range strings.Fields(d.leases[w.ID()].DNS) {
		if a, err := netip.ParseAddr(s); err == nil && a.Is4() && !a.IsLoopback() && !a.IsUnspecified() && !a.IsMulticast() && len(out) < 4 {
			out = append(out, a)
		}
	}
	return out
}

// learned tells the ruleset what DHCP added to each service. While a service is
// down, also after a restart, its last addresses still belong to it: without them,
// its traffic would take the internet instead.
func (d *Daemon) learned(c *config.Config) (s string) {
	known := map[string][]netip.Prefix{}
	for i := range c.WANs {
		w := &c.WANs[i]
		if !w.Service() {
			continue
		}
		var more []netip.Prefix
		for _, r := range serviceRoutesOf(c, w, d.leases[w.ID()]) {
			more = append(more, r.to)
		}
		if a := d.leases[w.ID()].Address; w.DHCP != nil && w.DHCP.Routes && a.IsValid() && c.Usable(a.Masked()) {
			more = append(more, a.Masked())
		}
		for _, a := range d.serviceServers(w) {
			more = append(more, netip.PrefixFrom(a, 32))
		}
		if !d.leases[w.ID()].Gateway.IsValid() && w.Addressing == "dhcp" {
			for _, p := range d.known[w.ID()] {
				if c.Usable(p) {
					more = append(more, p)
				}
			}
		}
		if len(more) > 0 && w.Addressing == "dhcp" {
			known[w.ID()] = more
		}
		s += compile.ServiceUpdate(w, more)
	}
	if !maps.EqualFunc(known, d.known, slices.Equal) {
		d.known = known
		b, _ := json.Marshal(known)
		if _, err := writeFile(d.knownFile(), b); err != nil {
			log.Print(err)
		}
	}
	return s
}

func (d *Daemon) knownFile() string { return filepath.Join(d.Store.Dir, "services.json") }

// serviceRoutes puts a service's routes into its table. They only matter where
// the provider has more than one gateway: the table's default covers the rest.
func (d *Daemon) serviceRoutes(w config.WAN, table string) {
	if !w.Service() || d.cfg == nil {
		return
	}
	want := map[string]bool{}
	if d.gateway(w).IsValid() {
		for _, r := range serviceRoutesOf(d.cfg, &w, d.leases[w.ID()]) {
			to := r.to.String()
			if r.to.IsSingleIP() {
				to = r.to.Addr().String() // as the kernel writes it
			}
			if _, err := run("", "ip", "route", "replace", to, "via", r.via.String(), "dev", w.Dev(), "onlink", "table", table); err != nil {
				log.Print(err)
				continue
			}
			want[to] = true
		}
	}
	out, err := run("", "ip", "-j", "route", "show", "table", table)
	var have []struct {
		Dst string `json:"dst"`
	}
	if err != nil || json.Unmarshal(out, &have) != nil {
		return
	}
	for _, r := range have {
		if r.Dst != "default" && !want[r.Dst] {
			run("", "ip", "route", "del", r.Dst, "table", table)
		}
	}
}

// Rules for the router's own DNS questions to a service's servers, one for each
// path: more important than the paths, less than your own networks.
const dnsRules = 500

type dnsRule struct {
	pref int
	to   string
	l4   string
}

func (r dnsRule) args(verb string) []string {
	return []string{"rule", verb, "pref", fmt.Sprint(r.pref), "iif", "lo", "to", r.to, "ipproto", r.l4, "dport", "53", "lookup", fmt.Sprint(r.pref - dnsRules + 1000)}
}

func haveDNSRules() (out []dnsRule, err error) {
	b, err := run("", "ip", "-j", "rule")
	if err != nil {
		return nil, err
	}
	var have []struct {
		Priority int    `json:"priority"`
		Dst      string `json:"dst"`
		IPProto  string `json:"ipproto"`
	}
	if err := json.Unmarshal(b, &have); err != nil {
		return nil, err
	}
	for _, r := range have {
		if r.Priority > dnsRules && r.Priority <= dnsRules+250 {
			out = append(out, dnsRule{r.Priority, r.Dst, r.IPProto})
		}
	}
	return out, nil
}

// serviceDNS asks each service's own servers for its names, through the service.
// The way there exists before the first question and until after the last one, so
// that none takes the internet.
func (d *Daemon) serviceDNS(c *config.Config, reload bool) error {
	have, err := haveDNSRules()
	if err != nil {
		return err
	}
	var want []dnsRule
	for i := range c.WANs {
		w := &c.WANs[i]
		for _, a := range d.serviceServers(w) {
			for _, l4 := range []string{"udp", "tcp"} {
				want = append(want, dnsRule{dnsRules + w.Path, a.String(), l4})
			}
		}
	}
	for _, r := range want {
		if !slices.Contains(have, r) {
			if _, err := run("", "ip", r.args("add")...); err != nil {
				return err
			}
		}
	}
	changed, err := writeFile(runDir+"/services/unbound-wan.conf", []byte(compile.WANDNS(c, d.serviceServers)))
	if err != nil {
		return err
	}
	if changed && reload {
		// Other names stay in its memory. Without that command, it starts again.
		if _, err := run("", "unbound-control", "-c", runDir+"/services/unbound.conf", "reload_keep_cache"); err != nil {
			log.Print(err)
			if err := service("restart", "thermo-dns.service"); err != nil {
				return err
			}
		}
	}
	for _, r := range have {
		if !slices.Contains(want, r) {
			run("", "ip", r.args("del")...)
		}
	}
	return nil
}

// stamp notes since when each way out works. The caller holds the lock.
func (d *Daemon) stamp() {
	before := len(d.since)
	changed := false
	for name := range d.since {
		if !d.live[name] {
			delete(d.since, name)
			changed = true
		}
	}
	for name, up := range d.live {
		if up && d.since[name].IsZero() {
			d.since[name] = time.Now().UTC().Truncate(time.Second)
		}
	}
	if changed || before != len(d.since) {
		b, _ := json.Marshal(d.since)
		if _, err := writeFile(runDir+"/since.json", b); err != nil {
			log.Print(err)
		}
	}
}

// Line is one connection to a provider, for programs that only look. It has no
// addresses, names of logins or other secrets.
type Line struct {
	Name    string `json:"name"`
	Port    string `json:"port"`
	Role    string `json:"role"`    // internet, service or bridge
	VLAN    int    `json:"vlan_id"` // 0: untagged
	Mode    string `json:"mode"`    // dhcp, static, pppoe, or bridge
	PBit    int    `json:"pbit"`
	State   string `json:"state"` // up or down
	UpSince string `json:"up_since,omitempty"`
}

// lines lists them all. The caller holds the lock.
func (d *Daemon) lines(ls []link) []Line {
	out := []Line{}
	if d.cfg == nil {
		return out
	}
	for _, w := range d.cfg.WANs {
		l := Line{Name: w.ID(), Port: w.Port, Role: "internet", VLAN: w.VLAN, Mode: w.Addressing, PBit: w.PBit, State: "down"}
		if w.Service() {
			l.Role = "service"
		}
		if d.live[w.ID()] {
			l.State = "up"
			if t := d.since[w.ID()]; !t.IsZero() {
				l.UpSince = t.Format(time.RFC3339)
			}
		}
		out = append(out, l)
	}
	for _, t := range d.cfg.Through { // all we can see is the cable
		l := Line{Name: t.Name, Port: t.Port, Role: "bridge", VLAN: t.VLAN, Mode: "bridge", PBit: t.PBit, State: "down"}
		if x := find(ls, t.Dev()); x != nil && x.State == "UP" {
			l.State = "up"
		}
		out = append(out, l)
	}
	return out
}

// ClasslessRoutes reads DHCP option 121, or its older twin 249. Where a provider
// sends them, the usual gateway does not count (RFC 3442).
func ClasslessRoutes(gateway string, options ...string) (string, string) {
	for _, o := range options {
		f := strings.Fields(o)
		if len(f) < 2 || len(o) > 4000 {
			continue
		}
		var routes []string
		def := ""
		for i := 0; i+1 < len(f); i += 2 {
			if f[i] == "0.0.0.0/0" {
				def = f[i+1]
			} else {
				routes = append(routes, f[i], f[i+1])
			}
		}
		if def == "" {
			def = gateway
		}
		if def == "" {
			def = f[1] // a service without any way to the internet
		}
		return def, strings.Join(routes, " ")
	}
	return gateway, ""
}
