package netd

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/compile"
	"github.com/comfuzio/thermopylae-os/internal/config"
)

// IPv6 follows what the providers say, so all of it is runtime state, like
// failover: the configuration only says which WANs and networks take part.
// Nothing here changes what the timed undo protects.

// retireFor is how long a prefix that was replaced stays announced as
// deprecated, so that open connections can finish.
const retireFor = 2 * time.Hour

// What devices hear about a prefix without an end: a day, and new connections use
// it for four hours after the last announcement.
const fixedValid, fixedPreferred = 86400, 14400

// Lease6 is what a WAN learned over IPv6.
type Lease6 struct {
	Gateway   netip.Addr   `json:"gateway,omitzero"` // from router advertisements, usually fe80::
	Address   netip.Prefix `json:"address,omitzero"` // the WAN's own
	Prefix    netip.Prefix `json:"prefix,omitzero"`  // delegated for the networks
	Valid     time.Time    `json:"valid,omitzero"`
	Preferred time.Time    `json:"preferred,omitzero"`
	Old       []Retired    `json:"old,omitempty"`
	Fixed     bool         `json:"fixed,omitempty"` // from the configuration, without an end
}

type Retired struct {
	Prefix netip.Prefix `json:"prefix"`
	Until  time.Time    `json:"until"`
}

// Event6 is a report of the IPv6 client of a WAN.
type Event6 struct {
	Dev       string       `json:"dev"`
	What      string       `json:"what"` // ra, dhcp6, down, or fixed
	Lost      bool         `json:"lost,omitempty"`
	Gateway   netip.Addr   `json:"gateway,omitzero"`
	Address   netip.Prefix `json:"address,omitzero"`
	Prefix    netip.Prefix `json:"prefix,omitzero"`
	Valid     int          `json:"valid,omitempty"` // seconds
	Preferred int          `json:"preferred,omitempty"`
}

// v6Dev is the interface the IPv6 client of a WAN runs on.
func v6Dev(w config.WAN) string { return w.Dev() }

func v6Unit(dev string) string { return "thermo-wan-dhcp6@" + dev + ".service" }

// update merges an event into what a WAN knows. Old prefixes stay announced
// as deprecated for a while, but never longer than they are valid.
func (l Lease6) update(e Event6, now time.Time) Lease6 {
	l.Old = slices.Clone(l.Old) // the caller's lease stays as it was
	l.Fixed = e.What == "fixed"
	retire := func() {
		if l.Prefix.IsValid() {
			until := now.Add(retireFor)
			if !l.Valid.IsZero() && l.Valid.Before(until) {
				until = l.Valid
			}
			l.Old = append(l.Old, Retired{l.Prefix, until})
		}
		l.Prefix, l.Valid, l.Preferred = netip.Prefix{}, time.Time{}, time.Time{}
	}
	switch {
	case e.What == "down":
		retire()
		l.Gateway, l.Address = netip.Addr{}, netip.Prefix{}
	case e.What == "ra" && e.Lost:
		l.Gateway = netip.Addr{}
	case e.What == "ra":
		l.Gateway = e.Gateway
		if e.Address.IsValid() {
			l.Address = e.Address
		}
	case e.Lost:
		retire()
	case l.Fixed:
		if e.Prefix != l.Prefix {
			retire()
		}
		l.Gateway, l.Address, l.Prefix = e.Gateway, e.Address, e.Prefix
		l.Valid, l.Preferred = time.Time{}, time.Time{}
	default:
		if e.Prefix.Masked() != l.Prefix {
			retire()
		}
		l.Prefix = e.Prefix.Masked()
		l.Valid, l.Preferred = now.Add(time.Duration(e.Valid)*time.Second), now.Add(time.Duration(e.Preferred)*time.Second)
		if e.Address.IsValid() {
			l.Address = e.Address
		}
	}
	// The same prefix back again is current, not old.
	l.Old = slices.DeleteFunc(l.Old, func(r Retired) bool { return !r.Until.After(now) || r.Prefix == l.Prefix })
	return l
}

