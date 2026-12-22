package loop

import (
	"reflect"
	"testing"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

func conf() *config.Config {
	return &config.Config{
		Ports: []config.Port{
			{Name: "wan1", Role: "wan"},
			{Name: "lan1", Role: "lan", Network: "home"},
			{Name: "lan2", Role: "lan", Network: "home"},
			{Name: "lan3", Role: "lan", Network: "iot"},
			{Name: "trunk1", Role: "trunk", Network: "home", Tagged: []string{"iot", "guest"}},
			{Name: "off", Role: "disabled", Network: "home"},
		},
		Networks: []config.Network{{Name: "home", VLAN: 10}, {Name: "iot", VLAN: 20}, {Name: "guest", VLAN: 30}},
	}
}

func TestPorts(t *testing.T) {
	want := []Port{{"lan1", 10, nil}, {"lan2", 10, nil}, {"lan3", 20, nil}, {"trunk1", 10, []int{20}}}
	if got := Ports(conf()); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	c := conf()
	c.Ports = c.Ports[:2]
	if got := Ports(c); len(got) != 0 {
		t.Errorf("one port cannot make a loop: %v", got)
	}
	if got := len(All(conf())); got != 6 {
		t.Errorf("%d networks on ports, want 6", got)
	}
}

func TestFrame(t *testing.T) {
	id := ID{1, 2, 3}
	mac := [6]byte{2, 0, 0, 0, 0, 3}
	plain := Frame(id, mac, "lan1", 10, false)
	if p, v, ok := Parse(id, plain); !ok || p != "lan1" || v != 10 {
		t.Error(p, v, ok)
	}
	tagged := Frame(id, mac, "a-long-name-15c", 4094, true)
	if tagged[12] != 0x81 || len(tagged) < 64 {
		t.Error("no tag, or too short", len(tagged))
	}
	// The kernel hands over the frame without its tag.
	bare := append(append([]byte{}, tagged[:12]...), tagged[16:]...)
	if p, v, ok := Parse(id, bare); !ok || p != "a-long-name-15c" || v != 4094 {
		t.Error(p, v, ok)
	}
	if _, _, ok := Parse(ID{9}, plain); ok {
		t.Error("took the frame of another router")
	}
	for n := range plain[:52] { // cut anywhere, it must not panic
		if _, _, ok := Parse(id, plain[:n]); ok {
			t.Errorf("took a frame of %d bytes", n)
		}
	}
}

func TestGuard(t *testing.T) {
	now := time.Unix(1000, 0)
	g := new(Guard)
	g.Set(Ports(conf()))
	none := func(what, from string, vlan int, to string, tag int) {
		t.Helper()
		if b, ok := g.Seen(from, vlan, to, tag, now); ok || g.Has(b) {
			t.Errorf("%s: blocked %v", what, b)
		}
	}
	none("the same port", "lan1", 10, "lan1", 0)
	none("two networks on one switch", "lan1", 10, "lan3", 0)
	none("the switch moves it to another VLAN", "lan1", 10, "trunk1", 20)
	none("a network only one port has", "trunk1", 30, "lan1", 30)
	none("a port we do not have", "lan9", 10, "lan1", 0)

	// Whichever direction is seen first, the first port keeps working.
	if b, ok := g.Seen("lan2", 10, "lan1", 0, now); !ok || b != (Block{"lan2", 10}) {
		t.Error(b, ok)
	}
	if _, ok := g.Seen("lan1", 10, "lan2", 0, now); ok {
		t.Error("the same loop is news twice")
	}
	// On a trunk only the network that loops is blocked.
	if b, ok := g.Seen("lan3", 20, "trunk1", 20, now); !ok || b != (Block{"trunk1", 20}) {
		t.Error(b, ok)
	}
	if v, with := g.Blocked("trunk1"); !reflect.DeepEqual(v, []int{20}) || with != "lan3" {
		t.Error(v, with)
	}

	// It stays while frames come back, and ends when they stop.
	g.Seen("lan1", 10, "lan2", 0, now.Add(10*time.Second))
	if got := g.Expired(now.Add(Forget)); !reflect.DeepEqual(got, []Block{{"trunk1", 20}}) {
		t.Error(got)
	}
	if !g.Has(Block{"lan2", 10}) {
		t.Error("lan2 was released with the loop still there")
	}

	// A new configuration keeps what still fits.
	g.Set(Ports(conf()))
	if !g.Has(Block{"lan2", 10}) {
		t.Error("forgot a loop")
	}
	c := conf()
	c.Ports[2].Network = "guest"
	if g.Set(Ports(c)); g.Has(Block{"lan2", 10}) {
		t.Error("lan2 no longer carries this network")
	}
}
