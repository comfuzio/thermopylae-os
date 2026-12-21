package tv

import (
	"encoding/binary"
	"io"
	"log"
	"net/netip"
	"testing"
	"time"
)

var group = netip.MustParseAddr("239.1.2.3")

// A proxy without sockets: what the kernel would be told fails, and is logged.
func fake(now *time.Time) *Proxy {
	log.SetOutput(io.Discard)
	return &Proxy{mrt: -1, join: -1, members: map[netip.Addr]map[int]time.Time{}, joined: map[netip.Addr]bool{}, routes: map[source]entry{},
		vifs: []vif{{name: "isp.3", index: 4}, {name: "br0.10", index: 5, addr: netip.MustParseAddr("10.0.10.1")}, {name: "br0.20", index: 6}},
		now:  func() time.Time { return *now }}
}

// packet is IGMP message m from 10.0.10.50, as the socket gets it.
func packet(ifindex int, m []byte) []byte {
	b := make([]byte, 4, 4+24+len(m))
	binary.NativeEndian.PutUint32(b, uint32(ifindex))
	ip := []byte{0x46, 0, 0, 0, 0, 0, 0, 0, 1, 2, 0, 0, 10, 0, 10, 50, 224, 0, 0, 22, 0x94, 4, 0, 0}
	return append(append(b, ip...), m...)
}

func v3(kind byte, sources int) []byte {
	m := []byte{0x22, 0, 0, 0, 0, 0, 0, 1, kind, 0, 0, byte(sources), 239, 1, 2, 3}
	for range sources {
		m = append(m, 10, 36, 0, 1)
	}
	return m
}

func TestReports(t *testing.T) {
	now := time.Unix(1000, 0)
	p := fake(&now)
	p.handle(packet(5, v3(4, 0))) // CHANGE_TO_EXCLUDE {}: watches
	if _, ok := p.members[group][1]; !ok || len(p.members[group]) != 1 {
		t.Fatalf("br0.10 watches: %v", p.members)
	}
	p.handle(packet(6, []byte{0x16, 0, 0, 0, 239, 1, 2, 3})) // v2 report from the other network
	p.handle(packet(4, []byte{0x16, 0, 0, 0, 239, 1, 2, 4})) // the provider's side does not count
	p.handle(packet(5, []byte{0x16, 0, 0, 0, 239, 255, 255, 250}))
	p.handle(packet(5, []byte{0x16, 0, 0, 0, 224, 0, 0, 251}))
	if len(p.members) != 1 || len(p.members[group]) != 2 {
		t.Fatalf("one group in two networks: %v", p.members)
	}
	// The kernel asks about a stream from the provider: it goes to both.
	p.unknown(0, netip.MustParseAddr("10.36.0.1"), group)
	if _, ok := p.routes[source{netip.MustParseAddr("10.36.0.1"), group}]; !ok {
		t.Fatal("the stream must get a route")
	}
	if b := mfc(source{netip.MustParseAddr("10.36.0.1"), group}, 0, []int{1, 2}); len(b) != 60 || b[10] != 0 || b[11] != 1 || b[12] != 1 || b[4] != 239 {
		t.Errorf("struct mfcctl: %v", b)
	}

	p.handle(packet(6, []byte{0x17, 0, 0, 0, 239, 1, 2, 3})) // v2 leave
	p.handle(packet(5, v3(3, 0)))                            // CHANGE_TO_INCLUDE {}: leaves
	now = now.Add(3 * time.Second)
	p.expire()
	if len(p.members) != 0 || len(p.routes) != 0 {
		t.Errorf("nobody watches: %v %v", p.members, p.routes)
	}

	p.handle(packet(5, v3(1, 1))) // MODE_IS_INCLUDE with a source: watches it
	now = now.Add(membership - time.Second)
	p.expire()
	if len(p.members[group]) != 1 {
		t.Error("still within the membership interval")
	}
	now = now.Add(2 * time.Second)
	p.expire()
	if len(p.members) != 0 {
		t.Error("a device that stopped answering queries no longer watches")
	}

	p.handle(packet(5, v3(4, 0)[:12])) // cut off: ignored, no panic
}

func TestQueryChecksum(t *testing.T) {
	m := []byte{0x11, 100, 0, 0, 0, 0, 0, 0, 2, 125, 0, 0}
	binary.BigEndian.PutUint16(m[2:], checksum(m))
	if checksum(m) != 0 {
		t.Error("a message with its checksum sums to zero")
	}
}