// DHCP6 takes a report from the IPv6 client of a WAN.
func (d *Daemon) DHCP6(e Event6) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cfg == nil {
		return nil
	}
	i := slices.IndexFunc(d.cfg.WANs, func(w config.WAN) bool { return w.IPv6 == config.IPv6Auto && v6Dev(w) == e.Dev })
	if i < 0 {
		return fmt.Errorf("%s is not a WAN with IPv6", e.Dev)
	}
	w := d.cfg.WANs[i]
	before := d.leases6[w.ID()]
	l := before.update(e, time.Now())
	if reflect.DeepEqual(before, l) {
		return nil // router advertisements repeat themselves every few minutes
	}
	if l.Prefix != before.Prefix && l.Prefix.IsValid() {
		log.Printf("%s: delegated prefix %s", w.ID(), l.Prefix)
		d.news.add("info", "Internet connection %s: IPv6 prefix %s", w.ID(), l.Prefix)
	}
	if err := d.storeLease6(w.ID(), l); err != nil {
		return err
	}
	d.sync6()
	return nil
}

func (d *Daemon) storeLease6(port string, l Lease6) error {
	file := filepath.Join(runDir, "wan6", port+".json")
	if l.Gateway.IsValid() || l.Prefix.IsValid() || l.Address.IsValid() || len(l.Old) > 0 {
		d.leases6[port] = l
		b, _ := json.Marshal(l)
		_, err := writeFile(file, b)
		return err
	}
	delete(d.leases6, port)
	os.Remove(file)
	return nil
}

// carries6 tells which WANs and VPNs can take IPv6 now.
func (d *Daemon) carries6() map[string]bool {
	v6 := map[string]bool{}
	for _, w := range d.cfg.WANs {
		l := d.leases6[w.ID()]
		v6[w.ID()] = w.HasIPv6() && l.Gateway.IsValid() && (l.Prefix.IsValid() || l.Address.IsValid())
	}
	for _, v := range d.cfg.VPNs {
		v6[v.Name] = v.Address6.IsValid()
	}
	return v6
}

// tier is the lowest tier of a group among the members ok accepts.
func tier(g config.Group, ok func(string) bool) map[string]bool {
	low, out := 1<<30, map[string]bool{}
	for _, m := range g.Members {
		if ok(m.WAN) && m.Tier < low {
			low = m.Tier
		}
	}
	for _, m := range g.Members {
		if ok(m.WAN) && m.Tier == low {
			out[m.WAN] = true
		}
	}
	return out
}

// preferred6 tells which WANs' prefixes devices of a network should use for
// new connections, and whether the network can reach the internet over IPv6
// at all. It follows the group chains: a source from these WANs needs no
// translation.
func (d *Daemon) preferred6(n *config.Network, v6 map[string]bool) (map[string]bool, bool) {
	c := d.cfg
	wan := func(name string) bool { return c.WAN(name) != nil && d.live[name] && v6[name] }
	groups := c.AllGroups()
	group := func(name string) *config.Group {
		for i := range groups {
			if groups[i].Name == name {
				return &groups[i]
			}
		}
		return &groups[0] // the default group
	}
	some := func(m map[string]bool) bool { return len(m) > 0 }
	target := c.Target(n)
	if c.WAN(target) != nil {
		ok := wan(target)
		return map[string]bool{target: ok}, ok
	}
	sources := tier(groups[0], wan) // through a VPN, the source is translated anyway
	if c.VPN(target) != nil {
		return sources, d.live[target] && v6[target]
	}
	g := group(target)
	use := tier(*g, func(name string) bool { return d.live[name] })
	for name := range use {
		if c.VPN(name) != nil {
			for name := range use {
				if v6[name] {
					return sources, true
				}
			}
			return sources, false // the group's IPv6 is dropped, see compile.GroupRules
		}
	}
	if p := tier(*g, wan); some(p) {
		return p, true
	}
	if g.WhenAllDown == "default" {
		return sources, some(sources)
	}
	return nil, false
}

