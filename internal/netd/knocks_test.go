package netd

import (
	"fmt"
	"net/netip"
	"testing"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/alerts"
	"github.com/comfuzio/thermopylae-os/internal/config"
)

func TestKnocks(t *testing.T) {
	a, now := netip.MustParseAddr, time.Unix(1_800_000_000, 0)
	w := &config.WireGuard{Name: "home", Peers: []config.Peer{{Name: "phone", PublicKey: "P"}}}
	c := &config.Config{WireGuard: config.WireGuards{*w}}
	d := &Daemon{}
	d.readPlaces(c)
	texts := func() (out []string) {
		for _, e := range d.news.list {
			out = append(out, string(e.Kind)+" "+e.Subject)
		}
		return
	}
	at := func(addr string) map[string]netip.Addr { return map[string]netip.Addr{"P": a(addr)} }

	// The first network is learned, a private address says nothing, and a new
	// address in the same network is no news.
	if !d.look(w, nil, 0, true, at("198.51.100.7"), now) || d.look(w, nil, 0, true, at("192.168.1.4"), now) || d.look(w, nil, 0, true, at("198.51.7.7"), now) || len(texts()) != 0 {
		t.Fatal("too much news:", texts())
	}
	d.look(w, nil, 0, true, at("203.0.113.5"), now)
	if got := fmt.Sprint(texts()); got != "[wireguard.place home/phone]" {
		t.Fatal(got)
	}
	d.look(w, nil, 0, true, at("198.51.100.7"), now) // back in a known one
	if len(texts()) != 1 {
		t.Fatal(texts())
	}
	w.Quiet = true
	d.look(w, nil, 0, true, at("192.0.2.5"), now)
	if len(texts()) != 1 || len(d.knocks["home"].places["P"]) != 3 {
		t.Fatal("quiet, but still learned:", texts(), d.knocks["home"].places)
	}

	// Strangers are who came from other networks, each counted once, for a day.
	d.look(w, []netip.Addr{a("203.0.113.9"), a("100.70.1.1"), a("2001:db8:5::1")}, 0, true, nil, now)
	d.look(w, []netip.Addr{a("100.70.1.1")}, 0, true, nil, now.Add(20*time.Hour))
	if n := d.knocks["home"].strangers(w); n != 2 {
		t.Error("strangers:", n)
	}
	d.look(w, nil, 0, true, nil, now.Add(25*time.Hour))
	if n := d.knocks["home"].strangers(w); n != 1 {
		t.Error("strangers a day later:", n)
	}

	// A flood is told once an hour, also when the counter began anew.
	for i, x := range []struct {
		cut  int64
		at   time.Duration
		want int
	}{{50, 0, 1}, {50, time.Minute, 1}, {90, 2 * time.Minute, 1}, {0, 3 * time.Minute, 1}, {5, 2 * time.Hour, 2}} {
		d.look(w, nil, x.cut, true, nil, now.Add(x.at))
		n := 0
		for _, e := range d.news.list {
			if e.Kind == alerts.WGFlood {
				n++
			}
		}
		if n != x.want {
			t.Errorf("step %d: %d floods told, want %d", i, n, x.want)
		}
	}
}

func TestKnocksHaveLimits(t *testing.T) {
	k := &knocks{from: map[netip.Addr]time.Time{}, places: map[string][]netip.Prefix{}}
	now := time.Unix(1_800_000_000, 0)
	var many []netip.Addr
	for i := range 3 * mostKnocks {
		many = append(many, netip.AddrFrom4([4]byte{100, byte(i >> 16), byte(i >> 8), byte(i)}))
	}
	k.arrive(many, now)
	if len(k.from) != mostKnocks {
		t.Error("addresses:", len(k.from))
	}
	for i := range 100 {
		k.moved("P", netip.AddrFrom4([4]byte{100, byte(i), 1, 1}))
	}
	if l := k.places["P"]; len(l) != mostPlaces || l[mostPlaces-1].String() != "100.99.0.0/16" {
		t.Error("networks:", l)
	}
}

func TestKnockers(t *testing.T) {
	got := knockers([]byte(`{"nftables": [{"metainfo": {"version": "1.1.5"}}, {"set": {"family": "inet", "name": "wg_from4_home", "type": "ipv4_addr", "elem": [
		{"elem": {"val": "198.51.100.7", "timeout": 180, "expires": 170}}, {"elem": {"val": "203.0.113.5", "timeout": 180, "expires": 9}}]}}]}`))
	if fmt.Sprint(got) != "[198.51.100.7 203.0.113.5]" {
		t.Error(got)
	}
	if got := knockers([]byte(`{"nftables": [{"set": {"name": "wg_from6_home"}}]}`)); len(got) != 0 {
		t.Error(got)
	}
}
