package compile

import (
	"net/netip"
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

func TestSubnetTable(t *testing.T) {
	c := &config.Config{WANs: []config.WAN{{Port: "wan1"}, {Port: "wan2", Name: "fiber", VLAN: 7}}}
	if s := SubnetTable(c); s != NoSubnets {
		t.Errorf("nothing to count, but %q", s)
	}
	c.WANs[1].Subnets = []netip.Prefix{netip.MustParsePrefix("203.0.113.40/29"), netip.MustParsePrefix("198.51.100.7/32")}
	s := SubnetTable(c)
	if !strings.Contains(s, `iifname "`+c.WANs[1].Dev()+`" ip daddr { 203.0.113.40/29, 198.51.100.7/32 } update @seen`) || strings.Contains(s, `"wan1"`) {
		t.Error(s)
	}
	for _, x := range []string{"drop", "reject", "accept\n", "mark set"} {
		if strings.Contains(s, x) {
			t.Errorf("it must only count, but has %q", x)
		}
	}
}

func TestExtraAddresses(t *testing.T) {
	a := netip.MustParseAddr
	c := &config.Config{Networks: []config.Network{{Name: "lan", VLAN: 10, Address: netip.MustParsePrefix("10.0.10.1/24")}}, WANs: []config.WAN{{Port: "wan1", Path: 1, Subnets: []netip.Prefix{netip.MustParsePrefix("203.0.113.40/29")}}}}
	own, extra := config.Forward{WAN: "wan1", Protocol: "tcp", Port: 443, To: a("10.0.10.5"), ToPort: 443}, config.Forward{WAN: "wan1", Protocol: "tcp", Port: 443, To: a("10.0.10.6"), ToPort: 443, Address: a("203.0.113.41")}
	if s := reachedAt(c, own); s != "fib daddr type local" {
		t.Error("nothing changes for who has one address:", s)
	}
	c.Forwards = []config.Forward{own, extra}
	c.WANs[0].Outgoing = []config.Outgoing{{Address: a("203.0.113.42"), From: []string{"lan", "10.0.10.6"}}}
	if s := reachedAt(c, own); s != "fib daddr type local ip daddr != { 203.0.113.41, 203.0.113.42 }" {
		t.Error(s)
	}
	if s := reachedAt(c, extra); s != "ip daddr 203.0.113.41" {
		t.Error(s)
	}
	o := outgoing(c)
	if len(o) != 2 || o[0] != `oifname "wan1" ip saddr 10.0.10.6 snat ip to 203.0.113.42` || o[1] != `oifname "wan1" ip saddr 10.0.10.0/24 snat ip to 203.0.113.42` {
		t.Error("a device comes before its network:", o)
	}
	// Open connections are judged the same way.
	j := NewJudge(c, nil, nil, nil)
	visit := func(to, target string) bool {
		return j.Allows(Conn{Protocol: "tcp", From: a("192.0.2.1"), To: a(to), Port: 443, Target: a(target)})
	}
	if !visit("203.0.113.41", "10.0.10.6") || !visit("203.0.113.40", "10.0.10.5") || visit("203.0.113.41", "10.0.10.5") || visit("203.0.113.40", "10.0.10.6") {
		t.Error("a forward counts only on its own address")
	}
}
