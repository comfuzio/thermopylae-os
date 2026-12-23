package netd

import (
	"context"
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/alerts"
	"github.com/comfuzio/thermopylae-os/internal/compile"
	"github.com/comfuzio/thermopylae-os/internal/config"
)

// Who tries the WireGuard servers. WireGuard answers nobody without a key, so a
// stranger does not even learn that there is a server. We count them, tell about
// a flood, and tell when a device connects from a network it never used before:
// then somebody else may have its key. Nobody is blocked for this, because the
// sender of such a packet can be forged, and the victim would be locked out.

const (
	mostKnocks = 8192 // addresses remembered for each server
	mostPlaces = 32   // networks remembered for each device
)

type knocks struct {
	from  map[netip.Addr]time.Time // when each address last sent something new
	cut   int64                    // the counter of the flood, as last read
	flood time.Time                // when something was last cut off
	told  time.Time                // when the flood was last reported
	// places are the networks each device used, by its public key, the latest last.
	places map[string][]netip.Prefix
}

// place is the network an address belongs to, wide enough that a phone which
// gets another address from the same provider mostly stays in it.
func place(a netip.Addr) netip.Prefix {
	a = a.Unmap()
	p, _ := a.Prefix(map[bool]int{true: 16, false: 32}[a.Is4()])
	return p
}

// strangers counts the addresses that belong to no network its devices used.
func (k *knocks) strangers(w *config.WireGuard) (n int) {
	own := map[netip.Prefix]bool{}
	for _, p := range w.Peers {
		for _, x := range k.places[p.PublicKey] {
			own[x] = true
		}
	}
	for a := range k.from {
		if !own[place(a)] {
			n++
		}
	}
	return n
}

// arrive notes who sent something, and forgets who did so more than a day ago.
func (k *knocks) arrive(from []netip.Addr, now time.Time) {
	for a, t := range k.from {
		if now.Sub(t) > 24*time.Hour {
			delete(k.from, a)
		}
	}
	for _, a := range from {
		if _, ok := k.from[a]; ok || len(k.from) < mostKnocks {
			k.from[a] = now
		}
	}
}

// moved notes where a device is, and tells whether it was never in that network
// although it was in others before.
func (k *knocks) moved(key string, at netip.Addr) (news, changed bool) {
	if !at.IsValid() || at.IsPrivate() || at.IsLinkLocalUnicast() || at.IsLoopback() {
		return false, false // at home, or in a network that says nothing
	}
	p, was := place(at), k.places[key]
	if len(was) > 0 && was[len(was)-1] == p {
		return false, false
	}
	i := slices.Index(was, p)
	if i >= 0 {
		was = slices.Delete(slices.Clone(was), i, i+1)
	}
	news = i < 0 && len(was) > 0
	was = append(slices.Clone(was), p)
	k.places[key] = was[max(0, len(was)-mostPlaces):]
	return news, true
}

// overflow takes the counter of what was cut off. It starts again at 0 when the
// firewall is loaded anew.
func (k *knocks) overflow(count int64, now time.Time) (tell bool) {
	more := count > k.cut
	k.cut = count
	if !more {
		return false
	}
	k.flood = now
	if now.Sub(k.told) < time.Hour {
		return false
	}
	k.told = now
	return true
}

func (d *Daemon) placesFile() string { return filepath.Join(d.Store.Dir, "wireguard-places.json") }

