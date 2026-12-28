package tools

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math/rand/v2"
	"net"
	"net/netip"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The route trace is our own: mtr gives up the right to choose a way out
// before it needs it, unless it may change the whole network configuration.

const (
	mostHops = 30
	rounds   = 10
)

// Hop is one router on the way.
type Hop struct {
	Address  string  `json:"address,omitempty"` // empty: it does not answer
	Name     string  `json:"name,omitempty"`
	Sent     int     `json:"sent"`
	Received int     `json:"received"`
	Avg      float64 `json:"avg"` // milliseconds
	Best     float64 `json:"best"`
	Worst    float64 `json:"worst"`
}

// path is what is known of the way.
type path struct {
	all  [mostHops]Hop
	sent map[uint16]time.Time
	end  int // hop that is the target, or says that there is no way on; 0: unknown
}

// next notes that a question is sent as far as a hop, from 1, and numbers it.
func (p *path) next(round, hop int, now time.Time) uint16 {
	n := uint16(round*mostHops + hop - 1)
	p.sent[n] = now
	p.all[hop-1].Sent++
	return n
}

// answer notes an answer. It returns the address if it is new.
func (p *path) answer(number uint16, from string, last bool, now time.Time) string {
	at, ok := p.sent[number]
	if !ok {
		return "" // not ours, or a second time
	}
	delete(p.sent, number)
	i := int(number) % mostHops
	h, ms := &p.all[i], float64(now.Sub(at).Microseconds())/1000
	h.Avg = (h.Avg*float64(h.Received) + ms) / float64(h.Received+1)
	if h.Received == 0 || ms < h.Best {
		h.Best = ms
	}
	h.Worst = max(h.Worst, ms)
	h.Received++
	if last && (p.end == 0 || i+1 < p.end) {
		p.end = i + 1
	}
	if h.Address == from {
		return ""
	}
	h.Address, h.Name = from, ""
	return from
}

// hops ends with the target, or else with the last hop that answered.
func (p *path) hops() []Hop {
	last := p.end
	for i := range p.all {
		if p.end == 0 && p.all[i].Address != "" {
			last = i + 1
		}
	}
	return append([]Hop{}, p.all[:last]...)
}

// ours is in each question, and comes back in its answer. The socket hears the
// answers to every program, and two can have the same id: the router pings, too,
// to know whether its lines work.
const ours = "thermopylae-os"

// echo is an ICMP question. The kernel adds the checksum for IPv6.
func echo(v4 bool, id, number uint16) []byte {
	b := make([]byte, 40)
	b[0] = 128
	if v4 {
		b[0] = 8
	}
	binary.BigEndian.PutUint16(b[4:], id)
	binary.BigEndian.PutUint16(b[6:], number)
	copy(b[8:], ours)
	if v4 {
		sum := uint32(0)
		for i := 0; i < len(b); i += 2 {
			sum += uint32(binary.BigEndian.Uint16(b[i:]))
		}
		sum = sum>>16 + sum&0xffff
		binary.BigEndian.PutUint16(b[2:], ^uint16(sum+sum>>16))
	}
	return b
}

// echoed reads the number of the question that an ICMP message answers. last
// is true if it comes from the target, or says that there is no way on.
func echoed(b []byte, v4 bool, id uint16) (number uint16, last, ok bool) {
	// Types: answer, too many hops, no way on, question; and the inner packet.
	reply, exceeded, unreachable, ask, protocol := byte(129), byte(3), byte(1), byte(128), 6
	inner := 40
	if v4 {
		reply, exceeded, unreachable, ask, protocol = 0, 11, 3, 8, 9
		if len(b) < 20 || int(b[0]&15)*4 > len(b) {
			return 0, false, false
		}
		b = b[int(b[0]&15)*4:] // IPv4 comes with its header
	}
	if len(b) < 8 {
		return 0, false, false
	}
	switch b[0] {
	case reply:
		if last = true; !bytes.HasPrefix(b[8:], []byte(ours)) {
			return 0, false, false
		}
	case exceeded, unreachable:
		last = b[0] == unreachable
		if b = b[8:]; len(b) < 20 {
			return 0, false, false
		}
		if v4 {
			inner = int(b[0]&15) * 4
		}
		if len(b) < inner+8 || b[protocol] != map[bool]byte{true: 1, false: 58}[v4] || b[inner] != ask {
			return 0, false, false
		}
		b = b[inner:]
	default:
		return 0, false, false
	}
	return binary.BigEndian.Uint16(b[6:]), last, binary.BigEndian.Uint16(b[4:]) == id
}

