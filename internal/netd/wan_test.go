package netd

import (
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