// sync6 is apply6 for everyone but the event that needs the error: IPv6 is
// runtime state, and a problem with it must never send the router back to an
// older configuration. Reconcile tries again.
func (d *Daemon) sync6() {
	if err := d.apply6(); err != nil {
		if !d.retry6 {
			log.Printf("IPv6: %v; trying again", err)
			d.news.add("warning", "IPv6 could not be updated, the router keeps trying")
		}
		d.retry6 = true
		return
	}
	if d.retry6 {
		log.Print("IPv6 is up to date again")
	}
	d.retry6 = false
}

// former6 are subnets that a network had, but no longer has because of a new
// configuration, and until when. Its devices would go on using their old
// addresses for hours, so they are told to stop.
func former6(old map[string]map[netip.Prefix]time.Time, before, after map[string][]netip.Prefix, now time.Time) map[string]map[netip.Prefix]time.Time {
	used := map[netip.Prefix]bool{}
	for _, l := range after {
		for _, s := range l {
			used[s] = true
		}
	}
	out := map[string]map[netip.Prefix]time.Time{}
	for name := range after {
		out[name] = map[netip.Prefix]time.Time{}
		for _, s := range before[name] {
			out[name][s] = now.Add(retireFor)
		}
		maps.Copy(out[name], old[name]) // the time runs from when it was lost
		maps.DeleteFunc(out[name], func(s netip.Prefix, until time.Time) bool { return used[s] || !until.After(now) })
	}
	return out
}

// apply6 brings addresses, routes, firewall sets and announcements in line
// with what the providers delegated. The caller holds the lock.
func (d *Daemon) apply6() error {
	d.soon6 = false
	c := d.cfg
	if c == nil {
		return nil
	}
	now := time.Now()
	secs := func(t time.Time) int { return max(0, int(t.Sub(now).Seconds())) }
	delegated := map[int][]netip.Prefix{}
	for _, w := range c.WANs {
		if w.IPv6 != config.IPv6Static {
			continue
		}
		l := d.leases6[w.ID()].update(Event6{What: "fixed", Gateway: w.Gateway6, Address: w.Address6, Prefix: w.Prefix6}, now)
		if !reflect.DeepEqual(l, d.leases6[w.ID()]) {
			if err := d.storeLease6(w.ID(), l); err != nil {
				return err
			}
		}
	}
	for _, w := range c.WANs {
		l := d.leases6[w.ID()]
		if !w.HasIPv6() {
			continue
		}
		l.Old = slices.DeleteFunc(l.Old, func(r Retired) bool { return !r.Until.After(now) })
		d.leases6[w.ID()] = l
		if l.Prefix.IsValid() {
			delegated[w.Path] = append(delegated[w.Path], l.Prefix)
		}
		for _, o := range l.Old {
			delegated[w.Path] = append(delegated[w.Path], o.Prefix)
		}
	}
	v6 := d.carries6()
	var nets []compile.Net6
	var ras []compile.RA
	var addrs []func()
	nets6 := map[string][]netip.Prefix{}
	for i := range c.Networks {
		n := &c.Networks[i]
		net := compile.Net6{Network: n.Name, Dev: n.Dev(), Own: map[string]netip.Prefix{}}
		ra := compile.RA{Dev: n.Dev()}
		var keep []netip.Prefix // preferred lifetime 0 for these
		if c.NoIPv6(n) == "" {
			pref, reach := d.preferred6(n, v6)
			ra.Default = reach
			for _, w := range c.WANs {
				l := d.leases6[w.ID()]
				if !w.HasIPv6() {
					continue
				}
				if s, ok := config.Subnet64(l.Prefix, n.IPv6.Subnet); ok {
					net.Own[w.ID()], net.All = s, append(net.All, s)
					a := compile.Announce{Prefix: s, Valid: secs(l.Valid), Preferred: secs(l.Preferred), Fixed: l.Fixed}
					if l.Fixed {
						a.Valid, a.Preferred = fixedValid, fixedPreferred
					}
					if !pref[w.ID()] {
						a.Preferred = 0
					}
					ra.Prefixes = append(ra.Prefixes, a)
				}
				for _, o := range l.Old {
					// A prefix that only changed its length gives the same /64: it stays current.
					if s, ok := config.Subnet64(o.Prefix, n.IPv6.Subnet); ok && !slices.Contains(net.All, s) {
						net.All, keep = append(net.All, s), append(keep, s)
						ra.Prefixes = append(ra.Prefixes, compile.Announce{Prefix: s, Valid: secs(o.Until)})
					}
				}
			}
		}
		addrs = append(addrs, func() {
			if err := addresses6(n.Dev(), net.All, keep); err != nil {
				log.Print(err)
			}
		})
		nets6[n.Name] = net.All
		if len(net.All) > 0 {
			nets = append(nets, net)
			ras = append(ras, ra)
		}
	}
	d.former6 = former6(d.former6, d.nets6, nets6, now)
	for i := range ras {
		for _, s := range slices.SortedFunc(maps.Keys(d.former6[nets[i].Network]), netip.Prefix.Compare) {
			ras[i].Prefixes = append(ras[i].Prefixes, compile.Announce{Prefix: s, Valid: secs(d.former6[nets[i].Network][s])})
		}
	}
	// The firewall first: without its sets, the new addresses would only be
	// dropped. If it refuses, everything stays as it was, and closed.
	err := nft(compile.Sets6(c, delegated, nets) + compile.NPT6(c, delegated, nets) + compile.GroupUpdate(c, d.live, v6))
	if err != nil {
		return fmt.Errorf("IPv6 firewall sets: %w", err)
	}
	for _, f := range addrs {
		f()
	}
	d.live6, d.nets6 = v6, nets6
	for _, w := range c.WANs {
		if err := address6(w.Dev(), w.Address6); err != nil {
			log.Print(err)
		}
		d.routes6(w)
	}
	d.mainRoute6()
	return d.announce(ras)
}