// watchServers looks once a minute.
func (d *Daemon) watchServers(ctx context.Context, c *config.Config) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	d.mu.Lock()
	d.readPlaces(c)
	d.mu.Unlock()
	for {
		changed := false
		for _, w := range c.Servers() {
			from, cut, ok := readKnocks(w.Name)
			ends := endpoints(w)
			d.mu.Lock()
			if ctx.Err() != nil {
				d.mu.Unlock()
				return
			}
			changed = d.look(w, from, cut, ok, ends, time.Now()) || changed
			d.mu.Unlock()
		}
		if changed {
			d.mu.Lock()
			d.writePlaces(c)
			d.mu.Unlock()
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// look judges what was read about one server. The caller holds the lock.
func (d *Daemon) look(w *config.WireGuard, from []netip.Addr, cut int64, ok bool, ends map[string]netip.Addr, now time.Time) (changed bool) {
	k := d.knocks[w.Name]
	if ok {
		k.arrive(from, now)
		if k.overflow(cut, now) {
			d.news.alert("warning", alerts.WGFlood, w.Name, "Somebody floods the port of WireGuard server %s. The router cuts it down, your devices stay connected", w.Name)
		}
	}
	for _, p := range w.Peers {
		news, moved := k.moved(p.PublicKey, ends[p.PublicKey])
		if news && !w.Quiet {
			d.news.alert("warning", alerts.WGPlace, w.Name+"/"+p.Name, "%s connected to WireGuard server %s from a network it never used before. If that was not you, turn the device off", p.Name, w.Name)
		}
		changed = changed || moved
	}
	return changed
}

// readPlaces prepares what is remembered about the servers of a configuration.
func (d *Daemon) readPlaces(c *config.Config) {
	var saved map[string][]netip.Prefix
	if b, err := os.ReadFile(d.placesFile()); err == nil {
		json.Unmarshal(b, &saved) // a damaged file only means that we learn again
	}
	old := d.knocks
	d.knocks = map[string]*knocks{}
	for _, w := range c.Servers() {
		k := old[w.Name]
		if k == nil {
			k = &knocks{from: map[netip.Addr]time.Time{}, places: map[string][]netip.Prefix{}}
		}
		for _, p := range w.Peers {
			if k.places[p.PublicKey] == nil && saved[p.PublicKey] != nil {
				k.places[p.PublicKey] = saved[p.PublicKey]
			}
		}
		d.knocks[w.Name] = k
	}
}

// writePlaces keeps the networks over a restart, only for devices that exist.
func (d *Daemon) writePlaces(c *config.Config) {
	all := map[string][]netip.Prefix{}
	for _, w := range c.Servers() {
		for _, p := range w.Peers {
			if l := d.knocks[w.Name].places[p.PublicKey]; l != nil {
				all[p.PublicKey] = l
			}
		}
	}
	b, _ := json.Marshal(all)
	writeFileMode(d.placesFile(), b, 0o600)
}

// endpoints are the addresses from which devices are connected now.
func endpoints(w *config.WireGuard) map[string]netip.Addr {
	out := map[string]netip.Addr{}
	b, _ := run("", "wg", "show", w.Dev(), "endpoints")
	for line := range strings.Lines(string(b)) {
		if f := strings.Fields(line); len(f) == 2 {
			if a, err := netip.ParseAddrPort(f[1]); err == nil {
				out[f[0]] = a.Addr().Unmap()
			}
		}
	}
	return out
}

// readKnocks asks the firewall who sent something new, and what was cut off.
func readKnocks(server string) (from []netip.Addr, cut int64, ok bool) {
	for _, family := range []int{4, 6} {
		b, err := run("", "nft", "-j", "list", "set", "inet", "thermopylae", compile.KnockSet(server, family))
		if err != nil {
			return nil, 0, false
		}
		from = append(from, knockers(b)...)
	}
	b, err := run("", "nft", "-j", "list", "counter", "inet", "thermopylae", compile.FloodCounter(server))
	if err != nil {
		return nil, 0, false
	}
	var l struct {
		All []struct {
			Counter *struct{ Packets int64 } `json:"counter"`
		} `json:"nftables"`
	}
	json.Unmarshal(b, &l)
	for _, x := range l.All {
		if x.Counter != nil {
			cut = x.Counter.Packets
		}
	}
	return from, cut, true
}

// knockers reads the addresses of a set as nft writes it.
func knockers(b []byte) (out []netip.Addr) {
	var l struct {
		All []struct {
			Set *struct {
				Elem []struct {
					Elem struct{ Val netip.Addr } `json:"elem"`
				} `json:"elem"`
			} `json:"set"`
		} `json:"nftables"`
	}
	json.Unmarshal(b, &l)
	for _, x := range l.All {
		if x.Set != nil {
			for _, e := range x.Set.Elem {
				out = append(out, e.Elem.Val)
			}
		}
	}
	return out
}
