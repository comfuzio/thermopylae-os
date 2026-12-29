package netd

import (
	"net/netip"
	"testing"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/traffic"
)

func TestMapTraffic(t *testing.T) {
	d := &Daemon{cfg: &config.Config{Networks: []config.Network{{Name: "lan", Address: netip.MustParsePrefix("10.0.10.0/24")}}}}
	d.traffic = traffic.New()
	dev, web := netip.MustParseAddr("10.0.10.5"), netip.MustParseAddr("192.0.2.80")
	d.traffic.Know(traffic.Home{Networks: []netip.Prefix{netip.MustParsePrefix("10.0.10.0/24")}, MACs: map[netip.Addr]string{dev: "aa:bb:cc:dd:ee:ff"}})
	// The first reading is the baseline; the second one carries 5000 down, 200 up.
	d.traffic.Add(traffic.Conn{ID: 1, From: dev, Answer: web, Sent: 100, Received: 1000}, false)
	d.traffic.Add(traffic.Conn{ID: 1, From: dev, Answer: web, Sent: 300, Received: 6000}, false)

	m := d.MapTraffic()
	last := mapSteps - 1
	if s := m.Networks["lan"]; s == nil || s.Down[last] != 5000 || s.Up[last] != 200 {
		t.Fatalf("network lan: %+v", m.Networks["lan"])
	}
	if dv := m.Devices["aa:bb:cc:dd:ee:ff"]; dv == nil || dv.Down != 5000 || dv.Up != 200 || dv.DownNow != 5000 {
		t.Fatalf("device: %+v", m.Devices["aa:bb:cc:dd:ee:ff"])
	}
	if m.Step != mapStepSecs || len(m.VPNs) != 0 {
		t.Fatalf("step %d, vpns %d", m.Step, len(m.VPNs))
	}
}

func TestIfRing(t *testing.T) {
	now := time.Unix(1_800_000_000, 0) // on a 5-minute boundary
	r := newIfRing()
	r.now = func() time.Time { return now }
	// A fake interface whose counters we control.
	counters := map[string][2]uint64{}
	readIfCounter = func(dev string) (uint64, uint64, bool) {
		v, ok := counters[dev]
		return v[0], v[1], ok
	}
	defer func() { readIfCounter = readCounter }()

	// First sample sets the baseline; no delta yet.
	counters["wan1"] = [2]uint64{1000, 100}
	r.Sample([]string{"wan1"})
	if s := r.series("wan1"); s.Down[mapSteps-1] != 0 || s.Up[mapSteps-1] != 0 {
		t.Fatalf("first sample should add nothing: %v %v", s.Down[mapSteps-1], s.Up[mapSteps-1])
	}
	// More traffic in the same step accumulates.
	counters["wan1"] = [2]uint64{1500, 120}
	r.Sample([]string{"wan1"})
	counters["wan1"] = [2]uint64{1800, 130}
	r.Sample([]string{"wan1"})
	if s := r.series("wan1"); s.Down[mapSteps-1] != 800 || s.Up[mapSteps-1] != 30 {
		t.Fatalf("same step: down %d up %d, want 800 30", s.Down[mapSteps-1], s.Up[mapSteps-1])
	}

	// A new step: the newest moves to the end, the previous one is kept.
	now = now.Add(5 * time.Minute)
	counters["wan1"] = [2]uint64{2000, 140}
	r.Sample([]string{"wan1"})
	s := r.series("wan1")
	if s.Down[mapSteps-1] != 200 || s.Up[mapSteps-1] != 10 {
		t.Fatalf("new step now: down %d up %d, want 200 10", s.Down[mapSteps-1], s.Up[mapSteps-1])
	}
	if s.Down[mapSteps-2] != 800 {
		t.Fatalf("previous step kept: %d, want 800", s.Down[mapSteps-2])
	}

	// A counter that went backwards (the interface was recreated) adds nothing.
	now = now.Add(5 * time.Minute)
	counters["wan1"] = [2]uint64{50, 5}
	r.Sample([]string{"wan1"})
	if s := r.series("wan1"); s.Down[mapSteps-1] != 0 {
		t.Fatalf("a reset must add nothing: %d", s.Down[mapSteps-1])
	}

	// Survives a save and restore.
	back := newIfRing()
	back.now = r.now
	back.Restore(r.State())
	if a, b := back.series("wan1"), r.series("wan1"); a.Down[mapSteps-2] != b.Down[mapSteps-2] || a.Down[mapSteps-3] != b.Down[mapSteps-3] {
		t.Fatal("the ring did not survive a restore")
	}

	// An interface that is gone is forgotten.
	r.Sample([]string{"wan2"})
	if _, ok := r.ring["wan1"]; ok {
		t.Fatal("an interface no longer wanted should be dropped")
	}
}