// linkLocal reads from "ip -j addr" if there is a link-local address.
func linkLocal(out []byte) bool {
	var l []struct {
		Info []struct {
			Local netip.Addr `json:"local"`
		} `json:"addr_info"`
	}
	json.Unmarshal(out, &l)
	for _, x := range l {
		for _, i := range x.Info {
			if i.Local.IsLinkLocalUnicast() {
				return true
			}
		}
	}
	return false
}

// address6 gives a WAN the IPv6 address of the configuration, and takes away an
// older one. What router advertisements and DHCPv6 gave stays.
func address6(dev string, want netip.Prefix) error {
	out, err := run("", "ip", "-6", "-j", "addr", "show", "dev", dev)
	if err != nil {
		if want.IsValid() {
			return err
		}
		return nil // PPPoE is not connected
	}
	have := readExtra(out)
	for a := range have {
		if a != want {
			run("", "ip", "-6", "addr", "del", a.String(), "dev", dev)
		}
	}
	if want.IsValid() && !linkLocal(out) {
		// dhcpcd takes the link-local address with it when it stops. Without
		// one, the router asks nobody for the gateway's MAC address.
		mode := "/proc/sys/net/ipv6/conf/" + dev + "/addr_gen_mode"
		if err := errors.Join(os.WriteFile(mode, []byte("1"), 0o644), os.WriteFile(mode, []byte("0"), 0o644)); err != nil {
			return err
		}
	}
	if want.IsValid() && !have[want] {
		_, err = run("", "ip", "-6", "addr", "replace", want.String(), "dev", dev, "nodad", "proto", extraProto)
	}
	return err
}

// addresses6 gives a network's interface the router's address in each of its
// /64s, adding before removing, so that a new prefix never leaves a gap.
func addresses6(dev string, want, deprecated []netip.Prefix) error {
	out, err := run("", "ip", "-6", "-j", "addr", "show", "dev", dev, "scope", "global")
	if err != nil {
		return err
	}
	var l []struct {
		Info []struct {
			Local string `json:"local"`
			Bits  int    `json:"prefixlen"`
		} `json:"addr_info"`
	}
	if err := json.Unmarshal(out, &l); err != nil {
		return err
	}
	var s script
	mine := map[netip.Prefix]bool{}
	for _, p := range want {
		a := netip.PrefixFrom(p.Addr().Next(), 64) // ::1
		mine[a] = true
		life := "forever"
		if slices.Contains(deprecated, p) {
			life = "0" // replies only; new connections use the current prefix
		}
		s.do("ip", "-6 addr replace", a.String(), "dev", dev, "valid_lft", "forever", "preferred_lft", life)
	}
	for _, x := range l {
		for _, i := range x.Info {
			if a, err := netip.ParseAddr(i.Local); err == nil && !mine[netip.PrefixFrom(a, i.Bits)] {
				s.do("ip", "-6 addr del", netip.PrefixFrom(a, i.Bits).String(), "dev", dev)
			}
		}
	}
	return s.err
}

