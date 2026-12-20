package compile

import (
	"net/netip"
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

func TestBlocks(t *testing.T) {
	c := load(t)
	bad := []netip.Prefix{netip.MustParsePrefix("203.0.113.66/32"), netip.MustParsePrefix("2001:db8:66::/48")}
	if Blocks(c, bad) != NoBlocks {
		t.Error("a table for CrowdSec without CrowdSec")
	}
	c.Packages = []config.Package{{Name: "crowdsec", Version: "1"}}
	c.CrowdSec = &config.CrowdSec{Allow: []string{"203.0.113.5", "2001:db8:5::/48"}}
	r := Blocks(c, bad)
	never := strings.Index(r, "ip saddr @never4 accept")
	drop := strings.Index(r, "ip saddr @blocked4 counter")
	if never < 0 || drop < never {
		t.Error("whom it must never block has to come first")
	}
	for _, want := range []string{"ct direction reply accept", "203.0.113.5/32", "2001:db8:5::/48", "192.168.0.0/16",
		"add element inet thermopylae_blocks blocked4 { 203.0.113.66/32 }", "add element inet thermopylae_blocks blocked6 { 2001:db8:66::/48 }"} {
		if !strings.Contains(r, want) {
			t.Errorf("missing: %s", want)
		}
	}
	for _, n := range c.Networks {
		if !strings.Contains(r, n.Address.Masked().String()) {
			t.Errorf("network %s could be blocked", n.Name)
		}
		if strings.Contains(r, n.Dev()+`"`) {
			t.Errorf("the table looks at traffic of network %s", n.Name)
		}
	}
	if strings.Contains(Ruleset(c), "thermopylae_blocks") {
		t.Error("the firewall itself must not know the table")
	}
	if got := BlocksUpdate(nil); got != "flush set inet thermopylae_blocks blocked4\nflush set inet thermopylae_blocks blocked6\n" {
		t.Errorf("nobody blocked: %q", got)
	}
}
