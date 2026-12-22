package netd

import (
	"net/netip"
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/config"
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
}

func TestPublicHost(t *testing.T) {
	c := &config.Config{WANs: []config.WAN{
		{Port: "voice", Addressing: "dhcp", Only: []netip.Prefix{netip.MustParsePrefix("10.200.0.0/16")}},
		{Port: "wan1", Addressing: "dhcp"},
	}, WireGuard: &config.WireGuard{Port: 51820}}
	d := &Daemon{leases: map[string]Lease{"voice": {Address: netip.MustParsePrefix("10.200.1.5/16")}}}
	if h, note := d.publicHost(c); h != "" || !strings.Contains(note, "no internet address") {
		t.Error(h, note)
	}
	d.leases["wan1"] = Lease{Address: netip.MustParsePrefix("192.168.1.20/24")}
	if h, note := d.publicHost(c); h != "192.168.1.20" || !strings.Contains(note, "Forward UDP port 51820") {
		t.Error(h, note)
	}
	d.leases["wan1"] = Lease{Address: netip.MustParsePrefix("203.0.113.9/24")}
	if h, note := d.publicHost(c); h != "203.0.113.9" || !strings.Contains(note, "dynamic DNS") {
		t.Error(h, note)
	}
	c.WireGuard.Host = "home.example.eu"
	if h, note := d.publicHost(c); h != "home.example.eu" || note != "" {
		t.Error(h, note)
	}
}