// routes6 fills the IPv6 half of a WAN's table. Like IPv4, it ends in an
// unreachable entry, so marked traffic never takes another way.
func (d *Daemon) routes6(w config.WAN) {
	table := fmt.Sprint(1000 + w.Path)
	if _, err := run("", "ip", "-6", "route", "replace", "unreachable", "default", "metric", "4294967295", "table", table); err != nil {
		log.Print(err)
	}
	gw := d.leases6[w.ID()].Gateway
	if w.HasIPv6() && gw.IsValid() {
		d.default6(w, "table", table)
	} else {
		run("", "ip", "-6", "route", "del", "unicast", "default", "table", table)
	}
}

// mainRoute6 points the router's own IPv6 at the best WAN that has it.
func (d *Daemon) mainRoute6() {
	var best *config.WAN
	rank := func(w *config.WAN) int {
		r := w.Tier*1000 - w.Weight
		if !d.live[w.ID()] {
			r += 1 << 20
		}
		return r
	}
	for i := range d.cfg.WANs {
		w := &d.cfg.WANs[i]
		if d.live6[w.ID()] && (best == nil || rank(w) < rank(best)) {
			best = w
		}
	}
	if best == nil {
		run("", "ip", "-6", "route", "del", "unicast", "default")
		return
	}
	d.default6(*best)
}

// default6 sets a default route through a WAN.
func (d *Daemon) default6(w config.WAN, more ...string) {
	args := append([]string{"-6", "route", "replace", "default", "via", d.leases6[w.ID()].Gateway.String(), "dev", v6Dev(w)}, more...)
	if src := d.source6(w); src.IsValid() {
		if _, err := run("", "ip", append(args, "src", src.String())...); err == nil {
			return
		}
		d.soon6 = true // the kernel takes a new address after a second or two
	}
	if _, err := run("", "ip", args...); err != nil {
		log.Print(err) // a PPPoE session can end at any moment
	}
}

// source6 is what the router itself sends from through a WAN with a fixed subnet
// and no address there that the internet reaches. Otherwise the kernel could take one of another
// provider, which this one drops. With router advertisements, it knows.
func (d *Daemon) source6(w config.WAN) netip.Addr {
	if w.IPv6 != config.IPv6Static || w.Address6.IsValid() && !w.Address6.Addr().IsLinkLocalUnicast() && !w.Address6.Addr().IsPrivate() {
		return netip.Addr{}
	}
	for _, n := range d.cfg.Networks {
		for _, p := range d.nets6[n.Name] {
			if w.Prefix6.Contains(p.Addr()) {
				return p.Addr().Next()
			}
		}
	}
	return netip.Addr{}
}

// announce tells the networks about their prefixes, or stops telling.
func (d *Daemon) announce(ras []compile.RA) error {
	d.announces = len(ras) > 0
	if len(ras) == 0 {
		return service("stop", "thermo-ra.service")
	}
	changed, err := writeFile(runDir+"/services/radvd.conf", []byte(compile.Radvd(ras)))
	if err != nil {
		return err
	}
	if changed {
		return service("reload-or-restart", "thermo-ra.service")
	}
	return service("start", "thermo-ra.service")
}

// startIPv6 runs the IPv6 client of a WAN whose interface exists.
func startIPv6(w config.WAN) error {
	if w.IPv6 != config.IPv6Auto {
		return nil
	}
	return service("restart", v6Unit(v6Dev(w)))
}
