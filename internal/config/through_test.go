package config

import (
	"net/netip"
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
		{`10.99.0.0/16`, `10.0.0.0/8`, "network lan (10.0.10.0/24) and the service of WAN voice (10.0.0.0/8) overlap"},
		{`10.99.0.0/16`, `0.0.0.0/0`, "not an IPv4 range"},
		{`"password": "secret"}`, `"password": "secret", "only": ["10.98.0.0/16"]}`, "at least one WAN for the internet"},
		{`"addressing": "dhcp"`, `"addressing": "dhcp", "pbit": 8`, "between 0 and 7"},
		{`"vlan": 837, "addressing": "dhcp"`, `"addressing": "dhcp", "pbit": 5`, "needs a VLAN"},
		{`"vlan": 836`, `"vlan": 836, "pbit": -1`, "between 0 and 7"},
		{`"password": "secret"`, `"password": "secret", "domains": ["ims.example.gr"]`, "only for a service"},
		{`"password": "secret"`, `"password": "secret", "dhcp": {}`, "only for DHCP"},
		{`"only": [`, `"domains": ["example"], "only": [`, "not a domain"},
		{`"only": [`, `"domains": ["a.example", "a.example"], "only": [`, "there twice"},
		{`"only": [`, `"dns": ["10.99.7.53"], "only": [`, "need the domains"},
		{`"only": [`, `"domains": ["a.example"], "dns": ["127.0.0.1"], "only": [`, "not a usable"},
		{`"only": [`, `"dhcp": {"client_id": "a\nscript /tmp/x"}, "only": [`, "plain text"},
		{`"only": [`, `"dhcp": {"client_id": "hidden"}, "only": [`, "client ID is hidden"},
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

// What a router stored before there were several VLANs on a port must keep its meaning.
func TestOldWANStaysTheSame(t *testing.T) {
	const old = `{"version": 1, "ports": [{"name": "wan1", "mac": "02:00:00:00:00:01", "role": "wan"}, {"name": "lan1", "mac": "02:00:00:00:00:02", "role": "lan", "network": "lan"}],
	 "networks": [{"name": "lan", "vlan": 10, "address": "10.0.10.1/24", "management": true}],
	 "wans": [{"port": "wan1", "path": 1, "addressing": "pppoe", "username": "me", "password": "secret", "vlan": 835, "tier": 1, "weight": 1, "check": ["9.9.9.9"], "ipv6": "auto"}]}`
	c, err := Parse([]byte(old))
	if err != nil {
		t.Fatal(err)
	}
	w := c.WANs[0]
	if w.ID() != "wan1" || w.Service() || w.Base() != "isp.1" || w.Dev() != "ppp.1" || w.Password != "secret" || w.IPv6 != "auto" {
		t.Errorf("%+v", w)
	}
	for _, field := range []string{"name\": \"\"", "pbit", "dhcp", "domains", "through", "only"} {
		if strings.Contains(string(c.JSON()), field) {
			t.Errorf("%s appeared by itself", field)
		}
	}
}

func TestClientIDIsASecret(t *testing.T) {
	with := strings.Replace(triple, `"only": [`, `"dhcp": {"client_id": "me|secret", "vendor_class": "box"}, "only": [`, 1)
	c, err := Parse([]byte(with))
	if err != nil {
		t.Fatal(err)
	}
	shown := c.WithoutSecrets().JSON()
	if strings.Contains(string(shown), "me|secret") || c.WAN("voice").DHCP.ClientID != "me|secret" {
		t.Error("the client ID is shown, or lost")
	}
	if back, err := ParseWith(shown, c); err != nil || back.WAN("voice").DHCP.ClientID != "me|secret" || back.WANs[0].Password != "secret" {
		t.Error("the secrets did not come back", err)
	}
}

// A provider may name the addresses of its service, not take over the internet.
func TestUsable(t *testing.T) {
	c, _ := Parse([]byte(triple))
	for p, want := range map[string]bool{"10.99.0.0/16": true, "0.0.0.0/1": false, "128.0.0.0/7": false, "10.0.10.0/24": false, "10.0.0.0/8": false, "127.0.0.0/8": false, "239.0.0.0/8": false} {
		if c.Usable(netip.MustParsePrefix(p)) != want {
			t.Error(p)
		}
	}
}

func TestTVForYourNetworks(t *testing.T) {
	tv := strings.Replace(triple, `"only": ["10.99.0.0/16"]}`, `"only": ["10.99.0.0/16"]},
  {"port": "wan1", "name": "iptv", "path": 3, "vlan": 838, "addressing": "dhcp", "only": ["10.36.0.0/16"], "tv": ["lan"]}`, 1)
	c, err := Parse([]byte(tv))
	if err != nil {
		t.Fatal(err)
	}
	if w := c.TVWAN(); w == nil || w.ID() != "iptv" {
		t.Errorf("TV comes from iptv: %+v", w)
	}
	for _, x := range []struct{ old, new, want string }{
		{`"tv": ["lan"]`, `"tv": ["guest"]`, `there is no network "guest"`},
		{`"tv": ["lan"]`, `"tv": ["lan", "lan"]`, "lan is there twice"},
		{`"tv": ["lan"]`, `"tv": ["tv"]`, `there is no network "tv"`},
		{`"password": "secret"`, `"password": "secret", "tv": ["lan"]`, "from one connection only"},
	} {
		_, err := Parse([]byte(strings.Replace(tv, x.old, x.new, 1)))
		if err == nil || !strings.Contains(err.Error(), x.want) {
			t.Errorf("%s: got %v, want %q", x.new, err, x.want)
		}
	}
}
