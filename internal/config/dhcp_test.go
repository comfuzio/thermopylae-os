package config

import (
	"net/netip"
	"strings"
	"testing"
)

func TestFixed(t *testing.T) {
	set := func(c *Config, f ...Fixed) { c.Network("lan").DHCP.Fixed = f }
	at := netip.MustParseAddr
	a, b := "02:00:00:00:00:0a", "02:00:00:00:00:0b"
	c := full(t)
	n := c.Network("lan")
	first := n.Address.Masked().Addr()
	free := n.DHCP.End.Next()
	port := ""
	for _, p := range c.Ports {
		if p.Carries("lan") {
			port = p.Name
		}
	}
	set(c, Fixed{a, free, strings.Repeat("ε", 64), port}, Fixed{b, n.DHCP.Start, "", port})
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if l := c.PortLocks(); len(l) != 2 || l[a][0] != port {
		t.Error(l)
	}
	for want, f := range map[string][]Fixed{
		"has two fixed addresses":     {{a, free, "", ""}, {a, n.DHCP.Start, "", ""}},
		"two devices have the fixed":  {{a, free, "", ""}, {b, free, "", ""}},
		"is the router's own":         {{a, n.Address.Addr(), "", ""}},
		"is not one for a device in":  {{a, first, "", ""}},
		"10.255.0.1 of":               {{a, at("10.255.0.1"), "", ""}},
		"is not the hardware address": {{"01:00:5e:00:00:01", free, "", ""}},
		`"ff:ff:ff:ff:ff:ff" is not`:  {{"ff:ff:ff:ff:ff:ff", free, "", ""}},
		`"02-00-00-00-00-0A" is not`:  {{"02-00-00-00-00-0A", free, "", ""}},
		"which does not carry":        {{a, free, "", "nowhere"}},
		"longer than 64":              {{a, free, strings.Repeat("x", 65), ""}},
	} {
		c := full(t)
		set(c, f...)
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}
