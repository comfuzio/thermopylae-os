package config

import (
	"net/netip"
	"strings"
	"testing"
)

func TestSubnet64(t *testing.T) {
	for _, x := range []struct {
		delegated string
		n         int
		want      string
	}{
		{"2001:db8:100::/56", 0, "2001:db8:100::/64"},
		{"2001:db8:100::/56", 10, "2001:db8:100:a::/64"},
		{"2001:db8:100::/56", 255, "2001:db8:100:ff::/64"},
		{"2001:db8:100::/56", 256, ""}, // does not fit
		{"2001:db8:100:7700::/56", 1, "2001:db8:100:7701::/64"},
		{"2001:db8::/48", 0x1234, "2001:db8:0:1234::/64"},
		{"2001:db8:5::/64", 0, "2001:db8:5::/64"},
		{"2001:db8:5::/64", 1, ""},
		{"2001:db8:5:1::/60", 3, "2001:db8:5:3::/64"}, // the provider's bits are kept
		{"2001:db8::/65", 0, ""},
		{"192.0.2.0/24", 0, ""},
	} {
		got, ok := Subnet64(netip.MustParsePrefix(x.delegated), x.n)
		if (x.want == "") == ok || (ok && got.String() != x.want) {
			t.Errorf("%s subnet %d: got %v %v, want %q", x.delegated, x.n, got, ok, x.want)
		}
	}
}

// v6 is the example with IPv6 on both WANs and networks.
func v6(t *testing.T, change func(c *Config)) (*Config, error) {
	t.Helper()
	c := example(t)
	for i := range c.WANs {
		c.WANs[i].IPv6 = IPv6Auto
	}
	c.Networks[0].IPv6 = &NetIPv6{Subnet: 0}
	c.Networks[1].IPv6 = &NetIPv6{Subnet: 20}
	if change != nil {
		change(c)
	}
	parsed, err := Parse(c.JSON()) // through JSON, as the API sends it
	if err != nil {
		return nil, err
	}
	if again, err := Parse(parsed.JSON()); err != nil || string(again.JSON()) != string(parsed.JSON()) {
		t.Errorf("does not survive writing and reading: %v", err)
	}
	return parsed, nil
}

func TestIPv6Validation(t *testing.T) {
	if _, err := v6(t, nil); err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		change func(c *Config)
		want   string
	}{
		{func(c *Config) { c.Networks[1].IPv6.Subnet = 0 }, "same IPv6 subnet 0"},
		{func(c *Config) { c.Networks[1].IPv6.Subnet = 65536 }, "between 0 and 65535"},
		{func(c *Config) { c.Networks[1].IPv6.Subnet = -1 }, "between 0 and 65535"},
		{func(c *Config) { c.WANs[0].IPv6 = "on" }, "ipv6 must be auto"},
		{func(c *Config) { c.VPNs[0].Address6 = netip.MustParseAddr("fe80::2") }, "not an IPv6 address"},
		{func(c *Config) { c.VPNs[0].Address6 = netip.MustParseAddr("::ffff:10.64.0.2") }, "not an IPv6 address"},
	} {
		if _, err := v6(t, x.change); err == nil || !strings.Contains(err.Error(), x.want) {
			t.Errorf("got %v, want %q", err, x.want)
		}
	}
}

func TestStaticIPv6(t *testing.T) {
	set := func(address, gateway, prefix string) func(c *Config) {
		return func(c *Config) {
			w := &c.WANs[0]
			w.IPv6, w.Addressing = IPv6Static, "static"
			w.Address, w.Gateway = netip.MustParsePrefix("198.51.100.2/24"), netip.MustParseAddr("198.51.100.1")
			if address != "" {
				w.Address6 = netip.MustParsePrefix(address)
			}
			if gateway != "" {
				w.Gateway6 = netip.MustParseAddr(gateway)
			}
			if prefix != "" {
				w.Prefix6 = netip.MustParsePrefix(prefix)
			}
		}
	}
	for _, x := range [][4]string{ // address6, gateway6, prefix6, and the complaint
		{"", "fe80::1", "2001:db8:1::/64", ""},
		{"fe80::2/64", "fe80::1", "2001:db8:1::/64", ""},
		{"2001:db8:1::2/128", "fe80::1", "", ""},
		{"2001:db8:9::2/64", "2001:db8:9::1", "2001:db8:1::/56", ""},
		{"", "", "2001:db8:1::/64", "needs gateway6"},
		{"", "192.0.2.1", "2001:db8:1::/64", "needs gateway6"},
		{"", "2001:db8:9::1", "2001:db8:1::/64", "must begin with fe80"},
		{"2001:db8:9::1/64", "2001:db8:9::1", "", "are the same"},
		{"fe80::2/64", "fe80::1", "", "needs prefix6"},
		{"", "fe80::1", "", "needs prefix6"},
		{"", "fe80::1", "2001:db8:1::/65", "must be an IPv6 subnet of /32 to /64"},
		{"", "fe80::1", "2001:db8:1::2/64", "use 2001:db8:1::/64"},
		{"", "fe80::1", "10.0.0.0/8", "must be an IPv6 subnet"},
	} {
		_, err := v6(t, set(x[0], x[1], x[2]))
		if (x[3] == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), x[3]) {
			t.Errorf("%q: %v", x, err)
		}
	}
	if _, err := v6(t, func(c *Config) { c.WANs[0].Prefix6 = netip.MustParsePrefix("2001:db8:1::/64") }); err == nil || !strings.Contains(err.Error(), "need \"ipv6\": \"static\"") {
		t.Error(err)
	}
}

