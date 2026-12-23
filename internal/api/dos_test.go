package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

func web() fstest.MapFS {
	return fstest.MapFS{"index.html": {Data: []byte("x")}, "assets/a.js": {Data: []byte("1")}}
}

func post(h http.Handler, path, cookie, body, addr string) int {
	r := httptest.NewRequest("POST", "https://router"+path, strings.NewReader(body))
	r.RemoteAddr = addr
	if cookie != "" {
		r.Header.Set("Cookie", cookie)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code
}

// One source may not hold more than one of the scarce password-check slots at a
// time: a second login from the same address, while the first is still being
// checked, is turned away at once.
func TestOneLoginCheckPerAddress(t *testing.T) {
	gate := make(chan struct{})
	started := make(chan struct{}, 4)
	s := New(web())
	s.Call = func(_, op string, _, _ any, _ time.Duration) error {
		if op == "login" {
			started <- struct{}{}
			<-gate
		}
		return &rpc.Error{Text: "wrong"}
	}
	h := s.Handler()
	const addr = "203.0.113.9:1111"
	go post(h, "/api/login", "", `{"user":"a","password":"x"}`, addr) // enters the check, holds the slot
	<-started

	done := make(chan int, 1)
	go func() { done <- post(h, "/api/login", "", `{"user":"a","password":"x"}`, addr) }()
	select {
	case code := <-done:
		if code != http.StatusTooManyRequests {
			t.Errorf("second concurrent login from the same address: got %d, want 429", code)
		}
	case <-time.After(3 * time.Second):
		t.Error("the second login from the same address was not turned away quickly")
	}
	close(gate)
}

// Many requests that carry a body cannot all be read into memory at once: beyond
// the limit the router turns them away, instead of letting them take all its
// memory (slow bodies, or very many of them).
func TestConcurrentBodiesAreLimited(t *testing.T) {
	gate := make(chan struct{})
	inCall := make(chan struct{}, 256)
	s := New(web())
	s.Call = func(_, op string, args, _ any, _ time.Duration) error {
		if op == "login" {
			if c, ok := args.(Credentials); ok && c.Password == "right" {
				return nil
			}
			return &rpc.Error{Text: "wrong"}
		}
		inCall <- struct{}{}
		<-gate
		return nil
	}
	h := s.Handler()
	// log in for a cookie
	r := httptest.NewRequest("POST", "https://router/api/login", strings.NewReader(`{"user":"a","password":"right"}`))
	r.RemoteAddr = "203.0.113.1:1"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusNoContent {
		t.Fatal("login failed: ", w.Code)
	}
	cookie := strings.Split(w.Result().Header.Get("Set-Cookie"), ";")[0]

	const total = 128
	var shed atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < total; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if post(h, "/api/config/check", cookie, `{"config":{}}`, "203.0.113.1:2") == http.StatusServiceUnavailable {
				shed.Add(1)
			}
		}()
	}
	// wait until the pool (64) is full of parked requests
	for i := 0; i < 64; i++ {
		<-inCall
	}
	time.Sleep(300 * time.Millisecond) // let the rest be turned away
	if shed.Load() == 0 {
		t.Error("no request was turned away: the body limit is not working")
	}
	close(gate)
	wg.Wait()
}
