package api

import (
	"crypto/rand"
	"errors"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

const (
	cookie   = "__Host-thermo"
	idle     = 12 * time.Hour
	longest  = 7 * 24 * time.Hour
	tries    = 5 // wrong passwords before an address has to wait
	maxBlock = 5 * time.Minute
	remember = 30 * 24 * time.Hour // for how long an address counts as known
)

type session struct{ opened, used time.Time }

type failures struct {
	count int
	until time.Time // no attempts before this
	last  time.Time
}

// sessions live in memory only: a restart logs everyone out.
type sessions struct {
	mu       sync.Mutex
	open     map[string]*session
	failed   map[string]*failures // by address
	busy     map[string]bool      // addresses with a password check in flight
	checking chan struct{}        // password hashing is expensive on purpose, so limit it
	// One more place, for addresses that logged in before: strangers who keep
	// guessing must not keep the owner out. Like the sessions, it is forgotten
	// when this service restarts.
	reserved chan struct{}
	known    map[string]time.Time // address, and when it logged in last
}

// place waits for one of the places for password checks. The caller gives it
// back; nil means that none became free in time.
func (s *sessions) place(addr string, patience time.Duration) chan struct{} {
	s.mu.Lock()
	reserved := s.reserved
	if time.Since(s.known[addr]) > remember {
		reserved = nil // never ready
	}
	s.mu.Unlock()
	select {
	case s.checking <- struct{}{}:
		return s.checking
	case reserved <- struct{}{}:
		return reserved
	case <-time.After(patience):
		return nil
	}
}

// begin claims the one password check an address may have in flight at a time,
// so a single source cannot tie up the scarce hashing slots with many parallel
// connections. It returns false if that address is already being checked.
func (s *sessions) begin(addr string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy[addr] {
		return false
	}
	s.busy[addr] = true
	return true
}

func (s *sessions) end(addr string) {
	s.mu.Lock()
	delete(s.busy, addr)
	s.mu.Unlock()
}

func (s *sessions) valid(r *http.Request) bool {
	c, err := r.Cookie(cookie)
	if err != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	x := s.open[c.Value]
	if x == nil {
		return false
	}
	now := time.Now()
	if now.Sub(x.used) > idle || now.Sub(x.opened) > longest {
		delete(s.open, c.Value)
		return false
	}
	x.used = now
	return true
}

func (s *sessions) create() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for t, x := range s.open {
		if now.Sub(x.used) > idle || now.Sub(x.opened) > longest {
			delete(s.open, t)
		}
	}
	t := rand.Text()
	s.open[t] = &session{now, now}
	return t
}

// wait tells how long an address has to wait before it may try again.
func (s *sessions) wait(addr string) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f := s.failed[addr]; f != nil {
		return time.Until(f.until)
	}
	return 0
}

func (s *sessions) result(addr string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for a, f := range s.failed {
		if now.Sub(f.last) > time.Hour {
			delete(s.failed, a)
		}
	}
	if ok {
		delete(s.failed, addr)
		for a, t := range s.known {
			if now.Sub(t) > remember {
				delete(s.known, a)
			}
		}
		s.known[addr] = now
		return
	}
	f := s.failed[addr]
	if f == nil {
		f = &failures{}
		s.failed[addr] = f
	}
	f.count++
	f.last = now
	if f.count >= tries {
		f.until = now.Add(min(maxBlock, 10*time.Second<<min(f.count-tries, 10)))
	}
}

// Credentials is what thermo-auth checks.
type Credentials struct {
	User     string `json:"user"`
	Password string `json:"password"`
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var q Credentials
	if !read(w, r, &q) {
		return
	}
	from := address(r)
	if s.sessions.wait(from) > 0 {
		fail(w, http.StatusTooManyRequests, "too many wrong passwords, please wait a few minutes")
		return
	}
	if !s.sessions.begin(from) {
		fail(w, http.StatusTooManyRequests, "a login from your address is already being checked, please wait")
		return
	}
	defer s.sessions.end(from)
	place := s.sessions.place(from, 5*time.Second)
	if place == nil {
		fail(w, http.StatusServiceUnavailable, "too many logins at the same time, please try again")
		return
	}
	defer func() { <-place }()
	err := s.Call(rpc.Auth, "login", q, nil, quick)
	var refused *rpc.Error
	if err != nil && !errors.As(err, &refused) {
		answer(w, nil, err)
		return
	}
	s.sessions.result(from, err == nil)
	if err != nil {
		// Not the name: people type passwords into the wrong field.
		log.Printf("login from %s failed", from)
		fail(w, http.StatusUnauthorized, "wrong user name or password")
		return
	}
	log.Printf("login from %s", from)
	setCookie(w, s.sessions.create(), int(longest.Seconds()))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookie); err == nil {
		s.sessions.mu.Lock()
		delete(s.sessions.open, c.Value)
		s.sessions.mu.Unlock()
	}
	setCookie(w, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

func setCookie(w http.ResponseWriter, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: cookie, Value: value, Path: "/", MaxAge: age,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
}
