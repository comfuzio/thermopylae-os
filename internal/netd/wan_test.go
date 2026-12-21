package netd

import (
	"slices"
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

func TestCPUMask(t *testing.T) {
	for n, want := range map[int]string{1: "1", 4: "f", 32: "ffffffff", 33: "1,ffffffff", 68: "f,ffffffff,ffffffff"} {
		if got := cpuMask(n); got != want {
			t.Errorf("%d cores: %s, want %s", n, got, want)
		}
	}
}

func TestPPPSecrets(t *testing.T) {
	w := config.WAN{Port: "wan1", Path: 1, Addressing: "pppoe", Username: "me", Password: `a"b\c`}
	if o := pppOptions(w, 1492); !strings.Contains(o, `password "a\"b\\c"`+"\n") {
		t.Error(o)
	}
	if p := wanPlan(&w); strings.Contains(p, `a"b`) || p == wanPlan(&config.WAN{Port: "wan1", Path: 1, Addressing: "pppoe", Username: "me", Password: "other"}) {
		t.Error(p)
	}
}

// What a port had is read back from its plan, also after a restart.
func TestPlanNamesWhatToStop(t *testing.T) {
	c := &config.Config{WANs: []config.WAN{{Port: "wan1", Path: 1, VLAN: 835, Addressing: "pppoe"}, {Port: "wan1", Name: "voice", Path: 2, VLAN: 837, Addressing: "dhcp"}},
		Through: []config.Through{{Name: "tv", Port: "wan1", VLAN: 836, As: 90}}}
	p := plan(c, config.Port{Name: "wan1", Role: "wan"})
	if got := wansOf("wan1", p); !slices.Equal(got, []string{"wan1", "voice"}) {
		t.Error(p, got)
	}
	if m := planPath.FindAllStringSubmatch(p, -1); len(m) != 2 || m[1][1] != "2" {
		t.Error(p, m)
	}
	if m := planThrough.FindStringSubmatch(p); m == nil || m[1] != "90" {
		t.Error(p, m)
	}
}
