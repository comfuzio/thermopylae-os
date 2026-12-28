package compile

import (
	"net/netip"
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

func TestJudge(t *testing.T) {
	a := netip.MustParseAddr
	net := func(name string, vlan int, p string, manage bool) config.Network {
		return config.Network{Name: name, VLAN: vlan, Address: netip.MustParsePrefix(p), Management: manage}
	}
	c := &config.Config{
		Networks: []config.Network{net("lan", 10, "10.0.10.1/24", true), net("iot", 20, "10.0.20.1/24", false)},
		Lists:    []config.List{{Name: "work", Entries: []string{"192.0.2.0/24"}}, {Name: "cf", Presets: []string{"cloudflare"}}},
		Forwards: []config.Forward{
			{WAN: "wan1", Protocol: "tcp", Port: 80, To: a("10.0.10.5"), ToPort: 8080},
			{WAN: "wan1", Protocol: "tcp", Port: 443, To: a("10.0.10.5"), ToPort: 8443, From: []string{"cf"}}},
		Firewall: []config.FirewallRule{
			{From: "iot", To: "internet", Protocol: "tcp", Ports: []string{"25", "6000-6100"}, Action: "drop"},
			{From: "iot", To: "internet", ToLists: []string{"work"}, Action: "drop"},
			{From: "lan", To: "iot", Protocol: "tcp", Action: "accept"},
			{From: "any", To: "lan", Action: "drop"}},
	}
	six := map[string][]netip.Prefix{"iot": {netip.MustParsePrefix("2001:db8:20::/64")}}
	j := NewJudge(c, six, func(string) []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("203.0.113.0/24")} }, nil)
	for _, x := range []struct {
		proto, from, to string
		port            int
		target          string
		want            bool
	}{
		{"tcp", "10.0.20.7", "8.8.8.8", 443, "", true},
		{"tcp", "10.0.20.7", "8.8.8.8", 25, "", false},
		{"udp", "10.0.20.7", "8.8.8.8", 25, "", true},
		{"tcp", "10.0.20.7", "8.8.8.8", 6050, "", false},
		{"tcp", "10.0.20.7", "8.8.8.8", 6101, "", true},
		{"icmp", "10.0.20.7", "192.0.2.9", 0, "", false},
		{"tcp", "10.0.10.7", "192.0.2.9", 443, "", true},
		{"tcp", "2001:db8:20::7", "2001:db8:ff::1", 25, "", false},
		{"tcp", "10.0.10.7", "10.0.20.7", 22, "", true},
		{"udp", "10.0.10.7", "10.0.20.7", 53, "", false},
		{"tcp", "10.0.20.7", "10.0.10.7", 445, "", false},
		// The router itself.
		{"tcp", "10.0.10.7", "10.0.10.1", 443, "", true},
		{"tcp", "10.0.20.7", "10.0.20.1", 443, "", false},
		{"tcp", "10.0.20.7", "10.0.10.1", 22, "", false},
		{"udp", "10.0.20.7", "10.0.20.1", 53, "", true},
		// Port forwards.
		{"tcp", "9.9.9.9", "198.51.100.2", 80, "10.0.10.5", true},
		{"tcp", "9.9.9.9", "198.51.100.2", 80, "10.0.10.6", false},
		{"tcp", "9.9.9.9", "198.51.100.2", 81, "10.0.10.5", false},
		{"tcp", "9.9.9.9", "198.51.100.2", 443, "10.0.10.5", false},
		{"tcp", "203.0.113.9", "198.51.100.2", 443, "10.0.10.5", true},
		{"tcp", "10.0.10.7", "198.51.100.2", 443, "10.0.10.5", true},
		{"tcp", "10.0.20.7", "198.51.100.2", 443, "10.0.10.5", false},
	} {
		if x.target == "" {
			x.target = x.to
		}
		if got := j.Allows(Conn{x.proto, a(x.from), a(x.to), x.port, a(x.target)}); got != x.want {
			t.Errorf("%+v: %v", x, got)
		}
	}
}

