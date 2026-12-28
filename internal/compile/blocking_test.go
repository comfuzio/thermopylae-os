package compile

import (
	"net/netip"
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

func blocking(t *testing.T) *config.Config {
	t.Helper()
	c := load(t)
	c.Rules = append(c.Rules, config.TrafficRule{Network: "iot", Via: "mullvad"}) // its DNS goes through the VPN
	c.DNS.Blocking = &config.Blocking{
		Lists:    []config.BlockList{{Name: "ads", Preset: "hagezi_light"}, {Name: "mine", URL: "https://example.com/list.txt"}, {Name: "spare", Preset: "stevenblack"}},
		Allow:    []string{"good.example"},
		Block:    []string{"bad.example"},
		Networks: []config.BlockingNetwork{{Network: "lan", Lists: []string{"ads", "mine"}, Force: true, Bypass: true}, {Network: "iot", Lists: []string{"mine"}, Force: true}},
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestBlockingZones(t *testing.T) {
	c := blocking(t)
	var names []string
	for _, z := range Zones(c) {
		names = append(names, z.Name+":"+strings.Join(z.Tags, ","))
	}
	// Allowed names come first; a list nobody uses is not there.
	if got, want := strings.Join(names, " "), "allow:n_lan,n_iot own:n_lan,n_iot bypass:n_lan list_ads:n_lan list_mine:n_lan,n_iot"; got != want {
		t.Errorf("zones %s, want %s", got, want)
	}
	if got := strings.Join(Paused(c), " "); got != "own list_ads list_mine" {
		t.Errorf("paused %s", got)
	}
	u := unbound(c)
	for _, want := range []string{
		`module-config: "respip validator iterator"`, `define-tag: "n_lan n_iot"`,
		`access-control-tag: 10.0.10.0/24 "n_lan"`, `access-control-tag: 10.0.20.0/24 "n_iot"`,
		"rpz:\n  name: \"allow.rpz.thermopylae\"\n  zonefile: \"/run/thermopylae/services/block/allow.zone\"\n  tags: \"n_lan n_iot\"\nrpz:",
		"name: \"list_mine.rpz.thermopylae\"\n  zonefile: \"/run/thermopylae/services/block/list_mine.zone\"\n  tags: \"n_lan n_iot\"\n  rpz-signal-nxdomain-ra: yes",
		`dnstap-socket-path: "/run/thermopylae/dnstap.sock"`, "dnstap-log-client-response-messages: yes",
	} {
		if !strings.Contains(u, want) {
			t.Errorf("unbound.conf lacks %q:\n%s", want, u)
		}
	}
	if strings.Index(u, "rpz:") < strings.Index(u, "access-control-tag") || strings.Index(u, "remote-control:") < strings.Index(u, "dnstap:") {
		t.Error("clauses in the wrong order")
	}
	c.DNS.Blocking = nil
	if u := unbound(c); strings.Contains(u, "rpz") || strings.Contains(u, "dnstap") || strings.Contains(u, "module-config") {
		t.Error("without blocking, nothing of it")
	}
}

func TestBlockingRules(t *testing.T) {
	c := blocking(t)
	r := Ruleset(c)
	for _, want := range []string{
		`ct state new iifname { "br0.10", "br0.20" } meta l4proto { tcp, udp } th dport 53 fib daddr type != local jump choose_dns_path`,
		`ct state new iifname { "br0.10", "br0.20" } meta l4proto { tcp, udp } th dport 53 fib daddr type != local meta mark set ct mark & 0x000000ff accept`,
		`iifname { "br0.10", "br0.20" } meta nfproto ipv4 meta l4proto { tcp, udp } th dport 53 fib daddr type != local meta mark != 0 dnat ip to meta mark map {`,
		`iifname { "br0.10", "br0.20" } meta nfproto ipv4 meta l4proto { tcp, udp } th dport 53 fib daddr type != local dnat ip to iifname map { "br0.10" : 10.0.10.1, "br0.20" : 10.0.20.1 }`,
		`iifname { "br0.10", "br0.20" } tcp dport { 53, 853 } reject with tcp reset`,
		`iifname { "br0.10" } ip daddr @bypass4 tcp dport { 443, 853 } reject with tcp reset`,
		`iifname { "br0.10" } ip6 daddr @bypass6 udp dport { 443, 853 } reject`,
		"set bypass4 { type ipv4_addr; flags interval; auto-merge; }",
	} {
		if !strings.Contains(r, want) {
			t.Errorf("ruleset lacks %q", want)
		}
	}
	// Other servers' questions are taken before any path is chosen for them.
	if strings.Index(r, "fib daddr type != local meta mark set") > strings.Index(r, "jump choose_path") {
		t.Error("the redirect comes too late")
	}
	update := BypassUpdate(c, []netip.Prefix{netip.MustParsePrefix("1.1.1.1/32"), netip.MustParsePrefix("2606:4700::1111/128")})
	if !strings.Contains(update, "add element inet thermopylae bypass4 { 1.1.1.1/32 }") || !strings.Contains(update, "bypass6 { 2606:4700::1111/128 }") {
		t.Error(update)
	}
	program(t, r+GroupUpdate(c, map[string]bool{"wan1": true}, nil)+update, "unshare", "-n", "nft", "--check", "-f", "-")

	c.DNS.Blocking.Networks = c.DNS.Blocking.Networks[:1]
	c.DNS.Blocking.Networks[0].Force, c.DNS.Blocking.Networks[0].Bypass = false, false
	if r := Ruleset(c); strings.Contains(r, "bypass") || strings.Contains(r, "853") || strings.Contains(r, "type != local") {
		t.Error("blocking alone changes no rule")
	}
	if BypassUpdate(c, nil) != "" {
		t.Error("no sets to fill")
	}
}

// With a Pi-hole, the router blocks first and asks the Pi-hole for the rest. The
// Pi-hole itself may ask the internet: sent back to the router, it would ask itself.
func TestBlockingWithOwnServer(t *testing.T) {
	c := blocking(t)
	c.DNS.TLSUpstreams, c.DNS.Servers = nil, []netip.Addr{netip.MustParseAddr("10.0.10.7")}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	u := unbound(c)
	if strings.Count(u, "module-config:") != 1 || !strings.Contains(u, `module-config: "respip iterator"`) || !strings.Contains(u, "forward-addr: 10.0.10.7") || !strings.Contains(u, "rpz:") {
		t.Error(u)
	}
	r := Ruleset(c)
	n := 0
	for l := range strings.Lines(r) {
		if !strings.Contains(l, `iifname { "br0.10`) || !(strings.Contains(l, "dport 53 fib") || strings.Contains(l, "853 }")) {
			continue
		}
		n++
		if !strings.Contains(l, "ip saddr != { 10.0.10.7 } ") && !strings.Contains(l, "meta nfproto ipv6 ") && !strings.Contains(l, "ip6 daddr @bypass6") {
			t.Error("the Pi-hole meets this rule, too: " + l)
		}
	}
	if n < 12 {
		t.Errorf("only %d rules", n)
	}
	program(t, r+GroupUpdate(c, map[string]bool{"wan1": true}, nil), "unshare", "-n", "nft", "--check", "-f", "-")
	c.DNS.Blocking = nil
	if u := unbound(c); !strings.Contains(u, `module-config: "iterator"`) {
		t.Error(u)
	}
}

func TestGameCacheZone(t *testing.T) {
	c := load(t)
	c.Networks = append(c.Networks, config.Network{Name: "cachenet", Kind: config.KindContainers, Address: netip.MustParsePrefix("10.99.7.1/24")})
	c.Containers = append(c.Containers, config.Container{Name: "lancache", Image: "docker.io/lancachenet/monolithic:latest", Network: "cachenet", Address: netip.MustParseAddr("10.99.7.5"),
		Ports: []string{"80", "443"}, From: []string{"lan"}, MemoryMB: 1024, CPUs: 2})
	c.GameCache = &config.GameCache{Container: "lancache", Networks: []string{"lan"}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	u := unbound(c)
	if !strings.Contains(u, `module-config: "respip validator iterator"`) || !strings.Contains(u, `define-tag: "n_lan"`) || !strings.Contains(u, "gamecache.zone\"\n  tags: \"n_lan\"\n") {
		t.Error(u)
	}
	if strings.Contains(u, "dnstap") || strings.Contains(u, "rpz-signal") || len(Paused(c)) != 0 {
		t.Error("a cache does not block and does not count")
	}
	// With blocking: after your own names, before the lists.
	c.DNS.Blocking = &config.Blocking{Lists: []config.BlockList{{Name: "ads", Preset: "hagezi_light"}}, Networks: []config.BlockingNetwork{{Network: "iot", Lists: []string{"ads"}}}}
	var names []string
	for _, z := range Zones(c) {
		names = append(names, z.Name)
	}
	if got := strings.Join(names, " "); got != "allow own gamecache list_ads" {
		t.Error(got)
	}
	if u := unbound(c); !strings.Contains(u, `define-tag: "n_lan n_iot"`) {
		t.Error(u)
	}
}
