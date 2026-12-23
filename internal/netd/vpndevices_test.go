package netd

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

// put adds a message inside a message.
func (m *pb) put(n int, in *pb) *pb {
	m.key(n, 2)
	m.b = binary.AppendUvarint(m.b, uint64(len(in.b)))
	m.b = append(m.b, in.b...)
	return m
}

func TestWireGuardDevices(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	w := &config.WireGuard{Range: netip.MustParsePrefix("10.100.0.0/24"), Range6: config.WireGuardRange6, Peers: []config.Peer{
		{Name: "phone", Address: netip.MustParseAddr("10.100.0.2"), PublicKey: "A"},
		{Name: "laptop", Address: netip.MustParseAddr("10.100.0.3"), PublicKey: "B"},
		{Name: "old", Address: netip.MustParseAddr("10.100.0.4"), PublicKey: "C", Off: true},
	}}
	st := &WireGuardStatus{Peers: []PeerStatus{{Name: "phone", Seen: now.Unix() - 30, Rx: 5, Tx: 7}, {Name: "laptop"}, {Name: "old", Off: true}}}
	got := wireguardDevices(w, st, "A\t192.0.2.9:4000\nB\t(none)\n", now)
	want := []VPNDevice{
		{Name: "phone", Addresses: []string{"10.100.0.2", "fd3c:9e4b:1a07::2"}, State: "online", Seen: time.Unix(now.Unix()-30, 0).UTC(), Way: "direct", From: "192.0.2.9:4000", RX: 5, TX: 7},
		{Name: "laptop", Addresses: []string{"10.100.0.3", "fd3c:9e4b:1a07::3"}, State: "offline"},
		{Name: "old", Addresses: []string{"10.100.0.4", "fd3c:9e4b:1a07::4"}, State: "off"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	if late := wireguardDevices(w, st, "", now.Add(time.Hour)); late[0].State != "offline" || late[0].Seen.IsZero() {
		t.Errorf("a device that left an hour ago: %+v", late[0])
	}
}

// A VPN that hangs has only its own problem, and is not asked again meanwhile.
func TestVPNThatHangs(t *testing.T) {
	const limit = time.Second
	var q vpnQuestions
	var asked atomic.Int32
	hang, slow := make(chan struct{}), 600*time.Millisecond
	l := []vpnQuestion{
		{"tailscale", "", true, func() ([]VPNDevice, error) {
			asked.Add(1)
			<-hang
			return []VPNDevice{{Name: "late"}}, nil
		}},
		{"wireguard", "", true, func() ([]VPNDevice, error) {
			time.Sleep(slow)
			return []VPNDevice{{Name: "b"}, {Name: "a"}}, nil
		}},
		{"netbird", "", true, func() ([]VPNDevice, error) { time.Sleep(slow); return nil, errors.New("broken") }},
		{"zerotier", "club", false, func() ([]VPNDevice, error) { t.Error("asked, but it is down"); return nil, nil }},
	}
	none := []VPNDevice{}
	want := []VPNDevices{
		{Kind: "tailscale", Up: true, Problem: "no answer within 1s", Devices: none},
		{Kind: "wireguard", Up: true, Devices: []VPNDevice{{Name: "a"}, {Name: "b"}}},
		{Kind: "netbird", Up: true, Problem: "broken", Devices: none},
		{Kind: "zerotier", Name: "club", Devices: none},
	}
	// The two slow ones only make it in time if they are asked together.
	var two sync.WaitGroup
	for range 2 {
		two.Go(func() {
			if got := q.all(l, limit); !reflect.DeepEqual(got, want) {
				t.Errorf("got  %+v\nwant %+v", got, want)
			}
		})
	}
	two.Wait()
	q.all(l, limit)
	if n := asked.Load(); n != 1 {
		t.Errorf("the one that hangs was asked %d times", n)
	}
	close(hang)
	if got := q.all(l, 5*time.Second)[0]; got.Problem != "" || len(got.Devices) != 1 {
		t.Errorf("when it answers again: %+v", got)
	}
}

func TestTailscaleDevices(t *testing.T) {
	got, err := tailscaleDevices([]byte(`{"User": {"12": {"LoginName": "anna@example.org"}}, "Peer": {
		"nodekey:1": {"HostName": "Anna's phone", "DNSName": "annas-phone.tail.example.", "OS": "iOS", "UserID": 12, "TailscaleIPs": ["100.64.0.9", "fd7a::9"],
			"PrimaryRoutes": ["192.168.5.0/24"], "CurAddr": "192.0.2.9:41641", "Relay": "fra", "RxBytes": 5, "TxBytes": 7, "Active": true, "Online": true,
			"Created": "2026-01-02T03:04:05.6Z", "LastSeen": "0001-01-01T00:00:00Z", "LastHandshake": "2026-12-01T10:00:00Z", "KeyExpiry": "2027-06-01T00:00:00Z"},
		"nodekey:2": {"HostName": "nas", "DNSName": "", "OS": "linux", "TailscaleIPs": ["100.64.0.10"], "Relay": "fra", "Online": false,
			"Created": "2026-01-02T03:04:05Z", "LastSeen": "2026-11-01T10:00:00Z", "LastHandshake": "0001-01-01T00:00:00Z"},
		"nodekey:3": {"HostName": "someone", "ShareeNode": true}}}`))
	if err != nil || len(got) != 2 {
		t.Fatalf("%v %+v", err, got)
	}
	if got[0].Name != "annas-phone" {
		got[0], got[1] = got[1], got[0]
	}
	day := func(s string) time.Time { x, _ := time.Parse(time.RFC3339, s); return x }
	want := []VPNDevice{
		{Name: "annas-phone", Addresses: []string{"100.64.0.9", "fd7a::9"}, State: "online", Seen: day("2026-12-01T10:00:00Z"), Way: "direct", From: "192.0.2.9:41641", RX: 5, TX: 7,
			OS: "iOS", Owner: "anna@example.org", Added: day("2026-01-02T03:04:05Z"), Expires: day("2027-06-01T00:00:00Z"), Networks: []string{"192.168.5.0/24"}},
		// Not in use: the relay it would start with is no way it takes.
		{Name: "nas", Addresses: []string{"100.64.0.10"}, State: "offline", Seen: day("2026-11-01T10:00:00Z"), OS: "linux", Added: day("2026-01-02T03:04:05Z")},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestNetBirdDevices(t *testing.T) {
	full := (&pb{}).
		put(4, (&pb{}).str(1, "100.92.0.5").str(3, "Connected").flag(5, true).str(9, "phone.netbird.example").put(12, (&pb{}).num(1, 1_800_000_000)).
			num(13, 5).num(14, 7).str(16, "192.168.5.0/24").put(17, (&pb{}).num(2, 25_500_000)).str(18, "rels://relay.example:443").str(20, "fd00::5")).
		put(4, (&pb{}).str(1, "100.92.0.6").str(3, "Connected").str(9, "laptop.netbird.example").str(11, "192.0.2.9:51820")).
		put(4, (&pb{}).str(1, "100.92.0.7").str(3, "Idle").str(9, "nas.netbird.example").str(11, "192.0.2.10:51820"))
	m, err := decode(full.b)
	if err != nil {
		t.Fatal(err)
	}
	want := []VPNDevice{
		{Name: "phone", Addresses: []string{"100.92.0.5", "fd00::5"}, State: "online", Seen: time.Unix(1_800_000_000, 0).UTC(), Way: "relay", Relay: "rels://relay.example:443", Latency: 25.5, RX: 5, TX: 7, Networks: []string{"192.168.5.0/24"}},
		{Name: "laptop", Addresses: []string{"100.92.0.6"}, State: "online", Way: "direct", From: "192.0.2.9:51820"},
		{Name: "nas", Addresses: []string{"100.92.0.7"}, State: "offline"},
	}
	if got := netbirdDevices(m); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

// The pairs come from ZeroTier's own MAC::fromAddress.
func TestZeroTierNode(t *testing.T) {
	for _, x := range []struct{ mac, network, want string }{
		{"02:a1:b2:df:36:27", "8056c2e21c000001", "a1b2c3d4e5"},
		{"32:a1:b2:c3:d4:e5", "0000000000000052", "a1b2c3d4e5"},
		{"0a:a1:b2:df:36:27", "8056c2e21c000001", ""}, // of another network, or bridged
		{"", "8056c2e21c000001", ""},
	} {
		if got := ztNode(x.mac, x.network); got != x.want {
			t.Errorf("%s in %s: %q, want %q", x.mac, x.network, got, x.want)
		}
	}
}

func TestZeroTierDevices(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	z := &config.ZeroTierNet{Name: "family", ID: "8056c2e21c000001", Range: netip.MustParsePrefix("10.147.17.0/24")}
	near := `[{"dst": "10.147.17.9", "lladdr": "02:a1:b2:df:36:27", "confirmed": 40, "state": ["STALE"]},
		{"dst": "fe80::1", "lladdr": "02:a1:b2:df:36:27", "state": ["REACHABLE"]},
		{"dst": "10.147.17.10", "state": ["FAILED"]},
		{"dst": "10.147.17.11", "lladdr": "02:a1:b2:df:36:24", "confirmed": 900, "state": ["STALE"]}]`
	peers := []ztPeer{{Address: "a1b2c3d4e5", Version: "1.14.0", Latency: 12, Role: "LEAF"}}
	peers[0].Paths = append(peers[0].Paths, struct {
		Address     string `json:"address"`
		Active      bool   `json:"active"`
		Preferred   bool   `json:"preferred"`
		LastReceive int64  `json:"lastReceive"`
	}{"192.0.2.9/9993", true, true, now.UnixMilli() - 5000})
	got, err := zerotierDevicesOf(z, []byte(near), peers, now)
	want := []VPNDevice{
		{Addresses: []string{"10.147.17.9"}, MAC: "02:a1:b2:df:36:27", State: "online", Seen: time.Unix(now.Unix()-5, 0).UTC(), Way: "direct", From: "192.0.2.9:9993", Latency: 12, Version: "1.14.0", ID: "a1b2c3d4e5"},
		{Addresses: []string{"10.147.17.11"}, MAC: "02:a1:b2:df:36:24", State: "offline", Seen: time.Unix(now.Unix()-900, 0).UTC(), ID: "a1b2c3d4e6"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%v\ngot  %+v\nwant %+v", err, got, want)
	}
	if got, err := zerotierDevicesOf(z, nil, peers, now); err != nil || len(got) != 0 {
		t.Errorf("nobody near: %v %v", got, err)
	}
}
