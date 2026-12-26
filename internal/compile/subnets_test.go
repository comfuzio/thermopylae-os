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
