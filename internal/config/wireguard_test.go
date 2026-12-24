package config

import (
	"encoding/json"
	"net/netip"
	"strings"
	"testing"
)

const wgBase = `{"version":1,"ports":[{"name":"wan1","mac":"02:00:00:00:00:01","role":"wan"},{"name":"lan1","mac":"02:00:00:00:00:02","role":"trunk","network":"lan","tagged":["iot"]}],
	"networks":[{"name":"lan","vlan":10,"address":"10.0.10.1/24","management":true},{"name":"iot","vlan":20,"address":"10.0.20.1/24"}],
	"wans":[{"port":"wan1","path":1,"addressing":"dhcp"}]EXTRA}`

func wgParse(extra string) (*Config, error) {
	return Parse([]byte(strings.Replace(wgBase, "EXTRA", extra, 1)))
}

func TestWireGuardDefaultsAndKeys(t *testing.T) {
	c, err := wgParse(`,"wireguard":{"peers":[{"name":"phone","reach":"all"},{"name":"laptop","reach":"networks","networks":["lan"]},{"name":"tablet","address":"10.100.0.9","reach":"router"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	w := c.WireGuard[0]
	if w.Port != 51820 || w.Range.String() != "10.100.0.0/24" || w.Range6 != WireGuardRange6 || !wgKey(w.PrivateKey) {
		t.Errorf("%+v", w)
	}
	if w.Peers[0].Address.String() != "10.100.0.2" || w.Peers[1].Address.String() != "10.100.0.3" || w.Peers[2].Address.String() != "10.100.0.9" {
		t.Errorf("addresses: %+v", w.Peers)
	}
	for _, p := range w.Peers {
		if PublicKey(p.PrivateKey) != p.PublicKey || p.PublicKey == "" {
			t.Errorf("keys of %s", p.Name)
		}
	}
	if a := w.Address6(w.Peers[2].Address); a.String() != "fd3c:9e4b:1a07::9" {
		t.Error(a)
	}
	// Stored as parsed: the keys stay.
	again, err := Parse(c.JSON())
	if err != nil || again.WireGuard[0].PrivateKey != w.PrivateKey || again.WireGuard[0].Peers[0].PrivateKey != w.Peers[0].PrivateKey {
		t.Fatal("keys changed", err)
	}

	// Shown without secrets; sent back, the keys come from the running one.
	shown := c.WithoutSecrets()
	b, _ := json.Marshal(shown)
	if strings.Contains(string(b), w.PrivateKey) || strings.Contains(string(b), w.Peers[0].PrivateKey) || c.WireGuard[0].PrivateKey == Hidden {
		t.Fatal("a secret is shown, or the original was changed")
	}
	back, err := ParseWith(b, c)
	if err != nil || back.WireGuard[0].PrivateKey != w.PrivateKey || back.WireGuard[0].Peers[1].PrivateKey != w.Peers[1].PrivateKey {
		t.Fatal("hidden keys were not restored", err)
	}
	if _, err := Parse(b); err == nil || !strings.Contains(err.Error(), "not a WireGuard key") {
		t.Error("hidden keys without an earlier configuration:", err)
	}

	// The range is a free one, and stays once stored.
	c, err = wgParse(`,"wireguard":{}`)
	if err != nil || c.WireGuard[0].Range.String() != "10.100.0.0/24" {
		t.Fatal(err, c.WireGuard[0].Range)
	}
	c.Networks[0].Address = netip.MustParsePrefix("10.100.0.1/16")
	if _, err := Parse(c.JSON()); err == nil || !strings.Contains(err.Error(), "change the address of network lan") && !strings.Contains(err.Error(), "change the range of WireGuard server home") {
		t.Error("a network moved onto the range:", err)
	}
	c.WireGuard[0].Range = netip.Prefix{}
	if again, err := Parse(c.JSON()); err != nil || again.WireGuard[0].Range.String() != "10.101.0.0/24" {
		t.Error("not a free range:", err)
	}

	// NetBird has 51820 already.
	c, err = wgParse(`,"packages":[{"name":"netbird","version":"1"}],"wireguard":{}`)
	if err != nil || c.WireGuard[0].Port != 51821 {
		t.Error(err, c)
	}
}

func TestWireGuardOwnKey(t *testing.T) {
	_, pub := NewKeys()
	c, err := wgParse(`,"wireguard":{"host":"home.example.eu","peers":[{"name":"pc","reach":"router","public_key":"` + pub + `"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if p := c.WireGuard[0].Peers[0]; p.PrivateKey != "" || p.PublicKey != pub {
		t.Errorf("%+v", p)
	}
	f, _ := c.PeerFile("home", "pc", "home.example.eu")
	if strings.Contains(f, "\nPrivateKey") || !strings.Contains(f, "# PrivateKey") || strings.Contains(f, "DNS =") {
		t.Error(f)
	}
}

func TestWireGuardRules(t *testing.T) {
	k1, p1 := NewKeys()
	for _, x := range []struct{ extra, problem string }{
		{`,"wireguard":{"range":"10.0.10.0/24"}`, "network lan (10.0.10.0/24) and WireGuard server home (10.0.10.0/24) overlap: change the "},
		{`,"wireguard":{"range":"10.0.0.0/16"}`, "overlap"},
		{`,"wireguard":{"range":"100.64.5.0/24"}`, "must be private"},
		{`,"wireguard":{"range":"10.9.0.0/8"}`, "must be private"},
		{`,"wireguard":{"range":"10.9.0.1/24"}`, "must be private"},
		{`,"wireguard":{"range":"10.9.0.0/30"}`, "must be private"},
		{`,"wireguard":{"range":"fd00::/64"}`, "must be private"},
		{`,"wireguard":{"range6":"2001:db8::/64"}`, "private /64"},
		{`,"wireguard":{"range6":"fd7a:115c:a1e0:1::/64"}`, "overlaps Tailscale"},
		{`,"packages":[{"name":"netbird","version":"1"}],"netbird":{"range":"10.100.0.0/16"},"wireguard":{}`, ""}, // a free range is taken
		{`,"packages":[{"name":"netbird","version":"1"}],"netbird":{"range":"10.100.0.0/16"},"wireguard":{"range":"10.100.5.0/24"}`, "NetBird (10.100.0.0/16) and WireGuard server home"},
		{`,"packages":[{"name":"netbird","version":"1"}],"wireguard":{"port":51820}`, "NetBird uses port 51820"},
		{`,"wireguard":{"port":53}`, "port 53"},
		{`,"forwards":[{"wan":"wan1","protocol":"udp","port":51820,"to":"10.0.10.5","to_port":51820}],"wireguard":{}`, "port forward 1 uses its port"},
		{`,"wireguard":{"host":"Not a name"}`, "must be a name"},
		{`,"wireguard":{"host":"192.168.1.5"}`, ""}, // behind another router, which forwards the port
		{`,"wireguard":{"host":"2001:db8::1"}`, ""},
		{`,"wireguard":{"peers":[{"name":"a","reach":"all"},{"name":"a","reach":"all"}]}`, "used twice"},
		{`,"wireguard":{"peers":[{"name":"A b","reach":"all"}]}`, "not valid"},
		{`,"wireguard":{"peers":[{"name":"a","reach":"some"}]}`, "reach must be"},
		{`,"wireguard":{"peers":[{"name":"a","reach":"networks"}]}`, "at least one network"},
		{`,"wireguard":{"peers":[{"name":"a","reach":"networks","networks":["nope"]}]}`, "does not exist"},
		{`,"wireguard":{"peers":[{"name":"a","reach":"all","networks":["lan"]}]}`, "only for reach networks"},
		{`,"wireguard":{"peers":[{"name":"a","reach":"all","address":"10.100.0.1"}]}`, "not free"},
		{`,"wireguard":{"peers":[{"name":"a","reach":"all","address":"10.100.0.255"}]}`, "not free"},
		{`,"wireguard":{"peers":[{"name":"a","reach":"all","address":"10.255.1.5"}]}`, "not free"},
		{`,"wireguard":{"peers":[{"name":"a","reach":"all","address":"10.100.0.5"},{"name":"b","reach":"all","address":"10.100.0.5"}]}`, "not free"},
		{`,"wireguard":{"peers":[{"name":"a","reach":"all","public_key":"` + p1 + `"},{"name":"b","reach":"all","public_key":"` + p1 + `"}]}`, "another device has it"},
		{`,"wireguard":{"peers":[{"name":"a","reach":"all","private_key":"` + k1 + `","public_key":"` + PublicKey(newPrivate()) + `"}]}`, "does not belong"},
		{`,"wireguard":{"peers":[{"name":"a","reach":"all","private_key":"` + k1 + `"}]}`, ""},
		{`,"wireguard":{"peers":[{"name":"a","reach":"all","public_key":"nope"}]}`, "not a WireGuard key"},
	} {
		_, err := wgParse(x.extra)
		if (err == nil) != (x.problem == "") || (err != nil && !strings.Contains(err.Error(), x.problem)) {
			t.Errorf("%s: got %v, want %q", x.extra, err, x.problem)
		}
	}
}

func newPrivate() string { k, _ := NewKeys(); return k }

func TestPeerFile(t *testing.T) {
	c, err := wgParse(`,"wireguard":{"port":51999,"peers":[{"name":"phone","reach":"all"},{"name":"laptop","reach":"networks","networks":["iot"]},{"name":"tab","reach":"router"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	f, err := c.PeerFile("home", "phone", "home.example.eu")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"PrivateKey = " + c.WireGuard[0].Peers[0].PrivateKey, "Address = 10.100.0.2/32, fd3c:9e4b:1a07::2/128", "DNS = 10.100.0.1",
		"PublicKey = " + PublicKey(c.WireGuard[0].PrivateKey), "AllowedIPs = 0.0.0.0/0, ::/0", "Endpoint = home.example.eu:51999",
	} {
		if !strings.Contains(f, want+"\n") {
			t.Errorf("missing %q in\n%s", want, f)
		}
	}
	f, _ = c.PeerFile("home", "laptop", "2001:db8::1")
	if !strings.Contains(f, "AllowedIPs = 10.100.0.1/32, fd3c:9e4b:1a07::1/128, 10.0.20.0/24\n") || !strings.Contains(f, "Endpoint = [2001:db8::1]:51999\n") {
		t.Error(f)
	}
	f, _ = c.PeerFile("home", "tab", "192.0.2.1")
	if !strings.Contains(f, "AllowedIPs = 10.100.0.1/32, fd3c:9e4b:1a07::1/128\n") || strings.Contains(f, "DNS") {
		t.Error(f)
	}
	if _, err := c.PeerFile("home", "nope", "x"); err == nil {
		t.Error("a file for a device that does not exist")
	}
}

func TestWireGuardServers(t *testing.T) {
	c, err := wgParse(`,"packages":[{"name":"netbird","version":"1"}],"wireguard":[{"name":"family"},{"name":"work","port":51821,"range":"10.100.1.0/24","quiet":true},{"name":"old","off":true}]`)
	if err != nil {
		t.Fatal(err)
	}
	f, w, o := c.WireGuard[0], c.WireGuard[1], c.WireGuard[2]
	if f.Port != 51822 || w.Port != 51821 || o.Port != 51823 { // 51820 is NetBird's
		t.Error("ports:", f.Port, w.Port, o.Port)
	}
	if f.Range.String() != "10.100.0.0/24" || w.Range.String() != "10.100.1.0/24" || o.Range.String() != "10.100.2.0/24" {
		t.Error("ranges:", f.Range, w.Range, o.Range)
	}
	if f.Range6 != WireGuardRange6 || w.Range6.String() != "fd3c:9e4b:1a07:1::/64" || o.Range6.String() != "fd3c:9e4b:1a07:2::/64" {
		t.Error("IPv6 ranges:", f.Range6, w.Range6, o.Range6)
	}
	if f.PrivateKey == w.PrivateKey || !wgKey(f.PrivateKey) || !wgKey(w.PrivateKey) {
		t.Error("each server needs a key of its own")
	}
	if on := c.Servers(); len(on) != 2 || on[0].Dev() != "wgs-family" || on[1].Dev() != "wgs-work" {
		t.Error("servers that are on:", on)
	}

	// Hidden keys come back to the right server: also after another name, another
	// order, and when one is gone.
	b, _ := json.Marshal(c.WithoutSecrets())
	if strings.Contains(string(b), f.PrivateKey) || strings.Contains(string(b), w.PrivateKey) {
		t.Fatal("a key is shown")
	}
	next := *c.WithoutSecrets()
	next.WireGuard = WireGuards{next.WireGuard[1], next.WireGuard[0]}
	next.WireGuard[1].Name = "home"
	b, _ = json.Marshal(next)
	back, err := ParseWith(b, c)
	if err != nil || back.WireGuard[0].PrivateKey != w.PrivateKey || back.WireGuard[1].PrivateKey != f.PrivateKey {
		t.Error("keys went to the wrong server:", err)
	}
	// Two servers with devices that swap their names keep their keys.
	c, err = wgParse(`,"wireguard":[{"name":"a","peers":[{"name":"x","reach":"all"}]},{"name":"b","peers":[{"name":"x","reach":"all"}]}]`)
	if err != nil {
		t.Fatal(err)
	}
	next = *c.WithoutSecrets()
	next.WireGuard[0].Name, next.WireGuard[1].Name = "b", "a"
	b, _ = json.Marshal(next)
	if back, err = ParseWith(b, c); err != nil || back.WireGuard[0].PrivateKey != c.WireGuard[0].PrivateKey {
		t.Error("swapped names swapped the keys:", err)
	}

	for _, x := range []struct{ servers, problem string }{
		{`[{"name":"a"},{"name":"a"}]`, "used twice"},
		{`[{"name":"a","port":4000},{"name":"b","port":4000}]`, "server a uses port 4000, too"},
		{`[{"name":"a","off":true,"port":4000},{"name":"b","port":4000}]`, "server a uses port 4000, too"},
		{`[{"name":"a","range":"10.9.0.0/24"},{"name":"b","range":"10.9.0.0/24"}]`, "WireGuard server a (10.9.0.0/24) and WireGuard server b (10.9.0.0/24) overlap"},
		{`[{"name":"a","range6":"fd00:1::/64"},{"name":"b","range6":"fd00:1::/64"}]`, "is that of server a, too"},
		{`[{"name":"a","wans":["wan1"]}]`, ""},
		{`[{"name":"a","wans":["wan9"]}]`, `WAN "wan9" does not exist`},
		{`[{"name":"a","wans":["wan1","wan1"]}]`, "is there twice"},
		{`[{}]`, "WireGuard server 1: the name must"},
		{`[{"name":"twelve-chars"}]`, "WireGuard server 1: the name must"},
		{`[{"name":"-a"}]`, "WireGuard server 1: the name must"},
		{`[{"name":"a/../b"}]`, "WireGuard server 1: the name must"},
		{`[{"name":"eleven-char"}]`, ""},
		{`[{"name":"a","peers":[{"name":"x","reach":"all"}]},{"name":"b","peers":[{"name":"x","reach":"all"}]}]`, ""},
		{`[{"name":"a","nmae":"b"}]`, `unknown field "wireguard[0].nmae"`},
		{`{"nmae":"b"}`, `unknown field "wireguard.nmae"`},
		{`"yes"`, "cannot unmarshal string"},
		{`[]`, ""},
		{"[" + strings.TrimSuffix(strings.Repeat(`{"name":"x"},`, 17), ",") + "]", "at most 16"},
	} {
		if _, err := wgParse(`,"wireguard":` + x.servers); (err == nil) != (x.problem == "") || err != nil && !strings.Contains(err.Error(), x.problem) {
			t.Errorf("%s: got %v, want %q", x.servers, err, x.problem)
		}
	}
}

// A router that comes from version 0.1 keeps its server: name, port, range and keys.
func TestWireGuardOfEarlierVersions(t *testing.T) {
	k, _ := NewKeys()
	old := `{"port":51999,"range":"10.100.0.0/24","range6":"fd3c:9e4b:1a07::/64","private_key":"` + k + `","peers":[{"name":"phone","reach":"all"}]}`
	c, err := wgParse(`,"wireguard":` + old)
	if err != nil || len(c.WireGuard) != 1 {
		t.Fatal(err)
	}
	if w := c.WireGuard[0]; w.Name != "home" || w.Port != 51999 || w.PrivateKey != k || w.Peers[0].Name != "phone" {
		t.Errorf("%+v", w)
	}
	if !strings.Contains(string(c.JSON()), `"wireguard": [`) && !strings.Contains(string(c.JSON()), `"wireguard":[`) {
		t.Error("it is not stored as a list")
	}
}
