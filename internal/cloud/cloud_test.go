package cloud

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/netd"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

// TestVector keeps the routers and the cloud in step: the same numbers are in
// the tests of the cloud server.
func TestVector(t *testing.T) {
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, 32))
	got := base64.StdEncoding.EncodeToString(ed25519.Sign(key, signed("https://cloud.example.eu", "/v1/sync", "1800000000", []byte(`{"wait":true}`))))
	if got != "vHMdMHiTf02EyHe7coFDsSbtZzsz0EVY+3PpYxRAakvIsPATGN1guImBNtjsFlKFkeWNLsc60QJb3bE1T2XdDg==" {
		t.Error(got)
	}
}

// sky is a pretend cloud, and a pretend thermo-netd.
type sky struct {
	*testing.T
	c   *Client
	url string

	mu      sync.Mutex
	answer  func(path string, m message) (int, string)
	got     []message
	paths   []string
	report  netd.CloudReport
	order   *netd.CloudOrder
	ordered int
}

func newSky(t *testing.T) *sky {
	s := &sky{T: t, report: netd.CloudReport{Name: "gate", Version: "0.1.0", Arch: "amd64", WANs: []netd.CloudWAN{{Name: "wan1", Up: true}}}}
	s.answer = func(path string, m message) (int, string) { return 200, `{"account":"Anna"}` }
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		key, _ := base64.StdEncoding.DecodeString(r.Header.Get("Thermo-Key"))
		sig, _ := base64.StdEncoding.DecodeString(r.Header.Get("Thermo-Signature"))
		if len(key) != 32 || !ed25519.Verify(key, signed(s.url, r.URL.Path, r.Header.Get("Thermo-Time"), b), sig) {
			t.Error("a bad signature")
		}
		var m message
		json.Unmarshal(b, &m)
		s.mu.Lock()
		s.got, s.paths = append(s.got, m), append(s.paths, r.URL.Path)
		f := s.answer
		s.mu.Unlock()
		code, text := f(r.URL.Path, m)
		if code == 0 {
			<-r.Context().Done() // the long wait
			return
		}
		w.WriteHeader(code)
		io.WriteString(w, text)
	}))
	t.Cleanup(h.Close)
	s.url = h.URL
	s.c = s.client(t.TempDir())
	return s
}

func (s *sky) client(dir string) *Client {
	c := New(dir, s.url, "a boot", func(op string, args, out any) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		var v any = &s.report
		if op == "update" {
			if s.ordered++; s.order == nil {
				return &rpc.Error{Text: "not now"}
			}
			v = s.order
		}
		b, _ := json.Marshal(v)
		return json.Unmarshal(b, out)
	})
	c.Look, c.Gap, c.Retry, c.RetryMax, c.Copied = 20*time.Millisecond, 20*time.Millisecond, 5*time.Millisecond, 20*time.Millisecond, 20*time.Millisecond
	s.Cleanup(func() {
		if c.stop != nil {
			c.stop()
		}
	})
	return c
}

func (s *sky) set(f func()) { s.mu.Lock(); f(); s.mu.Unlock() }

