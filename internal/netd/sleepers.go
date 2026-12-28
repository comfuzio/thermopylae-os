package netd

import (
	"sync"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

// NetBird connects to a device only when there is something to send, and until
// then calls it idle, whether it is on or not. A ping settles it: it wakes the
// connection, and NetBird itself then says that it is connected.

const (
	askSleeper  = 5 * time.Minute // not more often than this
	askTogether = 16
)

type sleepers struct {
	mu    sync.Mutex
	asked map[string]*asked // by address
	room  chan struct{}
	// ping tells whether the device answers. Tests have their own.
	ping func(address string) bool
}

type asked struct {
	at      time.Time
	running bool
	state   string // online, offline, or idle before the first answer
}

func pingNetBird(address string) bool {
	// The first packets are lost while the connection is made.
	_, err := run("", "ping", "-n", "-q", "-c", "1", "-w", "8", "-I", config.NetBirdDev, address)
	return err == nil
}

// settle gives idle devices the state that the last ping showed, and asks again
// those whose answer is old, without waiting for it: the page comes back.
func (s *sleepers) settle(l []VPNDevice, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.asked == nil {
		s.asked, s.room = map[string]*asked{}, make(chan struct{}, askTogether)
	}
	here := map[string]bool{}
	for i := range l {
		x := &l[i]
		if x.State != "idle" {
			continue
		}
		if len(x.Addresses) == 0 {
			x.State = "offline"
			continue
		}
		address := x.Addresses[0]
		here[address] = true
		a := s.asked[address]
		if a == nil {
			a = &asked{state: "idle"}
			s.asked[address] = a
		}
		x.State = a.state
		if !a.running && now.Sub(a.at) >= askSleeper {
			a.at, a.running = now, true
			go s.ask(address, a)
		}
	}
	for address, a := range s.asked {
		if !a.running && !here[address] {
			delete(s.asked, address)
		}
	}
}

func (s *sleepers) ask(address string, a *asked) {
	s.room <- struct{}{}
	ping := s.ping
	if ping == nil {
		ping = pingNetBird
	}
	ok := ping(address)
	<-s.room
	s.mu.Lock()
	a.running, a.state = false, map[bool]string{true: "online", false: "offline"}[ok]
	s.mu.Unlock()
}