// icmp opens a socket that sends the chosen way.
func (q *Request) icmp(v4 bool) (int, error) {
	family, protocol := syscall.AF_INET6, syscall.IPPROTO_ICMPV6
	if v4 {
		family, protocol = syscall.AF_INET, syscall.IPPROTO_ICMP
	}
	fd, err := syscall.Socket(family, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC, protocol)
	if err != nil {
		return 0, err
	}
	err = syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &syscall.Timeval{Usec: 200000})
	if q.Mark > 0 {
		err = errors.Join(err, syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_MARK, q.Mark), syscall.BindToDevice(fd, q.Dev))
	}
	if err != nil {
		syscall.Close(fd)
		return 0, err
	}
	return fd, nil
}

func (j *job) trace(ctx context.Context, q *Request) error {
	a, err := j.resolve(ctx, q.Target)
	if err != nil {
		return err
	}
	v4 := a.Is4()
	fd, err := q.icmp(v4)
	if err != nil {
		return err
	}
	id := uint16(rand.Uint32())
	p := &path{sent: map[uint16]time.Time{}} // like the result, only used inside j.set
	stop := make(chan struct{})
	var reading, names sync.WaitGroup
	reading.Go(func() {
		defer syscall.Close(fd)
		b, asked := make([]byte, 2048), map[string]bool{}
		for {
			select {
			case <-stop:
				return
			default:
			}
			n, from, err := syscall.Recvfrom(fd, b, 0)
			if err != nil {
				continue // nothing for a while
			}
			now := time.Now()
			number, last, ok := echoed(b[:n], v4, id)
			if !ok {
				continue
			}
			at := ""
			switch f := from.(type) {
			case *syscall.SockaddrInet4:
				at = netip.AddrFrom4(f.Addr).String()
			case *syscall.SockaddrInet6:
				at = netip.AddrFrom16(f.Addr).String()
			}
			j.set(func(r *Result) { at = p.answer(number, at, last, now); r.Hops = p.hops() })
			if at != "" && !asked[at] && len(asked) < 60 {
				asked[at] = true
				names.Go(func() { j.named(ctx, p, at) })
			}
		}
	})
	defer func() { close(stop); reading.Wait(); names.Wait() }()
	for round := range rounds {
		began := time.Now()
		for hop := 1; hop <= mostHops && ctx.Err() == nil; hop++ {
			var number uint16
			end := 0
			j.set(func(*Result) {
				if end = p.end; end == 0 || hop <= end {
					number = p.next(round, hop, time.Now())
				}
			})
			if end > 0 && hop > end {
				break
			}
			if v4 {
				err = errors.Join(syscall.SetsockoptInt(fd, syscall.IPPROTO_IP, syscall.IP_TTL, hop),
					syscall.Sendto(fd, echo(v4, id, number), 0, &syscall.SockaddrInet4{Addr: a.As4()}))
			} else {
				err = errors.Join(syscall.SetsockoptInt(fd, syscall.IPPROTO_IPV6, syscall.IPV6_UNICAST_HOPS, hop),
					syscall.Sendto(fd, echo(v4, id, number), 0, &syscall.SockaddrInet6{Addr: a.As16()}))
			}
			if err != nil && round == 0 && hop == 1 {
				return err // there is no way at all
			}
			time.Sleep(20 * time.Millisecond)
		}
		pause := time.Second - time.Since(began) // routers answer about once a second
		if round == rounds-1 {
			pause = 2 * time.Second
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(pause):
		}
	}
	return nil
}

// named finds the name of a router on the way.
func (j *job) named(ctx context.Context, p *path, address string) {
	ctx, end := context.WithTimeout(ctx, 3*time.Second)
	defer end()
	n, err := net.DefaultResolver.LookupAddr(ctx, address)
	if err != nil || len(n) == 0 {
		return
	}
	j.set(func(r *Result) {
		for i := range p.all {
			if p.all[i].Address == address {
				p.all[i].Name = clean(strings.TrimSuffix(n[0], "."), 100)
			}
		}
		r.Hops = p.hops()
	})
}
