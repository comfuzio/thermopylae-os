package netd

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestOffer(t *testing.T) {
	all := []string{"10baseT/Half", "10baseT/Full", "100baseT/Half", "100baseT/Full", "1000baseT/Full", "2500baseT/Full"}
	card := func(now ...string) modes { return modes{Supported: all, Advertised: now, Negotiates: true} }
	if got := card().speeds(); !slices.Equal(got, []int{10, 100, 1000, 2500}) {
		t.Errorf("speeds: %v", got)
	}
	if got := (modes{Supported: all}).speeds(); len(got) != 0 {
		t.Errorf("without negotiation there is nothing to choose: %v", got)
	}
	for _, x := range []struct {
		what  string
		m     modes
		speed int
		want  string
	}{
		{"one speed", card(all...), 1000, "autoneg on advertise 10baseT/Half off 10baseT/Full off 100baseT/Half off 100baseT/Full off 1000baseT/Full on 2500baseT/Full off"},
		{"already so", card("1000baseT/Full"), 1000, ""},
		{"back to all", card("100baseT/Full"), 0, "autoneg on advertise 10baseT/Half on 10baseT/Full on 100baseT/Half on 100baseT/Full on 1000baseT/Full on 2500baseT/Full on"},
		{"all already", card(all...), 0, ""},
		{"a card that leaves out 2500 on purpose", card(all[:5]...), 0, ""},
		{"a virtual card", modes{}, 0, ""},
	} {
		got, err := x.m.offer(x.speed)
		if err != nil || strings.Join(got, " ") != x.want {
			t.Errorf("%s: %v %v", x.what, got, err)
		}
	}
	if _, err := card(all...).offer(10000); err == nil {
		t.Error("a speed the card does not have")
	}
}

func TestCables(t *testing.T) {
	c, now := cables{}, time.Now()
	see := func(downs int, after time.Duration) int { now = now.Add(after); return c.seen("lan1", downs, now) }
	see(7, 0) // before we looked
	for i := range 4 {
		if see(8+i, 5*time.Second) != 0 {
			t.Fatal("too early")
		}
	}
	if n := see(12, 5*time.Second); n != 5 {
		t.Errorf("five times: %d", n)
	}
	if see(20, time.Minute) != 0 {
		t.Error("told twice")
	}
	if see(20, time.Hour) != 0 {
		t.Error("it is stable again")
	}
	if n := see(26, time.Minute); n != 6 {
		t.Errorf("again: %d", n)
	}
	if see(0, time.Minute) != 0 || see(1, 2*time.Hour) != 0 {
		t.Error("a new card starts from its own counter")
	}
	for i := range 6 { // a laptop that is taken away now and then
		if see(2+i, 5*time.Minute) != 0 {
			t.Error("that is normal")
		}
	}
}
