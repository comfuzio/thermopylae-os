package compile

import (
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

func TestIPS(t *testing.T) {
	c := new(config.Config)
	if IPS(c) != NoIPS {
		t.Error("a table without the package")
	}
	c.SetPackage("suricata", "8.0.9")
	if IPS(c) != NoIPS {
		t.Error("a table in IDS mode")
	}
	c.Suricata = &config.Suricata{Mode: "ips"}
	r := IPS(c)
	for _, want := range []string{"priority filter + 10; policy accept", "queue flags bypass to 0-1", "ct mark & 0x40000000 == 0x40000000 accept",
		"ct mark set ct mark | 0x40000000", "udp length 156 @th,64,32 0x01000000 accept", "meta l4proto { esp, ah } accept"} {
		if !strings.Contains(r, want) {
			t.Errorf("no %q in\n%s", want, r)
		}
	}
	// The way to the router itself, and its own VPNs, must never depend on a rule of Suricata.
	if strings.Contains(r, "hook input") || strings.Contains(r, "hook output") || strings.Count(r, "queue") != 1 {
		t.Errorf("more than forwarded traffic goes to Suricata:\n%s", r)
	}
	c.Networks = []config.Network{{Name: "lan", VLAN: 10}, {Name: "guests", VLAN: 20}}
	c.Suricata.Except = &config.SuricataExcept{Devices: []string{"02:00:00:00:00:01"}, Networks: []string{"guests"}}
	r = IPS(c)
	for _, want := range []string{"ether saddr 02:00:00:00:00:01 ct mark set ct mark | 0x40000000 accept",
		`iifname { "br0.20" } oifname != { "br0.10" } accept`, `oifname { "br0.20" } iifname != { "br0.10" } accept`} {
		if !strings.Contains(r, want) || strings.Index(r, want) > strings.Index(r, "queue flags") {
			t.Errorf("no %q before the queue in\n%s", want, r)
		}
	}
	c.Suricata.Except.Networks = []string{"guests", "lan"}
	if r = IPS(c); !strings.Contains(r, `iifname { "br0.10", "br0.20" } accept`) {
		t.Error(r)
	}
	if strings.Contains(r, "drop") {
		t.Error("it drops by itself")
	}
}
