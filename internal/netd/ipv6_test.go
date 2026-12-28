package netd

import (
	"net/netip"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

func TestLease6(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	p1, p2 := netip.MustParsePrefix("2001:db8:100::/56"), netip.MustParsePrefix("2001:db8:200::/56")
	gw := netip.MustParseAddr("fe80::1")
	l := Lease6{}.update(Event6{What: "ra", Gateway: gw}, now)
	l = l.update(Event6{What: "dhcp6", Prefix: p1, Valid: 7200, Preferred: 3600}, now)
	if l.Gateway != gw || l.Prefix != p1 || !l.Valid.Equal(now.Add(2*time.Hour)) || len(l.Old) != 0 {
		t.Fatalf("%+v", l)
	}
	if again := l.update(Event6{What: "dhcp6", Prefix: p1, Valid: 7200, Preferred: 3600}, now.Add(time.Hour)); len(again.Old) != 0 {
		t.Error("a renewed prefix is not old")
	}

	// A new prefix: the old one stays for a while, deprecated, but not longer than it is valid.
	l = l.update(Event6{What: "dhcp6", Prefix: p2, Valid: 86400, Preferred: 14400}, now.Add(time.Hour))
	if l.Prefix != p2 || len(l.Old) != 1 || l.Old[0].Prefix != p1 || !l.Old[0].Until.Equal(now.Add(2*time.Hour)) {
		t.Fatalf("%+v", l)
	}
	if later := l.update(Event6{What: "ra", Gateway: gw}, now.Add(3*time.Hour)); len(later.Old) != 0 {
		t.Error("an old prefix is forgotten once its time is up")
	}
	if back := l.update(Event6{What: "dhcp6", Prefix: p1, Valid: 86400, Preferred: 14400}, now.Add(time.Hour)); back.Prefix != p1 || len(back.Old) != 1 || back.Old[0].Prefix != p2 {
		t.Errorf("the first prefix came back: %+v", back)
	}

	// Lost router: no gateway, the prefix stays. Link down: everything goes.
	if x := l.update(Event6{What: "ra", Lost: true}, now.Add(time.Hour)); x.Gateway.IsValid() || x.Prefix != p2 {
		t.Errorf("%+v", x)
	}
	if x := l.update(Event6{What: "down"}, now.Add(time.Hour)); x.Gateway.IsValid() || x.Prefix.IsValid() || len(x.Old) != 2 {
		t.Errorf("%+v", x)
	}
	if x := l.update(Event6{What: "dhcp6", Prefix: netip.MustParsePrefix("2001:db8:300::1/56"), Valid: 60}, now); x.Prefix.String() != "2001:db8:300::/56" {
		t.Errorf("not masked: %v", x.Prefix)
	}
}

func TestFixedLease6(t *testing.T) {
	now := time.Now()
	gw := netip.MustParseAddr("fe80::1")
	one, two := netip.MustParsePrefix("2001:db8:1::/64"), netip.MustParsePrefix("2001:db8:2::/64")
	e := Event6{What: "fixed", Gateway: gw, Prefix: one}
	l := Lease6{}.update(e, now)
	if l.Prefix != one || l.Gateway != gw || !l.Fixed || len(l.Old) != 0 {
		t.Error(l)
	}
	if again := l.update(e, now.Add(time.Hour)); !reflect.DeepEqual(again, l) {
		t.Error("the same again is a change:", again)
	}
	e.Prefix = two
	if l = l.update(e, now); l.Prefix != two || len(l.Old) != 1 || l.Old[0].Prefix != one || !l.Old[0].Until.Equal(now.Add(retireFor)) {
		t.Error(l)
	}
	// Back to what the provider announces: the fixed one is not current any more.
	if l = l.update(Event6{What: "down"}, now); l.Prefix.IsValid() || l.Gateway.IsValid() || l.Fixed || len(l.Old) != 2 {
		t.Error(l)
	}
}

func TestSource6(t *testing.T) {
	p := netip.MustParsePrefix
	d := &Daemon{cfg: &config.Config{Networks: []config.Network{{Name: "guest"}, {Name: "lan"}}},
		nets6: map[string][]netip.Prefix{"lan": {p("2001:db8:b::/64"), p("2001:db8:a::/64")}}}
	w := config.WAN{IPv6: config.IPv6Static, Prefix6: p("2001:db8:a::/56"), Address6: p("fe80::2/64")}
	if a := d.source6(w); a.String() != "2001:db8:a::1" {
		t.Error(a)
	}
	w.Address6 = p("fd00:1::2/64")
	if a := d.source6(w); a.String() != "2001:db8:a::1" {
		t.Error("nobody answers a private address:", a)
	}
	w.Address6 = p("2001:db8:f::2/64")
	if a := d.source6(w); a.IsValid() {
		t.Error("it has an address of its own there:", a)
	}
	if a := d.source6(config.WAN{IPv6: config.IPv6Auto}); a.IsValid() {
		t.Error(a)
	}
}

func TestPreferred6(t *testing.T) {
	raw, err := os.ReadFile("../config/testdata/full.json")
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	for i := range c.WANs {
		c.WANs[i].IPv6 = config.IPv6Auto
	}
	lan, iot := &c.Networks[0], &c.Networks[1]
	all := map[string]bool{"wan1": true, "wan2": true, "mullvad": true}
	for _, x := range []struct {
		name     string
		rules    []config.TrafficRule
		live, v6 map[string]bool
		net      *config.Network
		want     []string
		reach    bool
	}{
		{"default group", nil, all, all, lan, []string{"wan1", "wan2"}, true},
		{"wan1 without IPv6 now", nil, all, map[string]bool{"wan2": true}, lan, []string{"wan2"}, true},
		{"wan1 down", nil, map[string]bool{"wan2": true}, all, lan, []string{"wan2"}, true},
		{"nothing works", nil, map[string]bool{}, all, lan, nil, false},
		{"a network through one WAN", []config.TrafficRule{{Network: "iot", Via: "wan2"}}, all, all, iot, []string{"wan2"}, true},
		{"that WAN down", []config.TrafficRule{{Network: "iot", Via: "wan2"}}, map[string]bool{"wan1": true}, all, iot, nil, false},
		{"tiers", []config.TrafficRule{{Network: "iot", Via: "backup"}}, all, all, iot, []string{"wan1"}, true},
		{"tier 1 down", []config.TrafficRule{{Network: "iot", Via: "backup"}}, map[string]bool{"wan2": true}, all, iot, []string{"wan2"}, true},
		{"block", []config.TrafficRule{{Network: "iot", Via: "private"}}, map[string]bool{"wan2": true}, all, iot, nil, false},
		{"VPN with IPv6", []config.TrafficRule{{Network: "iot", Via: "mullvad"}}, all, all, iot, []string{"wan1", "wan2"}, true},
		{"VPN without IPv6", []config.TrafficRule{{Network: "iot", Via: "hidden_net"}}, all, map[string]bool{"wan1": true, "wan2": true}, iot, []string{"wan1", "wan2"}, false},
	} {
		c.Rules = x.rules
		d := &Daemon{cfg: c, live: x.live}
		got, reach := d.preferred6(x.net, x.v6)
		var names []string
		for _, w := range c.WANs {
			if got[w.Port] {
				names = append(names, w.Port)
			}
		}
		if reach != x.reach || len(names) != len(x.want) || (len(names) > 0 && names[0] != x.want[0]) || (len(names) > 1 && names[1] != x.want[1]) {
			t.Errorf("%s: got %v %v, want %v %v", x.name, names, reach, x.want, x.reach)
		}
	}
}

func TestNoPrefix(t *testing.T) {
	addr, pfx := netip.MustParsePrefix("2001:db8:1::5/128"), netip.MustParsePrefix("2001:db8:100::/56")
	for _, c := range []struct {
		leases map[string]Lease6
		want   string
	}{
		{map[string]Lease6{}, "waiting for a prefix from the provider"},
		{map[string]Lease6{"wan1": {}}, "waiting for a prefix from the provider"},
		{map[string]Lease6{"wan1": {Address: addr}}, "the provider gave an address but no prefix"},
		{map[string]Lease6{"wan1": {Address: addr}, "wan2": {Prefix: pfx}}, "subnet 3 does not fit into the prefix the provider gave"},
	} {
		if got := noPrefix(c.leases, 3); got != c.want {
			t.Errorf("%v: got %q, want %q", c.leases, got, c.want)
		}
	}
}

func TestLinkLocal(t *testing.T) {
	for in, want := range map[string]bool{
		`[{"ifname":"wan1","addr_info":[{},{"local":"2001:db8::1","prefixlen":64},{"local":"fe80::1","prefixlen":64}]}]`: true,
		`[{"ifname":"wan1","addr_info":[{"local":"fd5f:41c5:9e07::2","prefixlen":64}]}]`:                                 false,
		`[{}]`: false, ``: false,
	} {
		if got := linkLocal([]byte(in)); got != want {
			t.Errorf("%s: %v", in, got)
		}
	}
}

// A device must not go on with an address from a subnet that its network lost.
func TestFormer6(t *testing.T) {
	p := netip.MustParsePrefix
	a, b, now := p("2001:db8:1::/64"), p("2001:db8:2::/64"), time.Now()
	one := former6(nil, map[string][]netip.Prefix{"lan": {a}}, map[string][]netip.Prefix{"lan": {b}}, now)
	if until := one["lan"][a]; len(one["lan"]) != 1 || !until.Equal(now.Add(retireFor)) {
		t.Fatal(one)
	}
	later := now.Add(time.Hour)
	if two := former6(one, map[string][]netip.Prefix{"lan": {b}}, map[string][]netip.Prefix{"lan": {b}}, later); !two["lan"][a].Equal(now.Add(retireFor)) || len(two["lan"]) != 1 {
		t.Error("the time must run from when it was lost", two)
	}
	if x := former6(one, nil, map[string][]netip.Prefix{"lan": {b}, "iot": {a}}, later); len(x["lan"]) != 0 {
		t.Error("another network has it now", x)
	}
	if x := former6(one, nil, map[string][]netip.Prefix{"lan": {b}}, now.Add(retireFor)); len(x["lan"]) != 0 {
		t.Error("it is over", x)
	}
}
