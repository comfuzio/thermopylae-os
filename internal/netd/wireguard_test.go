package netd

import (
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/dyndns"
)

func TestServerConf(t *testing.T) {
	_, pub := config.NewKeys()
	w := &config.WireGuard{Port: 51821, Range: netip.MustParsePrefix("10.255.0.0/24"), Range6: config.WireGuardRange6, PrivateKey: "KEY",
		Peers: []config.Peer{{Name: "a", Address: netip.MustParseAddr("10.255.0.7"), PublicKey: pub, PresharedKey: "PSK"}}}
	s := serverConf(w)
	for _, want := range []string{"PrivateKey = KEY\n", "ListenPort = 51821\n", "PublicKey = " + pub + "\n", "AllowedIPs = 10.255.0.7/32, fd3c:9e4b:1a07::7/128\n", "PresharedKey = PSK\n"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in\n%s", want, s)
		}
	}
	if strings.Contains(s, "Address =") || strings.Contains(s, "DNS") {
		t.Error("wg cannot read the fields of wg-quick")
	}
	w.Peers[0].Off = true
	if s := serverConf(w); strings.Contains(s, pub) || !strings.Contains(s, "PrivateKey = KEY\n") {
		t.Errorf("a device that is turned off may still connect:\n%s", s)
	}
}

func TestPublicHost(t *testing.T) {
	c := &config.Config{WANs: []config.WAN{
		{Port: "voice", Addressing: "dhcp", Only: []netip.Prefix{netip.MustParsePrefix("10.200.0.0/16")}},
		{Port: "wan1", Addressing: "dhcp"},
	}, WireGuard: config.WireGuards{{Name: "home", Port: 51820}}}
	d := &Daemon{leases: map[string]Lease{"voice": {Address: netip.MustParsePrefix("10.200.1.5/16")}}}
	if h, note := d.publicHost(c, &c.WireGuard[0]); h != "" || !strings.Contains(note, "no internet address") {
		t.Error(h, note)
	}
	d.leases["wan1"] = Lease{Address: netip.MustParsePrefix("192.168.1.20/24")}
	if h, note := d.publicHost(c, &c.WireGuard[0]); h != "192.168.1.20" || !strings.Contains(note, "Forward UDP port 51820") {
		t.Error(h, note)
	}
	d.leases["wan1"] = Lease{Address: netip.MustParsePrefix("203.0.113.9/24")}
	if h, note := d.publicHost(c, &c.WireGuard[0]); h != "203.0.113.9" || !strings.Contains(note, "dynamic DNS") {
		t.Error(h, note)
	}
	c.DynDNS = []dyndns.Name{{Host: "gate.example.eu"}}
	if h, note := d.publicHost(c, &c.WireGuard[0]); h != "gate.example.eu" || note != "" {
		t.Error("the name that follows the address:", h, note)
	}
	d.leases["wan1"] = Lease{Address: netip.MustParsePrefix("192.168.1.20/24")}
	if h, note := d.publicHost(c, &c.WireGuard[0]); h != "gate.example.eu" || !strings.Contains(note, "Forward UDP port 51820") {
		t.Error("behind another router:", h, note)
	}
	d.leases["wan1"] = Lease{Address: netip.MustParsePrefix("100.70.0.5/24")}
	if h, _ := d.publicHost(c, &c.WireGuard[0]); h != "100.70.0.5" {
		t.Error("a name cannot help with a shared address:", h)
	}
	c.DynDNS = nil
	c.WireGuard[0].WANs = []string{"voice"}
	if h, _ := d.publicHost(c, &c.WireGuard[0]); h != "" {
		t.Error("the address of a connection on which the port is closed:", h)
	}
	c.WireGuard[0].Host = "home.example.eu"
	if h, note := d.publicHost(c, &c.WireGuard[0]); h != "home.example.eu" || note != "" {
		t.Error(h, note)
	}
}

func TestCutOff(t *testing.T) {
	a := netip.MustParseAddr
	server := func(peers ...config.Peer) *config.Config {
		return &config.Config{WireGuard: config.WireGuards{{Name: "home", Range: netip.MustParsePrefix("10.100.0.0/24"), Range6: config.WireGuardRange6, Peers: peers}}}
	}
	phone := config.Peer{Name: "phone", Address: a("10.100.0.2"), Reach: config.ReachAll, PublicKey: "P"}
	tab := config.Peer{Name: "tab", Address: a("10.100.0.3"), Reach: config.ReachNetworks, Networks: []string{"lan", "iot"}, PublicKey: "T"}
	prev := server(phone, tab)
	with := func(f func(p, t *config.Peer)) *config.Config {
		p, t := phone, tab
		t.Networks = slices.Clone(tab.Networks)
		f(&p, &t)
		return server(p, t)
	}
	phoneOut := []netip.Addr{a("10.100.0.2"), a("fd3c:9e4b:1a07::2")}
	for _, tc := range []struct {
		why  string
		next *config.Config
		want []netip.Addr
	}{
		{"nothing changes", server(phone, tab), nil},
		{"renamed", with(func(p, _ *config.Peer) { p.Name = "mobile" }), nil},
		{"wider", with(func(_, t *config.Peer) { t.Reach = config.ReachAll }), nil},
		{"one network more", with(func(_, t *config.Peer) { t.Networks = append(t.Networks, "guest") }), nil},
		{"narrower", with(func(p, _ *config.Peer) { p.Reach = config.ReachRouter }), phoneOut},
		{"all to networks", with(func(p, _ *config.Peer) { p.Reach, p.Networks = config.ReachNetworks, []string{"lan"} }), phoneOut},
		{"one network less", with(func(_, t *config.Peer) { t.Networks = []string{"iot"} }), []netip.Addr{a("10.100.0.3"), a("fd3c:9e4b:1a07::3")}},
		{"another address", with(func(p, _ *config.Peer) { p.Address = a("10.100.0.9") }), phoneOut},
		{"removed", server(tab), phoneOut},
		{"turned off", with(func(p, _ *config.Peer) { p.Off = true }), phoneOut},
		{"server off", &config.Config{}, append(slices.Clone(phoneOut), a("10.100.0.3"), a("fd3c:9e4b:1a07::3"))},
	} {
		if got := cutOff(prev, tc.next); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.why, got, tc.want)
		}
	}
	if cutOff(nil, prev) != nil || cutOff(&config.Config{}, prev) != nil {
		t.Error("a new server cuts nothing off")
	}
}
