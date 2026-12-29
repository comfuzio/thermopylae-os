package netd

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

func TestSpeedWish(t *testing.T) {
	c := config.Config{
		Networks:  []config.Network{{Name: "lan", VLAN: 10}, {Name: "apps", Kind: config.KindContainers}},
		WireGuard: config.WireGuards{{Name: "home"}, {Name: "old", Off: true}},
	}
	var ids []string
	for _, p := range speedPlaces(&c) {
		ids = append(ids, p.ID)
	}
	if !slices.Equal(ids, []string{"network:lan", "wireguard:home"}) {
		t.Error(ids)
	}
	now := time.Now()
	for _, w := range []SpeedWish{
		{On: []string{"network:lan"}}, {On: []string{"network:lan"}, Minutes: 241}, {On: []string{"network:lan"}, Minutes: -1},
		{On: []string{"network:apps"}, Minutes: 5}, {On: []string{"wireguard:old"}, Minutes: 5}, {On: []string{"wan:wan1"}, Minutes: 5}, {On: []string{"network:lan", "x"}, Minutes: 5},
	} {
		if _, _, err := speedWish(&c, w, now); err == nil {
			t.Errorf("%+v was accepted", w)
		}
	}
	if s, _, err := speedWish(&c, SpeedWish{}, now); err != nil || len(s.On) != 0 {
		t.Error("off", s, err)
	}
	s, names, err := speedWish(&c, SpeedWish{On: []string{"network:lan", "wireguard:home", "network:lan"}, Minutes: 15}, now)
	if err != nil || fmt.Sprint(names) != "[lan home]" || len(s.On) != 2 || s.Until.Sub(now).Round(time.Minute) != 15*time.Minute {
		t.Error(s, names, err)
	}
	dev := c.Networks[0].Dev()
	if r := speedPort(&c, s, now); !strings.Contains(r, fmt.Sprintf("%q timeout ", dev)) {
		t.Error(r)
	}
	// A network that is gone, and a time that is over.
	c.Networks = nil
	if r := speedPort(&c, s, now); strings.Contains(r, dev) {
		t.Error(r)
	}
	if r := speedPort(&c, s, now.Add(time.Hour)); strings.Contains(r, "add") {
		t.Error(r)
	}
}
