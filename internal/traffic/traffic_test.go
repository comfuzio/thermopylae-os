package traffic

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"testing"
	"time"
)

var a = netip.MustParseAddr

func start() (*Counter, *time.Time) {
	now := time.Unix(1_800_000_000, 0)
	c := New()
	c.now, c.began = func() time.Time { return now }, now
	c.Know(Home{
		Networks: []netip.Prefix{netip.MustParsePrefix("10.0.10.0/24"), netip.MustParsePrefix("10.0.20.0/24"), netip.MustParsePrefix("2001:db8:1::/64"), netip.MustParsePrefix("10.100.0.0/24")},
		Router:   map[netip.Addr]bool{a("10.0.10.1"): true, a("198.51.100.2"): true},
		MACs:     map[netip.Addr]string{a("10.0.10.5"): "02:00:00:00:00:05", a("2001:db8:1::5"): "02:00:00:00:00:05", a("10.0.20.7"): "02:00:00:00:00:07"},
	})
	c.Listed()
	return c, &now
}

func TestCount(t *testing.T) {
	c, _ := start()
	web := a("192.0.2.80")
	for i, x := range []Conn{
		{1, a("10.0.10.5"), web, 100, 9000},                      // a download
		{2, a("2001:db8:1::5"), a("2001:db8:ffff::1"), 10, 1000}, // the same device, IPv6
		{3, web, a("10.0.20.7"), 50, 700},                        // from the internet to a port forward
		{4, a("10.0.10.5"), a("10.0.20.7"), 1e9, 1e9},            // between your networks
		{5, a("10.0.10.5"), a("10.0.10.1"), 1e9, 1e9},            // to the router
		{6, a("198.51.100.2"), web, 1e9, 1e9},                    // the router's own
		{7, a("10.0.10.5"), a("239.1.2.3"), 1e9, 0},              // to everyone
		{8, a("10.0.10.5"), a("255.255.255.255"), 1e9, 0},
		{9, a("10.100.0.2"), web, 5, 6},      // a device of the WireGuard server: no hardware address
		{10, web, a("192.0.2.81"), 1e9, 1e9}, // nobody here
	} {
		c.Add(x, i%2 == 1) // seen while it runs, or only when it ended
	}
	u := c.Top(24*time.Hour, 10)
	want := "[{02:00:00:00:00:05 [10.0.10.5 2001:db8:1::5] 10000 110} {02:00:00:00:00:07 [10.0.20.7] 50 700} { [10.100.0.2] 6 5}]"
	if fmt.Sprint(u.Devices) != want || u.Others.Down != 0 {
		t.Errorf("%v\nwant %s", u.Devices, want)
	}
	if u = c.Top(time.Hour, 1); len(u.Devices) != 1 || u.Others.Down != 56 || u.Others.Up != 705 {
		t.Errorf("only the first: %+v", u)
	}
}

func TestOnlyWhatIsNew(t *testing.T) {
	c := New()
	h := Home{Networks: []netip.Prefix{netip.MustParsePrefix("10.0.10.0/24")}, MACs: map[netip.Addr]string{a("10.0.10.5"): "m"}}
	c.Know(h)
	x := Conn{1, a("10.0.10.5"), a("192.0.2.80"), 1000, 1000}
	down := func() (n uint64) {
		for _, d := range c.Top(time.Hour, 10).Devices {
			n += d.Down
		}
		return
	}
	c.Add(x, false)
	c.Listed()
	if down() != 0 {
		t.Error("counted what a connection carried before the start")
	}
	x.Received = 1500
	c.Add(x, false)
	c.Listed()
	if down() != 500 {
		t.Error(down())
	}
	// It is missing in the list, and only then its end is told.
	c.Know(Home{Networks: h.Networks, MACs: map[netip.Addr]string{}})
	c.Listed()
	x.Received = 1700
	c.Add(x, true)
	if down() != 700 || c.Top(time.Hour, 10).Devices[0].MAC != "m" {
		t.Errorf("the end of a connection: %d %+v", down(), c.Top(time.Hour, 10))
	}
	c.Listed()
	c.Listed()
	if len(c.conns) != 0 {
		t.Error("connections are never forgotten")
	}
	// A new one with the same number, which has carried less.
	x.Received = 10
	c.Add(x, true)
	if down() != 710 {
		t.Error(down())
	}
}

// A new device's first connections come before its hardware address is known.
func TestNewDevice(t *testing.T) {
	c, now := start()
	d, web := a("10.0.20.9"), a("192.0.2.80")
	c.Add(Conn{1, d, web, 1, 100}, true)
	*now = now.Add(step)
	c.Add(Conn{2, d, web, 1, 100}, true)
	h := c.home
	h.MACs = map[netip.Addr]string{d: "02:00:00:00:00:09"}
	c.Know(h)
	c.Know(h)
	c.Add(Conn{3, d, web, 1, 100}, true)
	if got := fmt.Sprint(c.Top(time.Hour, 10).Devices); got != "[{02:00:00:00:00:09 [10.0.20.9] 300 3}]" {
		t.Error(got)
	}
}

