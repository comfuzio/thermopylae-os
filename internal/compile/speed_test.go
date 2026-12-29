package compile

import (
	"strings"
	"testing"
	"time"
)

func TestSpeed(t *testing.T) {
	c := load(t)
	r := Ruleset(c)
	if !strings.Contains(r, "iifname @speed_ifs meta l4proto { tcp, udp } th dport 5201 accept") || !strings.Contains(r, "set speed_ifs { type ifname; flags timeout; }") {
		t.Error("the port is not in the rules")
	}
	shut := "flush set inet thermopylae speed_ifs\n"
	for _, s := range []string{SpeedUpdate(nil, time.Hour), SpeedUpdate([]string{"br0.10"}, 0), SpeedUpdate([]string{"br0.10"}, -time.Hour)} {
		if s != shut {
			t.Error(s)
		}
	}
	open := SpeedUpdate([]string{"br0.10", "wg-home"}, 15*time.Minute)
	if want := shut + "add element inet thermopylae speed_ifs { \"br0.10\" timeout 900s, \"wg-home\" timeout 900s }\n"; open != want {
		t.Error(open)
	}
	program(t, r+open, "unshare", "-n", "nft", "--check", "-f", "-")
}
