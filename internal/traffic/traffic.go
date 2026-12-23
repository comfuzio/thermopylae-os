// Package traffic adds up how much each device exchanges with the internet,
// from the counters of the kernel's list of connections. It keeps a day, in
// memory only, and never with whom a device talks.
// SPDX-License-Identifier: AGPL-3.0-or-later
package traffic

import (
	"encoding/binary"
	"net/netip"
	"slices"
	"sync"
	"time"
)

const (
	step    = 5 * time.Minute
	buckets = 24 * 12
	// More devices than this in one step are added up without their addresses:
	// one that changes its address all the time must not fill the memory.
	maxDevices = 500
)

// Conn is a connection as the kernel lists it.
type Conn struct {
	ID       uint64
	From     netip.Addr // who started it
	Answer   netip.Addr // who answers: behind a port forward, your device
	Sent     uint64     // bytes from the one who started it
	Received uint64     // and to it
}

// Device is who used the traffic: a hardware address or, where there is none as
// in a VPN, an IP address.
type Device struct {
	MAC       string       `json:"mac,omitempty"`
	Addresses []netip.Addr `json:"addresses,omitempty"` // seen lately
	Down      uint64       `json:"down"`                // bytes to the device
	Up        uint64       `json:"up"`                  // and from it
}

type Usage struct {
	Counting bool      `json:"counting"` // false: the kernel or the counter does not count now
	Since    time.Time `json:"since"`    // counting began then, or the span
	Devices  []Device  `json:"devices"`  // most first
	Others   Device    `json:"others"`   // the rest, added up
}

// Home is what belongs to you: the networks behind the router, the router's own
// addresses, and which device has which address.
type Home struct {
	Networks []netip.Prefix
	Router   map[netip.Addr]bool
	MACs     map[netip.Addr]string
	// Second is for devices without a hardware address, as in a VPN: their IPv6
	// address, and the IPv4 one that stands for the device.
	Second map[netip.Addr]netip.Addr
}

// who is the device with this address: its hardware address if it has one.
func (h *Home) who(a netip.Addr) string {
	if m := h.MACs[a]; m != "" {
		return m
	}
	if f, ok := h.Second[a]; ok {
		return f.String()
	}
	return a.String()
}

type sum struct{ down, up uint64 }

type last struct {
	sent, received uint64
	round          int
}

type Counter struct {
	mu     sync.Mutex
	now    func() time.Time // the clock that never jumps
	began  time.Time
	ring   [buckets]map[string]*sum
	at     int64 // number of the newest step
	home   Home
	names  map[string][]netip.Addr // newest last
	conns  map[uint64]last
	round  int
	primed bool // connections that were there before are known
}

func New() *Counter {
	c := &Counter{now: time.Now, names: map[string][]netip.Addr{}, conns: map[uint64]last{}}
	c.began = c.now()
	return c
}

// Know tells the counter what is at home now. Devices that left the neighbour
// table are remembered: their last connections end later.
func (c *Counter) Know(h Home) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.home.MACs) < 10000 {
		for a, m := range c.home.MACs {
			if h.MACs[a] == "" && h.MACs != nil {
				h.MACs[a] = m
			}
		}
	}
	c.home = h
	// What a new device used before it was known is its own.
	for a := range h.MACs {
		c.join(a)
	}
	for a := range h.Second {
		c.join(a)
	}
}

// join gives what was counted for an address alone to the device that has it.
func (c *Counter) join(a netip.Addr) {
	from, to := a.String(), c.home.who(a)
	if from == to || len(c.names[from]) == 0 {
		return
	}
	for _, b := range c.ring {
		s := b[from]
		if s == nil {
			continue
		}
		delete(b, from)
		if b[to] == nil {
			b[to] = &sum{}
		}
		b[to].down += s.down
		b[to].up += s.up
	}
	delete(c.names, from)
	c.name(to, a)
}

// name remembers the address a device used last.
func (c *Counter) name(who string, a netip.Addr) {
	if f, ok := c.home.Second[a]; ok && who == f.String() && len(c.names[who]) == 0 {
		c.names[who] = []netip.Addr{f} // the name of the device is found by this one
	}
	l := c.names[who]
	if len(l) > 0 && l[len(l)-1] == a {
		return
	}
	l = append(slices.DeleteFunc(l, func(x netip.Addr) bool { return x == a }), a)
	c.names[who] = l[max(0, len(l)-8):]
}

func (c *Counter) local(a netip.Addr) bool {
	return slices.ContainsFunc(c.home.Networks, func(p netip.Prefix) bool { return p.Contains(a) })
}

// remote is an address on the internet or in a VPN, so not at home, not the
// router, and not everyone in a network.
func (c *Counter) remote(a netip.Addr) bool {
	return a.IsValid() && !c.home.Router[a] && !c.local(a) && !a.IsMulticast() && !a.IsLinkLocalUnicast() && !a.IsLoopback() && !a.IsUnspecified() && a != netip.AddrFrom4([4]byte{255, 255, 255, 255})
}

// Add counts what a connection carried since it was last seen.
func (c *Counter) Add(x Conn, ended bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	old, known := c.conns[x.ID]
	if ended {
		delete(c.conns, x.ID)
	} else {
		c.conns[x.ID] = last{x.Sent, x.Received, c.round}
	}
	if !known && !c.primed || x.Sent < old.sent || x.Received < old.received {
		return // from before we counted
	}
	sent, received := x.Sent-old.sent, x.Received-old.received
	if sent == 0 && received == 0 {
		return
	}
	switch {
	case c.home.Router[x.From] || c.home.Router[x.Answer]:
	case c.local(x.From) && c.remote(x.Answer):
		c.count(x.From, received, sent)
	case c.local(x.Answer) && c.remote(x.From):
		c.count(x.Answer, sent, received)
	}
}