// A device in the WireGuard VPN has two addresses and no hardware address.
func TestTwoAddresses(t *testing.T) {
	c, _ := start()
	v4, v6, web, web6 := a("10.100.0.2"), a("fd3c:9e4b:1a07::2"), a("192.0.2.80"), a("2001:db8:ffff::80")
	h := c.home
	h.Networks = append(h.Networks, netip.MustParsePrefix("fd3c:9e4b:1a07::/64"))
	c.Know(h)
	c.Add(Conn{1, v6, web6, 1, 100}, true) // before the router knows the device
	h.Second = map[netip.Addr]netip.Addr{v6: v4}
	c.Know(h)
	c.Add(Conn{2, v6, web6, 1, 100}, true)
	if got := fmt.Sprint(c.Top(time.Hour, 10).Devices); got != "[{ [10.100.0.2 fd3c:9e4b:1a07::2] 200 2}]" {
		t.Error("only IPv6:", got)
	}
	c.Add(Conn{3, v4, web, 1, 100}, true)
	if got := fmt.Sprint(c.Top(time.Hour, 10).Devices); got != "[{ [fd3c:9e4b:1a07::2 10.100.0.2] 300 3}]" {
		t.Error("both:", got)
	}
}

func TestTimeAndLimits(t *testing.T) {
	c, now := start()
	c.Add(Conn{1, a("10.0.10.5"), a("192.0.2.80"), 0, 100}, true)
	*now = now.Add(2 * time.Hour)
	c.Add(Conn{2, a("10.0.20.7"), a("192.0.2.80"), 0, 30}, true)
	if u := c.Top(time.Hour, 10); len(u.Devices) != 1 || u.Devices[0].Down != 30 || !u.Since.Equal(now.Add(-55*time.Minute)) {
		t.Errorf("the last hour: %+v", u)
	}
	if u := c.Top(24*time.Hour, 10); len(u.Devices) != 2 || !u.Since.Equal(c.began) {
		t.Errorf("the day: %+v", u)
	}
	*now = now.Add(23 * time.Hour)
	if u := c.Top(24*time.Hour, 10); len(u.Devices) != 1 || u.Devices[0].Down != 30 {
		t.Errorf("a day later: %+v", u)
	}
	*now = now.Add(100 * time.Hour)
	if u := c.Top(24*time.Hour, 10); len(u.Devices) != 0 || len(c.names) != 0 {
		t.Errorf("after days: %+v, %d names", u, len(c.names))
	}
	for i := range 100_000 { // a device that changes its address all the time
		c.Add(Conn{uint64(i), netip.AddrFrom16([16]byte{0x20, 1, 0xd, 0xb8, 0, 1, 10: byte(i >> 16), 11: byte(i >> 8), 12: byte(i)}), a("192.0.2.80"), 0, 1}, true)
	}
	u := c.Top(time.Hour, 10)
	if len(c.names) > maxDevices || len(u.Devices) != 10 || u.Others.Down != 100_000-10 {
		t.Errorf("%d names, %d devices, others %d", len(c.names), len(u.Devices), u.Others.Down)
	}
}

func attr(kind uint16, parts ...[]byte) []byte {
	var v []byte
	for _, p := range parts {
		v = append(v, p...)
	}
	b := binary.NativeEndian.AppendUint16(nil, uint16(4+len(v)))
	b = append(binary.NativeEndian.AppendUint16(b, kind), v...)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

func message(from, answer string) []byte {
	const nested = 0x8000
	num := func(n uint64) []byte { return binary.BigEndian.AppendUint64(nil, n) }
	tuple := func(kind uint16, src string, port uint16) []byte {
		x := a(src)
		k := uint16(1)
		if x.Is6() {
			k = 3
		}
		return attr(kind|nested, attr(1|nested, attr(k, x.AsSlice()), attr(k+1, x.AsSlice())), attr(2|nested, attr(1, []byte{6}), attr(2, binary.BigEndian.AppendUint16(nil, port))))
	}
	b := append([]byte{2, 0, 0, 0}, tuple(1, from, 4000)...)
	b = append(b, tuple(2, answer, 443)...)
	b = append(b, attr(3, []byte{0, 0, 0, 8})...)
	b = append(b, attr(9|nested, attr(1, num(3)), attr(2, num(1234)))...)
	b = append(b, attr(10|nested, attr(1, num(5)), attr(2, num(5678)))...)
	return append(b, attr(12, []byte{1, 2, 3, 4})...)
}

func TestParse(t *testing.T) {
	for _, x := range [][2]string{{"10.0.10.5", "192.0.2.80"}, {"2001:db8:1::5", "2001:db8::80"}} {
		got, ok := parse(message(x[0], x[1]))
		if want := (Conn{0x0102030400000000 | 4000, a(x[0]), a(x[1]), 1234, 5678}); !ok || got != want {
			t.Errorf("%+v %v", got, ok)
		}
	}
	// Whatever is cut off, it does not crash.
	whole := message("10.0.10.5", "192.0.2.80")
	for i := range whole {
		parse(whole[:i])
	}
	if _, ok := parse(nil); ok {
		t.Error("read a connection out of nothing")
	}
}

func FuzzParse(f *testing.F) {
	f.Add(message("10.0.10.5", "192.0.2.80"))
	f.Fuzz(func(t *testing.T, b []byte) { parse(b) })
}
