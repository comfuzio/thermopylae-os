package config

import (
	"strings"
	"testing"
)

// A fibre line as many providers build it: internet, voice and TV, each in a
// VLAN of its own on one port.
const triple = `{"version": 1,
 "ports": [
  {"name": "wan1", "mac": "02:00:00:00:00:01", "role": "wan"},
  {"name": "lan1", "mac": "02:00:00:00:00:02", "role": "lan", "network": "lan"},
  {"name": "lan2", "mac": "02:00:00:00:00:03", "role": "lan", "network": "tv"},
  {"name": "trunk1", "mac": "02:00:00:00:00:04", "role": "trunk", "network": "lan", "tagged": ["tv"]}
 ],
 "networks": [{"name": "lan", "vlan": 10, "address": "10.0.10.1/24", "management": true}],
 "wans": [
  {"port": "wan1", "path": 1, "vlan": 835, "addressing": "pppoe", "username": "me", "password": "secret"},
  {"port": "wan1", "name": "voice", "path": 2, "vlan": 837, "addressing": "dhcp", "only": ["10.99.0.0/16"]}
 ],
 "through": [{"name": "tv", "port": "wan1", "vlan": 836}]
}`

func TestSeveralVLANsOnOnePort(t *testing.T) {
	c, err := Parse([]byte(triple))
	if err != nil {
		t.Fatal(err)
	}
	if g := c.AllGroups()[0]; len(g.Members) != 1 || g.Members[0].WAN != "wan1" {
		t.Errorf("only the internet belongs to the default group: %v", g)
	}
	if v := c.WAN("voice"); v == nil || len(v.Check) > 0 || v.Base() != "isp.2" {
		t.Errorf("voice: %+v", v)
	}
	if len(c.WANsOn("wan1")) != 2 || c.InsideVLAN("tv") != 836 || c.InsideVLAN("lan") != 10 {
		t.Error("ports and VLANs do not match")
	}
	for _, x := range []struct{ old, new, want string }{
		{`"vlan": 836`, `"vlan": 837`, "something else uses its VLAN 837"},
		{`"vlan": 837`, `"vlan": 835`, "something else uses its VLAN 835"},
		{`"vlan": 836`, `"vlan": 0`, "tv: "},
		{`"vlan": 10,`, `"vlan": 836,`, `set another one with "as"`},
		{`"name": "voice", `, ``, "needs a name of its own"},
		{`"name": "voice"`, `"name": "lan1"`, "needs a name of its own"},
		{`"name": "voice"`, `"name": "br0"`, "not valid"},
		{`"port": "wan1", "name": "voice"`, `"port": "lan1", "name": "voice"`, "not a port with the role wan"},
		{`"name": "tv", "port": "wan1"`, `"name": "tv", "port": "wan7"`, "not a port with the role wan"},
		{`"name": "tv", "port"`, `"name": "lan", "port"`, "already used"},
		{`"network": "tv"`, `"network": "radio"`, "does not exist"},
		{`10.99.0.0/16`, `10.0.0.0/8`, "overlaps your network lan"},
		{`10.99.0.0/16`, `0.0.0.0/0`, "not an IPv4 range"},
		{`"password": "secret"}`, `"password": "secret", "only": ["10.98.0.0/16"]}`, "at least one WAN for the internet"},
		{`"only": [`, `"ipv6": "auto", "only": [`, "IPv6 is only for internet"},
	} {
		changed := strings.Replace(triple, x.old, x.new, 1)
		if changed == triple {
			t.Fatalf("%q is not in the example", x.old)
		}
		if _, err := Parse([]byte(changed)); err == nil || !strings.Contains(err.Error(), x.want) {
			t.Errorf("%s -> %s: got %v, want %q", x.old, x.new, err, x.want)
		}
	}
	other := strings.Replace(strings.Replace(triple, `"vlan": 10,`, `"vlan": 836,`, 1), `"vlan": 836}`, `"vlan": 836, "as": 90}`, 1)
	if c, err := Parse([]byte(other)); err != nil || c.InsideVLAN("tv") != 90 || c.Through[0].Dev() != "thru.90" {
		t.Errorf("another number on your side: %v", err)
	}
}
