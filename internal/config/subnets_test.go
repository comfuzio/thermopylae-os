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
