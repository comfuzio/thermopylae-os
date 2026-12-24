package netd

import (
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"
)

// dnsAnswer is an answer to name, with rcode and recursion available or not.
func dnsAnswer(name string, rcode byte, ra bool) []byte {
	b := []byte{0x12, 0x34, 0x81, rcode, 0, 1, 0, 0, 0, 0, 0, 0}
	if ra {
		b[3] |= 0x80
	}
	for _, l := range []string{name} {
		for len(l) > 0 {
			i := 0
			for i < len(l) && l[i] != '.' {
				i++
			}
			b = append(b, byte(i))
			b = append(b, l[:i]...)
			if i < len(l) {
				i++
			}
			l = l[i:]
		}
	}
	return append(b, 0, 0, 1, 0, 1)
}

func tapMessage(client []byte, answer []byte) []byte {
	m := new(pb)
	m.num(1, 6)
	m.key(4, 2)
	m.b = binary.AppendUvarint(m.b, uint64(len(client)))
	m.b = append(m.b, client...)
	m.key(13, 5)
	m.b = append(m.b, 1, 2, 3, 4) // a fixed32, as the times are
	m.str(14, string(answer))
	top := new(pb).str(1, "unbound").str(14, string(m.b)).num(15, 1)
	return top.b
}

func frame(b []byte) []byte { return append(binary.BigEndian.AppendUint32(nil, uint32(len(b))), b...) }

func TestDNSTap(t *testing.T) {
	router, unbound := net.Pipe()
	defer unbound.Close()
	var c counter
	done := make(chan error)
	go func() { done <- readTap(router, c.add) }()
	ready := control(fsReady, true)
	if _, err := unbound.Write(ready); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(control(fsAccept, true)))
	if _, err := io.ReadFull(unbound, got); err != nil || string(got) != string(control(fsAccept, true)) {
		t.Fatalf("no accept: %x %v", got, err)
	}
	unbound.Write(control(fsStart, true))
	pc, phone, router4 := []byte{10, 0, 10, 100}, []byte{10, 0, 10, 101}, []byte{127, 0, 0, 1}
	for _, m := range [][]byte{
		tapMessage(pc, dnsAnswer("ads.example.com", 3, false)), // blocked
		tapMessage(pc, dnsAnswer("ads.example.com", 3, false)),
		tapMessage(pc, dnsAnswer("Track.Example.net", 3, false)),
		tapMessage(pc, dnsAnswer("gone.example.org", 3, true)), // a real "no such name"
		tapMessage(phone, dnsAnswer("www.example.org", 0, true)),
		tapMessage(router4, dnsAnswer("pool.ntp.org", 0, true)), // the router's own
		{1, 2, 3},
	} {
		unbound.Write(frame(m))
	}
	unbound.Write(control(fsStop, false))
	fin := make([]byte, 12)
	if _, err := io.ReadFull(unbound, fin); err != nil || binary.BigEndian.Uint32(fin[8:]) != fsFinish {
		t.Fatalf("no finish: %x %v", fin, err)
	}
	if err := <-done; err != io.EOF {
		t.Fatal(err)
	}
	r := c.report()
	if r.Questions != 5 || r.Blocked != 3 || r.Hours[23] != (HourCount{5, 3}) || len(r.Hours) != 24 {
		t.Errorf("%+v", r)
	}
	if len(r.TopBlocked) != 2 || r.TopBlocked[0] != (NameCount{"ads.example.com", 2}) || r.TopBlocked[1].Name != "track.example.net" {
		t.Errorf("%+v", r.TopBlocked)
	}
	if len(r.TopClients) != 2 || r.TopClients[0] != (ClientCount{"10.0.10.100", 4, 3}) || r.TopClients[1] != (ClientCount{"10.0.10.101", 1, 0}) {
		t.Errorf("%+v", r.TopClients)
	}
	// An hour of the day before does not count.
	n := time.Now().Unix() / 3600
	c.hours[(n-1)%24] = hour{n: n - 25, questions: 7}
	if r := c.report(); r.Questions != 5 {
		t.Errorf("%+v", r)
	}
}
