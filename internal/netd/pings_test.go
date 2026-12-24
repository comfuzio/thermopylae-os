package netd

import (
	"errors"
	"net/netip"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/ping"
	"github.com/comfuzio/thermopylae-os/internal/store"
)

func TestRTT(t *testing.T) {
	out := `PING 9.9.9.9 (9.9.9.9) from 192.0.2.2 wan1: 56(84) bytes of data.

--- 9.9.9.9 ping statistics ---
1 packets transmitted, 1 received, 0% packet loss, time 0ms
rtt min/avg/max/mdev = 11.271/11.271/11.271/0.000 ms
`
	if ms, lost := rtt([]byte(out)); lost || ms != 11.271 {
		t.Fatalf("%v %v", ms, lost)
	}
	for _, bad := range []string{"", "1 packets transmitted, 0 received, 100% packet loss", "rtt min/avg/max/mdev = x/y"} {
		if _, lost := rtt([]byte(bad)); !lost {
			t.Fatalf("%q read as an answer", bad)
		}
	}
}

func TestProbeHistory(t *testing.T) {
	dir := t.TempDir()
	h, err := ping.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	quad9, eu, gw := netip.MustParseAddr("9.9.9.9"), netip.MustParseAddr("86.54.11.100"), netip.MustParseAddr("192.0.2.1")
	old := pinger
	defer func() { pinger = old }()
	answers := map[netip.Addr]string{quad9: "rtt min/avg/max/mdev = 20.5/20.5/20.5/0 ms", gw: "rtt min/avg/max/mdev = 1/1.5/2/0 ms"}
	pinger = func(w config.Egress, a netip.Addr) ([]byte, error) {
		if s, ok := answers[a]; ok {
			return []byte(s), nil
		}
		return nil, errors.New("exit status 1")
	}
	w := config.Egress{Name: "wan1", Dev: "wan1", Path: 1, Check: []netip.Addr{quad9, eu}}
	if !probe(w, gw, h) {
		t.Fatal("one target answered, the path works")
	}
	delete(answers, quad9)
	if probe(w, gw, h) {
		t.Fatal("only the gateway answered, the path does not work")
	}

	d := &Daemon{Store: store.Store{Dir: dir}, Pings: h, cfg: &config.Config{
		WANs: []config.WAN{{Port: "wan1", Path: 1, Check: w.Check}, {Port: "wan2", Path: 2}},
		VPNs: []config.VPN{{Name: "vpn0", Check: []netip.Addr{quad9}}},
	}}
	got, err := d.PingHistory("1h")
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		path, target, kind string
		sent, lost         int
		ms                 float64
	}
	var rows []row
	for _, s := range got.Series {
		r := row{s.Path, s.Target, s.Kind, 0, 0, 0}
		for _, p := range s.Points {
			r.sent, r.lost = r.sent+p.Sent, r.lost+p.Lost
			if p.RTT > 0 {
				r.ms = p.RTT
			}
		}
		rows = append(rows, r)
	}
	want := []row{
		{"wan1", "gateway", "wan", 2, 0, 1.5},
		{"wan1", "9.9.9.9", "wan", 2, 1, 20.5},
		{"wan1", "86.54.11.100", "wan", 2, 2, 0},
		{"vpn0", "9.9.9.9", "vpn", 0, 0, 0},
	}
	if len(rows) != len(want) {
		t.Fatalf("%+v", rows)
	}
	for i := range want {
		if rows[i] != want[i] {
			t.Errorf("%+v, want %+v", rows[i], want[i])
		}
	}
	if _, err := d.PingHistory("forever"); err == nil {
		t.Fatal("an unknown range was taken")
	}
}