func TestEmergency(t *testing.T) {
	a := netip.MustParseAddr
	for _, k := range []Keep{
		{},
		{Dev: "br0.10", MAC: "02:00:00:00:00:09", Addresses: []netip.Addr{a("10.0.10.9"), a("2001:db8::9")}},
		{Dev: "br0.10", Addresses: []netip.Addr{a("10.0.10.9")}},
		{Dev: "wg-home", Port: 51821, Addresses: []netip.Addr{a("10.100.0.2"), a("fd3c::2")}},
	} {
		program(t, Emergency(k)+Emergency(k)+NoEmergency, "unshare", "-n", "nft", "-f", "-")
	}
}

func TestTunnel(t *testing.T) {
	c := load(t)
	c.Networks = append(c.Networks, config.Network{Name: "tunnel", Kind: config.KindContainers, Address: netip.MustParsePrefix("10.99.7.1/24")})
	c.Containers = append(c.Containers, config.Container{Name: "cloudflared", Network: "tunnel", Address: netip.MustParseAddr("10.99.7.2")})
	to := c.Network("lan").Address.Addr().Next()
	c.Tunnel = &config.Tunnel{Container: "cloudflared", To: []config.TunnelTarget{{Address: to, Port: 8123}}}
	c.Firewall = []config.FirewallRule{{From: "any", To: "any", Action: "accept"}}
	secret := to.Next()
	c.Forwards = []config.Forward{{WAN: "wan1", Protocol: "tcp", Port: 8080, To: secret, ToPort: 80}, {WAN: "wan1", Protocol: "tcp", Port: 8081, To: to, ToPort: 8123}}
	r := Ruleset(c)
	if drop, dnat := strings.Index(r, `iifname "ct-tunnel" oifname != @egress_ifs counter drop`), strings.Index(r, "ct status dnat accept"); dnat < drop {
		t.Error("a port forward leads around the tunnel's rules")
	}
	drop, rule := strings.Index(r, `iifname "ct-tunnel" oifname != @egress_ifs counter drop`), strings.Index(r, `comment "rule 1"`)
	if drop < 0 || rule < drop || !strings.Contains(r[:drop], `iifname "ct-tunnel" ip daddr `+to.String()+` tcp dport 8123 accept`) {
		t.Errorf("drop at %d, rule at %d", drop, rule)
	}
	j := NewJudge(c, nil, nil, nil)
	from := netip.MustParseAddr("10.99.7.2")
	for port, want := range map[int]bool{8123: true, 22: false} {
		if j.Allows(Conn{Protocol: "tcp", From: from, To: to, Target: to, Port: port}) != want {
			t.Errorf("port %d", port)
		}
	}
	if out := netip.MustParseAddr("198.51.100.7"); !j.Allows(Conn{Protocol: "tcp", From: from, To: out, Target: out, Port: 7844}) {
		t.Error("the way to Cloudflare")
	}
	if modem := netip.MustParseAddr("192.168.100.1"); j.Allows(Conn{Protocol: "tcp", From: from, To: modem, Target: modem, Port: 80}) {
		t.Error("the network in front of the router")
	}
	public := netip.MustParseAddr("198.51.100.2")
	if j.Allows(Conn{Protocol: "tcp", From: from, To: public, Target: secret, Port: 8080}) || !j.Allows(Conn{Protocol: "tcp", From: from, To: public, Target: to, Port: 8081}) {
		t.Error("a port forward by the public address")
	}
	router := c.Network("tunnel").Address.Addr()
	for port, want := range map[int]bool{53: true, 80: false} {
		if j.Allows(Conn{Protocol: "tcp", From: from, To: router, Target: router, Port: port}) != want {
			t.Errorf("the router's port %d", port)
		}
	}
}
