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
	for _, want := range []string{"priority filter + 10; policy accept", "queue flags bypass,fanout to 0-1", "ct mark & 0x40000000 == 0x40000000 accept",
		"ct mark set ct mark | 0x40000000"} {
		if !strings.Contains(r, want) {
			t.Errorf("no %q in\n%s", want, r)
		}
	}
	if strings.Contains(r, "drop") {
		t.Error("it drops by itself")
	}
}