func TestNoIPv6(t *testing.T) {
	sweden := VPN{Name: "sweden", Path: 11, Endpoint: "se1.vpn.example:51820", Address: netip.MustParseAddr("10.70.1.2"),
		PrivateKey: "YNXtAzepDqRv9H52osJVDQnznT5AM11eCC3ESpwSt04=", PublicKey: "Z1XXLsKYkYxuiYjJIkRvtIKFepCYHTgON+GwPq7SOV4="}
	with6 := sweden
	with6.Address6 = netip.MustParseAddr("fc00:bbbb::2")
	for _, x := range []struct {
		name     string
		change   func(c *Config)
		lan, iot string // expected reasons, empty: it has IPv6
	}{
		{"the example", nil, "some of its devices use the VPN", ""}, // rule 1: 10.0.10.60 through hidden_net
		{"no rules", func(c *Config) { c.Rules = nil }, "", ""},
		{"IPv6 off", func(c *Config) { c.Rules = nil; c.Networks[1].IPv6 = nil }, "", "IPv6 is off"},
		{"no WAN with IPv6", func(c *Config) { c.Rules = nil; c.WANs[0].IPv6, c.WANs[1].IPv6 = "", "" }, "no internet connection", "no internet connection"},
		{"a whole network through a VPN without IPv6", func(c *Config) {
			c.Rules = nil
			c.AddVPN(sweden, "iot")
		}, "", "uses the VPN sweden, which has no IPv6"},
		{"the same with IPv6 in the tunnel", func(c *Config) {
			c.Rules = nil
			c.AddVPN(with6, "iot")
		}, "", ""},
		{"a group with a VPN without IPv6", func(c *Config) {
			c.Rules = []TrafficRule{{Via: "hidden_net"}}
		}, "uses the VPN hidden_net", "uses the VPN hidden_net"},
		{"only some traffic through the VPN: its IPv6 is rejected there, not leaked", func(c *Config) {
			c.Rules = []TrafficRule{{Network: "iot", Protocol: "tcp", Ports: []string{"443"}, Via: "mullvad"}}
		}, "", ""},
		{"a device of the other network", func(c *Config) {
			c.Rules = []TrafficRule{{Source: netip.MustParsePrefix("10.0.20.7/32"), Via: "mullvad"}}
		}, "", "some of its devices use the VPN mullvad"},
		{"a source rule through a WAN is no VPN", func(c *Config) {
			c.Rules = []TrafficRule{{Source: netip.MustParsePrefix("10.0.20.7/32"), Via: "wan2"}}
		}, "", ""},
	} {
		c, err := v6(t, x.change)
		if err != nil {
			t.Errorf("%s: %v", x.name, err)
			continue
		}
		for i, want := range []string{x.lan, x.iot} {
			got := c.NoIPv6(&c.Networks[i])
			if (want == "") != (got == "") || !strings.Contains(got, want) {
				t.Errorf("%s, network %s: got %q, want %q", x.name, c.Networks[i].Name, got, want)
			}
		}
	}
}

func TestImportIPv6(t *testing.T) {
	v, notes, err := ImportWireGuard("sweden", providerFile)
	if err != nil || v.Address6.String() != "fc00:bbbb::2" {
		t.Errorf("%v %v %v", v.Address6, notes, err)
	}
	only4 := strings.Replace(providerFile, "0.0.0.0/0, ::/0", "0.0.0.0/0", 1)
	v, notes, err = ImportWireGuard("sweden", only4)
	if err != nil || v.Address6.IsValid() || !strings.Contains(strings.Join(notes, "\n"), "does not carry all IPv6") {
		t.Errorf("a tunnel without ::/0 carries no IPv6: %v %v %v", v.Address6, notes, err)
	}
}
