package config

import (
	"net/netip"
	"testing"
)

func TestSubnets(t *testing.T) {
	try := func(bad int, subnets ...string) {
		t.Helper()
		c := &Config{Networks: []Network{{Name: "lan", Address: netip.MustParsePrefix("10.0.10.1/24")}}, WANs: []WAN{{Port: "wan1"}, {Port: "wan2"}}}
		for i, s := range subnets {
			c.WANs[i%2].Subnets = append(c.WANs[i%2].Subnets, netip.MustParsePrefix(s))
		}
		if errs := c.validateSubnets(); len(errs) != bad {
			t.Errorf("%v: %v", subnets, errs)
		}
	}
	try(0)
	try(0, "203.0.113.40/29", "198.51.100.7/32", "192.0.2.0/31")
	try(1, "203.0.113.41/29")                    // not its first address
	try(1, "203.0.0.0/19")                       // too large
	try(1, "2001:db8::/64")                      // not IPv4
	try(1, "203.0.113.40/29", "203.0.113.44/32") // twice, also on another WAN
	try(1, "10.0.10.0/28")                       // a network of your own
	try(1, "203.0.0.0/20", "203.0.16.0/32")
	c := &Config{WANs: []WAN{{Port: "wan1", Only: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}, Subnets: []netip.Prefix{netip.MustParsePrefix("203.0.113.40/29")}}}}
	if len(c.validateSubnets()) != 1 {
		t.Error("a telephone connection has no subnets")
	}
}

func TestExtraAddresses(t *testing.T) {
	a := netip.MustParseAddr
	base := func() *Config {
		return &Config{Networks: []Network{{Name: "lan", Address: netip.MustParsePrefix("10.0.10.1/24")}}, WANs: []WAN{
			{Port: "wan1", Addressing: "static", Address: netip.MustParsePrefix("203.0.113.42/29"), Gateway: a("203.0.113.41"), Subnets: []netip.Prefix{netip.MustParsePrefix("203.0.113.40/29"), netip.MustParsePrefix("198.51.100.7/32")}},
			{Port: "wan2", Addressing: "dhcp", Subnets: []netip.Prefix{netip.MustParsePrefix("192.0.2.8/29")}},
		}}
	}
	for x, ok := range map[string]bool{"203.0.113.43": true, "198.51.100.7": true, "203.0.113.42": false, "203.0.113.41": false, "203.0.113.40": false, "203.0.113.47": false, "192.0.2.9": false, "203.0.113.48": false} {
		c := base()
		c.WANs[0].Outgoing = []Outgoing{{Address: a(x), From: []string{"lan", "10.0.10.5"}}}
		if errs := c.validateSubnets(); (len(errs) == 0) != ok {
			t.Errorf("%s: %v", x, errs)
		}
	}
	c := base() // sent on to the router: no address is lost
	c.WANs[0].Address, c.WANs[0].Gateway = netip.MustParsePrefix("203.0.113.40/32"), a("192.0.2.1")
	for _, x := range []string{"203.0.113.41", "203.0.113.47"} {
		if err := c.usable(&c.WANs[0], a(x)); err != nil {
			t.Error(err)
		}
	}
	for name, l := range map[string][]Outgoing{
		"nobody":      {{Address: a("203.0.113.43")}},
		"unknown":     {{Address: a("203.0.113.43"), From: []string{"iot"}}},
		"elsewhere":   {{Address: a("203.0.113.43"), From: []string{"10.0.20.5"}}},
		"the router":  {{Address: a("203.0.113.43"), From: []string{"10.0.10.1"}}},
		"a range":     {{Address: a("203.0.113.43"), From: []string{"10.0.10.0/24"}}},
		"twice":       {{Address: a("203.0.113.43"), From: []string{"lan"}}, {Address: a("203.0.113.44"), From: []string{"lan"}}},
		"same twice":  {{Address: a("203.0.113.43"), From: []string{"lan"}}, {Address: a("203.0.113.43"), From: []string{"10.0.10.5"}}},
		"no address ": {{From: []string{"lan"}}},
	} {
		c := base()
		c.WANs[0].Outgoing = l
		if len(c.validateSubnets()) == 0 {
			t.Errorf("%s must be refused", name)
		}
	}
	c = base()
	c.WANs[0].Outgoing = []Outgoing{{Address: a("203.0.113.44"), From: []string{"lan"}}}
	c.Forwards = []Forward{{WAN: "wan1", Address: a("203.0.113.43")}, {WAN: "wan1", Address: a("203.0.113.44")}, {WAN: "wan1"}, {WAN: "wan2", Address: a("192.0.2.9")}}
	if x := c.Extra(&c.WANs[0]); len(x) != 2 || x[0] != a("203.0.113.43") || x[1] != a("203.0.113.44") {
		t.Error(x)
	}
}
