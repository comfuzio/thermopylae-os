package netd

import (
	"net/netip"
	"os"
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
