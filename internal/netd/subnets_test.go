package netd

import (
	"net/netip"
	"testing"
	"time"
)

func TestArrivals(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	seen := []byte(`{"nftables":[{"metainfo":{}},{"set":{"timeout":2592000,"elem":[
		{"elem":{"val":"203.0.113.42","expires":2591990,"counter":{"packets":7,"bytes":420}}},
		{"elem":{"val":"203.0.113.41","expires":2592000,"counter":{"packets":1,"bytes":60}}}]}}]}`)
	from := []byte(`{"nftables":[{"set":{"timeout":3600,"elem":[
		{"elem":{"val":{"concat":["203.0.113.42","192.0.2.1","tcp",22]},"expires":3500}},
		{"elem":{"val":{"concat":["203.0.113.42","192.0.2.9","icmp",0]},"expires":3590}}]}}]}`)
	a := arrivals(seen, from, now)
	if len(a) != 2 || a[0].Address.String() != "203.0.113.41" || a[0].From == nil || a[1].Packets != 7 || a[1].Bytes != 420 || !a[1].Last.Equal(now.Add(-10*time.Second)) {
		t.Fatalf("%+v", a)
	}
	if f := a[1].From; len(f) != 2 || f[0].Protocol != "icmp" || f[1].Port != 22 || f[1].Address.String() != "192.0.2.1" {
		t.Errorf("%+v", f)
	}
	if a := arrivals(nil, nil, now); a == nil || len(a) != 0 {
		t.Errorf("%+v", a)
	}
}

func TestReadExtra(t *testing.T) {
	// The WAN's own address must never be among them: they get deleted.
	got := readExtra([]byte(`[{"ifname":"wan1","addr_info":[{},{"family":"inet","local":"203.0.113.41","prefixlen":32,"scope":"link","protocol":"0x54","label":"wan1"},{"family":"inet","local":"203.0.113.40","prefixlen":32,"scope":"global","label":"wan1"},{"family":"inet","local":"192.0.2.1","prefixlen":24,"protocol":"kernel_lo"}]}]`))
	if len(got) != 1 || !got[netip.MustParsePrefix("203.0.113.41/32")] {
		t.Error(got)
	}
}
