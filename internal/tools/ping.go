package tools

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/netip"
	"sync"
	"syscall"
	"time"
)

// Ping is our own, like the route trace: the program of that name gives up the
// right to choose a way out before it needs it. Then it asks on the cable for
// addresses that are far away, and says that nobody answers.

const (
	pings    = 10
	pingEach = 500 * time.Millisecond
	pingWait = 2 * time.Second // for the last answer
)

// heard notes an answer to question number n, from 0. The caller holds the lock.
func (p *Ping) heard(n int, from string, took time.Duration) {
	ms := float64(took.Microseconds()) / 1000
	if p.Received == 0 || ms < p.Min {
		p.Min = ms
	}
	p.Avg = (p.Avg*float64(p.Received) + ms) / float64(p.Received+1)
	p.Max = max(p.Max, ms)
	p.Received++
	p.say("answer %d from %s after %.2f ms", n+1, from, ms)
}

func (p *Ping) say(f string, a ...any) {
	if len(p.Lines) < 100 {
		p.Lines = append(p.Lines, fmt.Sprintf(f, a...))
	}
}

// replied tells an answer of the target from a router that says there is no way.
func replied(b []byte, v4 bool) bool {
	if v4 {
		return b[int(b[0]&15)*4] == 0
	}
	return b[0] == 129
}

func (j *job) ping(ctx context.Context, q *Request) error {
	a, err := j.resolve(ctx, q.Target)
	if err != nil {
		return err
	}
	v4 := a.Is4()
	fd, err := q.icmp(v4)
	if err != nil {
		return err
	}
	var to syscall.Sockaddr = &syscall.SockaddrInet6{Addr: a.As16()}
	if v4 {
		to = &syscall.SockaddrInet4{Addr: a.As4()}
	}
	id := uint16(rand.Uint32())
	p := &Ping{Lines: []string{}}
	sent := map[uint16]time.Time{} // like the result, only used inside j.set
	j.set(func(r *Result) { r.Ping = p })
	stop, all := make(chan struct{}), make(chan struct{})
	var reading sync.WaitGroup
	reading.Go(func() {
		defer syscall.Close(fd)
		b := make([]byte, 2048)
		for done := 0; ; {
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
			if !ok || !last {
				continue
			}
			who := ""
			switch f := from.(type) {
			case *syscall.SockaddrInet4:
				who = netip.AddrFrom4(f.Addr).String()
			case *syscall.SockaddrInet6:
				who = netip.AddrFrom16(f.Addr).String()
			}
			j.set(func(*Result) {
				at, mine := sent[number]
				if !mine {
					return // a second time
				}
				delete(sent, number)
				if replied(b[:n], v4) {
					p.heard(int(number), who, now.Sub(at))
				} else {
					p.say("%s says that there is no way to question %d", who, number+1)
				}
				if done++; done == pings {
					close(all)
				}
			})
		}
	})
	defer func() { close(stop); reading.Wait() }()
	for n := range uint16(pings) {
		if n > 0 {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(pingEach):
			}
		}
		j.set(func(*Result) { sent[n] = time.Now(); p.Sent++ })
		if err := syscall.Sendto(fd, echo(v4, id, n), 0, to); err != nil {
			j.set(func(*Result) { delete(sent, n); p.say("question %d: %v", n+1, err) })
			if n == 0 { // no way out at all
				j.set(func(*Result) { p.Sent = 0 })
				return errors.New("ping: " + err.Error())
			}
		}
	}
	select {
	case <-ctx.Done():
	case <-all:
	case <-time.After(pingWait):
	}
	j.set(func(*Result) {
		for n := range uint16(pings) {
			if _, open := sent[n]; open {
				p.say("no answer to question %d", n+1)
			}
		}
	})
	return nil
}