// until waits for something to become true.
func (s *sky) until(what string, f func() bool) {
	s.Helper()
	for range 500 {
		s.mu.Lock()
		ok := f()
		s.mu.Unlock()
		if ok {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	s.Fatalf("not in time: %s", what)
}

func (s *sky) status() Status {
	v, err := s.c.Handle("status", nil)
	if err != nil {
		s.Fatal(err)
	}
	return *v.(*Status)
}

// idle answers the first requests, and then keeps them waiting.
func idle(path string, m message) (int, string) {
	if m.Wait {
		return 0, ""
	}
	return 200, `{"account":"Anna"}`
}

func TestConversation(t *testing.T) {
	s := newSky(t)
	s.answer = idle
	if err := s.c.Link(" k7qm-4xt-p9d "); err != nil {
		t.Fatal(err)
	}
	if err := s.c.Link("AAAA"); err == nil || !strings.Contains(err.Error(), "linked already") {
		t.Error(err)
	}
	s.until("a waiting request", func() bool { return len(s.got) > 0 && s.got[len(s.got)-1].Wait })
	st := s.status()
	if !st.Linked || st.Account != "Anna" || st.Contact == nil || st.Problem != "" || !strings.Contains(string(st.Sent), `"name":"gate"`) {
		t.Errorf("%+v", st)
	}
	n := 0
	s.set(func() { n = len(s.got) })
	time.Sleep(100 * time.Millisecond)
	s.until("no more requests without news", func() bool { return len(s.got) == n })

	// A connection goes down: the cloud hears it, and the wait goes on.
	s.set(func() { s.report.WANs = []netd.CloudWAN{{Name: "wan1", Up: false}} })
	s.until("the news", func() bool { return len(s.got) > n && !s.got[n].Report.WANs[0].Up })
	s.until("a waiting request again", func() bool { return s.got[len(s.got)-1].Wait })

	// Only the owner reads the file with the key.
	if i, err := os.Stat(s.c.file("link.json")); err != nil || i.Mode().Perm() != 0o600 {
		t.Error(i.Mode(), err)
	}
	u, err := s.c.Unlink()
	if err != nil || !u.Told {
		t.Error(u, err)
	}
	if st := s.status(); st.Linked || st.Account != "" || st.Sent != nil || st.Ended != "" {
		t.Errorf("%+v", st)
	}
	if _, err := os.Stat(s.c.file("link.json")); !errors.Is(err, os.ErrNotExist) {
		t.Error(err)
	}
	s.set(func() { n = len(s.got) })
	time.Sleep(60 * time.Millisecond)
	s.until("silence", func() bool { return len(s.got) == n })
}

func TestOrders(t *testing.T) {
	s := newSky(t)
	s.answer = func(path string, m message) (int, string) {
		if m.Order != nil && m.Order.State == "refused" {
			return 200, `{"account":"Anna"}`
		}
		if m.Order != nil && m.Wait {
			return 0, ""
		}
		return 200, `{"account":"Anna","order":{"id":"one","version":"0.2.0"}}`
	}
	s.order = &netd.CloudOrder{ID: "one", Version: "0.2.0", State: "working"}
	if err := s.c.Link("K7QM"); err != nil {
		t.Fatal(err)
	}
	s.until("the cloud hears that we work on it", func() bool { m := s.got[len(s.got)-1]; return m.Wait && m.Order != nil && m.Order.State == "working" })
	s.set(func() {
		s.order = &netd.CloudOrder{ID: "one", Version: "0.2.0", State: "refused", Error: "bad signature"}
	})
	s.until("and that it failed", func() bool {
		for _, m := range s.got {
			if m.Order != nil && m.Order.State == "refused" && m.Order.Error == "bad signature" {
				return true
			}
		}
		return false
	})
	// What thermo-netd does not even accept is told, too.
	s.set(func() { s.order, s.got = nil, nil })
	s.until("a refusal", func() bool {
		for _, m := range s.got {
			if m.Order != nil && m.Order.Error == "not now" {
				return true
			}
		}
		return false
	})
}

func TestTrouble(t *testing.T) {
	s := newSky(t)
	for _, c := range []struct {
		code       int
		text, want string
	}{
		{422, `{"error":"this code\u001b[31m is not valid"}`, "the cloud says: this code [31m is not valid"},
		{503, `{"error":"broken"}`, "could not be reached"},
		{200, `<html>Please log in to the hotel`, "could not be reached"},
		{302, ``, "could not be reached"},
	} {
		s.set(func() { s.answer = func(string, message) (int, string) { return c.code, c.text } })
		if err := s.c.Link("K7QM"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%d: %v", c.code, err)
		}
		if s.status().Linked {
			t.Fatal("linked")
		}
	}
	// The answer to the code gets lost, but the cloud has us.
	s.set(func() {
		s.answer = func(path string, m message) (int, string) {
			if path == "/v1/link" {
				return 502, ""
			}
			return idle(path, m)
		}
	})
	if err := s.c.Link("K7QM"); err != nil {
		t.Fatal(err)
	}
	// The cloud is down, and comes back.
	s.until("a waiting request", func() bool { return s.got[len(s.got)-1].Wait })
	s.set(func() {
		s.answer = func(string, message) (int, string) { return 500, "" }
		s.report.Name = "other" // ends the wait
	})
	s.until("a note of it", func() bool { return strings.Contains(s.status().Problem, "cannot be reached") })
	s.set(func() { s.answer = idle })
	s.until("the end of it", func() bool { return s.status().Problem == "" })
	// A cloud gone mad, that answers at once: not a flood of requests.
	s.set(func() {
		s.answer = func(string, message) (int, string) { return 200, `{"account":"Anna\n<b>"}` }
		s.report.Name = "third"
		s.got = nil
	})
	time.Sleep(200 * time.Millisecond)
	s.set(func() {
		if n := len(s.got); n < 2 || n > 60 {
			t.Errorf("%d requests in 200 ms", n)
		}
	})
	if a := s.status().Account; a != "Anna <b>" {
		t.Errorf("%q", a)
	}
	// Two routers with one key.
	s.set(func() {
		s.answer = func(string, message) (int, string) { return 200, `{"account":"Anna","copied":true}` }
	})
	s.until("a note of the copy", func() bool { return strings.Contains(s.status().Problem, "Two routers") })
	// We are not known, as after a restored backup: that is no reason to give up.
	s.set(func() { s.answer = func(string, message) (int, string) { return 404, `{"error":"not known here"}` } })
	s.until("a note of that", func() bool { return strings.Contains(s.status().Problem, "not known here") })
	if !s.status().Linked {
		t.Fatal("the link is gone")
	}
	// A new start finds the same link.
	again := s.client(s.c.Dir)
	if err := again.Load(); err != nil || !again.status.Linked || !bytes.Equal(again.link.Seed, s.c.link.Seed) || again.Idle() {
		t.Error(err)
	}
	again.stop()
	// Removed on the other side.
	s.set(func() { s.answer = func(string, message) (int, string) { return 410, `{"error":"removed"}` } })
	s.until("the end of the link", func() bool { return !s.status().Linked })
	if e := s.status().Ended; !strings.Contains(e, "removed from its account") {
		t.Error(e)
	}
	later := s.client(s.c.Dir)
	if err := later.Load(); err != nil || later.status.Linked || later.status.Ended == "" {
		t.Errorf("%v %+v", err, later.status)
	}
	later.idle = time.Now().Add(-time.Hour)
	if !later.Idle() {
		t.Error("it should end")
	}
}

func TestUnlinkWithoutCloud(t *testing.T) {
	s := newSky(t)
	s.answer = idle
	if err := s.c.Link("K7QM"); err != nil {
		t.Fatal(err)
	}
	s.set(func() { s.answer = func(string, message) (int, string) { return 500, "" } })
	if u, err := s.c.Unlink(); err != nil || u.Told {
		t.Error(u, err)
	}
	if s.status().Linked {
		t.Error("still linked")
	}
	os.WriteFile(s.c.file("link.json"), []byte("{"), 0o600)
	broken := s.client(s.c.Dir)
	if broken.Load() == nil {
		t.Error("a damaged file is no link")
	}
	if _, err := broken.Unlink(); err != nil {
		t.Error(err)
	}
	if err := broken.Load(); err != nil {
		t.Error(err)
	}
}
