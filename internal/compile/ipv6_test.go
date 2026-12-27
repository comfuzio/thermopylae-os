package compile

import (
	"net/netip"
	"os/exec"
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

// with6 is the example with IPv6 on both WANs and both networks, and the
// VPN carrying IPv6 too.
func with6(t *testing.T) *config.Config {
	t.Helper()
	c := load(t)
	for i := range c.WANs {
		c.WANs[i].IPv6 = config.IPv6Auto
	}
	c.Networks[0].IPv6 = &config.NetIPv6{Subnet: 0}
	c.Networks[1].IPv6 = &config.NetIPv6{Subnet: 20}
	c.VPNs[0].Address6 = netip.MustParseAddr("fc00:bbbb::2")
	return c
}

var (
	p1, p2  = netip.MustParsePrefix("2001:db8:100::/56"), netip.MustParsePrefix("2001:db8:200::/56")
	old1    = netip.MustParsePrefix("2001:db8:1ff::/56") // before the provider changed it
	delegat = map[int][]netip.Prefix{1: {p1, old1}, 2: {p2}}
)

func nets6() []Net6 {
	s := func(p netip.Prefix, n int) netip.Prefix { x, _ := config.Subnet64(p, n); return x }
	return []Net6{
		{"lan", "br0.10", map[string]netip.Prefix{"wan1": s(p1, 0), "wan2": s(p2, 0)}, []netip.Prefix{s(p1, 0), s(p2, 0), s(old1, 0)}},
		{"iot", "br0.20", map[string]netip.Prefix{"wan1": s(p1, 20), "wan2": s(p2, 20)}, []netip.Prefix{s(p1, 20), s(p2, 20), s(old1, 20)}},
	}
}

func TestIPv6Ruleset(t *testing.T) {
	c := with6(t)
	r := Ruleset(c)
	for _, want := range []string{"set prefix6_1 ", "set prefix6_2 ", `oifname { "mullvad" } meta nfproto ipv6 masquerade`,
		"ip6 saddr . iifname != @lan_src6 counter drop", "udp sport 547 udp dport 546 accept"} {
		if !strings.Contains(r, want) {
			t.Errorf("missing: %s", want)
		}
	}
	up := map[string]bool{"wan1": true, "wan2": true, "mullvad": true}
	all := r + GroupUpdate(c, up, up) + Sets6(c, delegat, nets6()) + NPT6(c, delegat, nets6())
	program(t, all, "unshare", "-n", "nft", "--check", "-f", "-")
	program(t, r+GroupUpdate(c, up, nil)+Sets6(c, nil, nil)+NPT6(c, nil, nil), "unshare", "-n", "nft", "--check", "-f", "-")

	npt := NPT6(c, delegat, nets6())
	for _, want := range []string{
		`oifname "wan2" ip6 saddr 2001:db8:100:14::/64 snat ip6 prefix to 2001:db8:200:14::/64`,
		`oifname "wan1" ip6 saddr 2001:db8:1ff::/64 snat ip6 prefix to 2001:db8:100::/64`, // an old address leaves with the new prefix
		`oifname "wan1" ip6 saddr != { 2001:db8:100::/56, 2001:db8:1ff::/56 } masquerade`,
	} {
		if !strings.Contains(npt, want) {
			t.Errorf("missing: %s\n%s", want, npt)
		}
	}
	for line := range strings.Lines(npt) {
		if f := strings.Fields(line); len(f) == 15 && f[9] == f[14] {
			t.Errorf("translated to itself: %s", line)
		}
	}
}

func TestIPv6Groups(t *testing.T) {
	c := with6(t)
	groups := map[string]config.Group{}
	for _, g := range c.AllGroups() {
		groups[g.Name] = g
	}
	both := map[string]bool{"wan1": true, "wan2": true, "mullvad": true}
	only2 := map[string]bool{"wan2": true}
	for _, x := range []struct {
		group  string
		up, v6 map[string]bool
		want   []string
	}{
		{"default", both, both, []string{
			"meta nfproto ipv6 ip6 saddr @prefix6_1 ct mark set 0x01 return",
			"meta nfproto ipv6 ip6 saddr @prefix6_2 ct mark set 0x02 return",
			"meta nfproto ipv6 ct mark set jhash ip6 saddr . ip6 daddr mod 3 map { 0-1 : 0x01, 2 : 0x02 } return",
			"meta nfproto ipv4 ct mark set jhash ip saddr . ip daddr mod 3 map { 0-1 : 0x01, 2 : 0x02 }"}},
		{"default", both, only2, []string{ // wan1 works, but without IPv6 now
			"meta nfproto ipv6 ip6 saddr @prefix6_2 ct mark set 0x02 return",
			"meta nfproto ipv6 ct mark set 0x02 return",
			"meta nfproto ipv4 ct mark set jhash ip saddr . ip daddr mod 3 map { 0-1 : 0x01, 2 : 0x02 }"}},
		{"private", both, only2, []string{"meta nfproto ipv6 counter drop", "ct mark set 0x01"}}, // only wan1, never another
		{"backup", both, only2, []string{ // tier 1 has no IPv6 now, tier 2 has
			"meta nfproto ipv6 ip6 saddr @prefix6_2 ct mark set 0x02 return",
			"meta nfproto ipv6 ct mark set 0x02 return", "ct mark set 0x01"}},
		{"hidden_net", both, both, []string{"meta nfproto ipv6 ct mark set 0x0a return", "ct mark set 0x0a"}},
		{"hidden_net", both, map[string]bool{"wan1": true}, []string{"meta nfproto ipv6 counter drop", "ct mark set 0x0a"}},
		{"private", only2, only2, []string{"counter drop"}},
	} {
		got := GroupRules(c, groups[x.group], x.up, x.v6)
		if strings.Join(got, "\n") != strings.Join(x.want, "\n") {
			t.Errorf("%s up=%v v6=%v:\ngot  %q\nwant %q", x.group, x.up, x.v6, got, x.want)
		}
	}
}

func TestRadvd(t *testing.T) {
	conf := Radvd([]RA{{Dev: "br0.10", Default: true, Prefixes: []Announce{
		{netip.MustParsePrefix("2001:db8:100::/64"), 7200, 3600, false},
		{netip.MustParsePrefix("2001:db8:1ff::/64"), 7200, 0, false}}}})
	for _, want := range []string{"interface br0.10 {", "AdvDefaultLifetime 1800;", "prefix 2001:db8:1ff::/64 {", "AdvPreferredLifetime 1;\n    DecrementLifetimes off;"} {
		if !strings.Contains(conf, want) {
			t.Errorf("missing: %s\n%s", want, conf)
		}
	}
	// One that just ran out: valid must not be less than preferred, or radvd stops for all networks.
	if out := Radvd([]RA{{Dev: "br0.10", Prefixes: []Announce{{netip.MustParsePrefix("2001:db8:100::/64"), 0, 0, false}}}}); !strings.Contains(out, "AdvValidLifetime 1;\n    AdvPreferredLifetime 1;") {
		t.Errorf("radvd refuses this:\n%s", out)
	}
	// Nobody writes this file again for a fixed prefix, so it must not run out.
	if out := Radvd([]RA{{Dev: "br0.10", Prefixes: []Announce{{netip.MustParsePrefix("2001:db8:100::/64"), 86400, 14400, true}}}}); !strings.Contains(out, "AdvPreferredLifetime 14400;\n    DecrementLifetimes off;") {
		t.Errorf("a fixed prefix runs out:\n%s", out)
	}
	if strings.Contains(Radvd([]RA{{Dev: "br0.10"}}), "AdvDefaultLifetime 1800") {
		t.Error("without a provider, devices must not send IPv6 to the router")
	}
}

// A provider may keep the address of a prefix and change its length. Both must
// load into the interval sets, in either direction.
func TestPrefixChangesLength(t *testing.T) {
	c := with6(t)
	long, short := netip.MustParsePrefix("2001:db8:0:100::/56"), netip.MustParsePrefix("2001:db8:0:100::/60")
	delegated := map[int][]netip.Prefix{1: {short, long}, 2: {long.Masked(), short}} // new first, old after
	s := func(p netip.Prefix, n int) netip.Prefix { x, _ := config.Subnet64(p, n); return x }
	nets := []Net6{{"lan", "br0.10", map[string]netip.Prefix{"wan1": s(short, 1)}, []netip.Prefix{s(short, 1), s(long, 1), s(long, 20)}}}
	up := map[string]bool{"wan1": true, "wan2": true, "mullvad": true}
	all := Ruleset(c) + GroupUpdate(c, up, up) + Sets6(c, delegated, nets) + NPT6(c, delegated, nets)
	if strings.Contains(all, "2001:db8:0:100::/60") {
		t.Error("the /60 lies inside the /56 and must not be listed next to it")
	}

	if _, err := exec.LookPath("unshare"); err != nil {
		t.Skip("unshare is not installed")
	}
	// Without merging, nftables refuses: the test would notice the problem.
	overlap := Ruleset(c) + "add element inet thermopylae prefix6_1 { 2001:db8:0:100::/60, 2001:db8:0:100::/56 }\n"
	if out, err := runNft(overlap); err == nil {
		t.Fatalf("nftables accepted overlapping elements, so this test proves nothing: %s", out)
	}
	if out, err := runNft(all); err != nil {
		t.Errorf("%v: %s", err, out)
	}
}

// runNft loads rules for real, in a network namespace of their own.
func runNft(rules string) ([]byte, error) {
	cmd := exec.Command("unshare", "-n", "nft", "-f", "-")
	cmd.Stdin = strings.NewReader(rules)
	return cmd.CombinedOutput()
}