func (c *Counter) count(a netip.Addr, down, up uint64) {
	b := c.bucket()
	who := c.home.who(a)
	if b[who] == nil {
		if len(b) >= maxDevices {
			who = ""
		}
		if b[who] == nil {
			b[who] = &sum{}
		}
	}
	b[who].down += down
	b[who].up += up
	if who != "" {
		c.name(who, a)
	}
}

// bucket returns the current step's, and empties those of steps nobody used.
func (c *Counter) bucket() map[string]*sum {
	n := int64(c.now().Sub(c.began) / step)
	if n > c.at {
		for i := max(c.at+1, n-buckets+1); i <= n; i++ {
			c.ring[i%buckets] = nil
		}
		c.at = n
		c.forget()
	}
	i := c.at % buckets
	if c.ring[i] == nil {
		c.ring[i] = map[string]*sum{}
	}
	return c.ring[i]
}

// forget drops the addresses of devices without traffic in the whole day.
func (c *Counter) forget() {
	for who := range c.names {
		if !slices.ContainsFunc(c.ring[:], func(b map[string]*sum) bool { return b[who] != nil }) {
			delete(c.names, who)
		}
	}
}

// Listed is called when the whole list was read. A connection that is missing
// may still be told about when it ended, so it stays for one more round.
func (c *Counter) Listed() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, l := range c.conns {
		if l.round < c.round-1 {
			delete(c.conns, id)
		}
	}
	c.round++
	c.primed = true
}

// Top returns who used the most in the last hours, at most n devices.
func (c *Counter) Top(span time.Duration, n int) Usage {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.bucket()
	steps := min(int64(span/step), buckets)
	all := map[string]*sum{}
	for i := max(0, c.at-steps+1); i <= c.at; i++ {
		for who, s := range c.ring[i%buckets] {
			if all[who] == nil {
				all[who] = &sum{}
			}
			all[who].down += s.down
			all[who].up += s.up
		}
	}
	u := Usage{Since: c.began.Add(time.Duration(max(0, c.at-steps+1)) * step), Devices: []Device{}}
	for who, s := range all {
		if who == "" {
			u.Others.Down += s.down
			u.Others.Up += s.up
			continue
		}
		d := Device{Addresses: slices.Clone(c.names[who]), Down: s.down, Up: s.up}
		if _, err := netip.ParseAddr(who); err != nil {
			d.MAC = who
		}
		u.Devices = append(u.Devices, d)
	}
	slices.SortFunc(u.Devices, func(a, b Device) int {
		if x, y := a.Down+a.Up, b.Down+b.Up; x != y {
			if x > y {
				return -1
			}
			return 1
		}
		return slices.CompareFunc(a.Addresses, b.Addresses, netip.Addr.Compare)
	})
	for _, d := range u.Devices[min(n, len(u.Devices)):] {
		u.Others.Down += d.Down
		u.Others.Up += d.Up
	}
	u.Devices = u.Devices[:min(n, len(u.Devices))]
	return u
}

// attributes walks through netlink attributes.
func attributes(b []byte, each func(kind uint16, v []byte)) {
	for len(b) >= 4 {
		n := int(binary.NativeEndian.Uint16(b))
		if n < 4 || n > len(b) {
			return
		}
		each(binary.NativeEndian.Uint16(b[2:])&0x3fff, b[4:n])
		b = b[min((n+3)&^3, len(b)):]
	}
}

// parse reads one connection from a message of the kernel (ctnetlink), after
// its header. The numbers are those of linux/netfilter/nfnetlink_conntrack.h.
func parse(b []byte) (x Conn, ok bool) {
	const header = 4 // struct nfgenmsg
	if len(b) < header {
		return x, false
	}
	source := func(v []byte) (a netip.Addr, port uint16) {
		attributes(v, func(kind uint16, v []byte) {
			switch kind {
			case 1: // CTA_TUPLE_IP
				attributes(v, func(kind uint16, v []byte) {
					if kind == 1 && len(v) == 4 || kind == 3 && len(v) == 16 { // the sender's, IPv4 or IPv6
						a, _ = netip.AddrFromSlice(v)
					}
				})
			case 2: // CTA_TUPLE_PROTO
				attributes(v, func(kind uint16, v []byte) {
					if kind == 2 && len(v) == 2 { // CTA_PROTO_SRC_PORT
						port = binary.BigEndian.Uint16(v)
					}
				})
			}
		})
		return
	}
	bytes := func(v []byte) (n uint64) {
		attributes(v, func(kind uint16, v []byte) {
			if kind == 2 && len(v) == 8 { // CTA_COUNTERS_BYTES
				n = binary.BigEndian.Uint64(v)
			}
		})
		return
	}
	attributes(b[header:], func(kind uint16, v []byte) {
		switch kind {
		case 1: // CTA_TUPLE_ORIG
			var port uint16
			x.From, port = source(v)
			x.ID |= uint64(port)
		case 2: // CTA_TUPLE_REPLY
			x.Answer, _ = source(v)
		case 9: // CTA_COUNTERS_ORIG
			x.Sent = bytes(v)
		case 10: // CTA_COUNTERS_REPLY
			x.Received = bytes(v)
		case 12: // CTA_ID
			if len(v) == 4 {
				x.ID |= uint64(binary.BigEndian.Uint32(v)) << 32
			}
		}
	})
	return x, x.From.IsValid() && x.Answer.IsValid()
}
