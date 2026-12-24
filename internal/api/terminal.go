package api

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/rpc"
	"github.com/comfuzio/thermopylae-os/internal/terminal"
)

const (
	mostTerminals = 4
	keepOutput    = 256 << 10 // that the browser has not confirmed; then the shell waits
	pieces        = 32 << 10
)

// shell is one open terminal. Its output goes to the browser as events: they
// come back by themselves after a broken connection, and go on where they were.
type shell struct {
	owner  string // the session that opened it, and the only one that may use it
	client *terminal.Client
	write  sync.Mutex

	mu      sync.Mutex
	changed chan struct{} // closed at every change of what follows
	buf     []byte        // the output from start on
	start   int64
	seen    int64 // up to here, a browser said that it has it
	viewer  int   // the latest stream; older ones end
	watched bool
	since   time.Time // since when nobody watches
	ended   bool
	why     string

	// The end was sent. It may have gone into a broken connection, so the shell
	// stays for a while, but only for a browser that did not get the end.
	told    bool
	toldNew bool // to a browser that came without a Last-Event-ID
}

// size is the number of all bytes of output so far. The caller holds mu.
func (t *shell) size() int64 { return t.start + int64(len(t.buf)) }

func (t *shell) over() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.told
}

func (t *shell) notify() { close(t.changed); t.changed = make(chan struct{}) }

// confirm notes how much a browser has. Only the browser knows: what was sent
// may still be in the buffers of the network, several MB of it, and is lost if
// the connection breaks. The caller holds mu.
func (t *shell) confirm(n int64) {
	if n = min(n, t.size()); n > t.seen {
		t.seen = n
		t.notify()
	}
}

// run collects the output until the shell ends. If the browser is slow, the
// shell has to wait.
func (t *shell) run() {
	defer t.client.Close()
	for {
		o, err := t.client.Read()
		t.mu.Lock()
		if err != nil || o.End != "" {
			if !t.ended {
				t.ended, t.why = true, o.End
				t.notify()
			}
			t.mu.Unlock()
			return
		}
		if t.told { // nothing comes after the end
			t.mu.Unlock()
			return
		}
		t.buf = append(t.buf, o.Data...)
		t.notify()
		for !t.ended && t.size()-t.seen > keepOutput {
			wait := t.changed
			t.mu.Unlock()
			<-wait
			t.mu.Lock()
		}
		// Keep some of what the browser has too, for one that comes without a
		// number. Not at every read, because it copies all that is kept.
		if old := t.seen - keepOutput - t.start; old > keepOutput/2 {
			t.buf = append([]byte(nil), t.buf[old:]...)
			t.start += old
		}
		t.mu.Unlock()
	}
}

// stop ends the shell. The reason is shown in the browser, if one is there.
func (t *shell) stop(why string) {
	t.mu.Lock()
	if !t.ended {
		t.ended, t.why = true, why
		t.notify()
	}
	t.mu.Unlock()
	t.client.Close()
}

type terminals struct {
	alone time.Duration // how long a shell waits for a browser that is gone
	mu    sync.Mutex
	open  map[string]*shell
	busy  int // being opened
}

func (l *terminals) get(id, owner string) *shell {
	l.mu.Lock()
	defer l.mu.Unlock()
	if t := l.open[id]; t != nil && t.owner == owner {
		return t
	}
	return nil
}

func (l *terminals) remove(id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.open, id)
}

// closeOf ends the terminals of a session that logs out.
func (l *terminals) closeOf(owner string) {
	l.mu.Lock()
	var mine []*shell
	for _, t := range l.open {
		if t.owner == owner {
			mine = append(mine, t)
		}
	}
	l.mu.Unlock()
	for _, t := range mine {
		t.stop("")
	}
}

func (l *terminals) reserve() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := l.busy
	for _, t := range l.open {
		if !t.over() {
			n++
		}
	}
	if n >= mostTerminals {
		return false
	}
	l.busy++
	return true
}

func (s *Server) openTerminal(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Password string `json:"password"`
		terminal.Size
	}
	if !read(w, r, &q) {
		return
	}
	owner, user := s.sessions.who(r)
	if !s.terminals.reserve() {
		fail(w, http.StatusConflict, "too many terminals are open")
		return
	}
	defer func() { s.terminals.mu.Lock(); s.terminals.busy--; s.terminals.mu.Unlock() }()
	var c *terminal.Client
	tried, err := s.attempt(w, r, func() (err error) {
		c, err = s.Shell(terminal.Open{User: user, Password: q.Password, From: address(r), Size: q.Size})
		return err
	}, func(e *rpc.Error) bool { return e.Code == http.StatusUnauthorized })
	if !tried {
		return
	}
	if err != nil {
		if no := (*rpc.Error)(nil); errors.As(err, &no) && no.Code == http.StatusUnauthorized {
			// 401 would mean that the session has ended.
			log.Printf("a terminal for %s was refused", address(r))
			fail(w, http.StatusUnprocessableEntity, "wrong password")
			return
		}
		answer(w, nil, err)
		return
	}
	t := &shell{owner: owner, client: c, changed: make(chan struct{}), since: time.Now()}
	id := rand.Text()
	s.terminals.mu.Lock()
	s.terminals.open[id] = t
	s.terminals.mu.Unlock()
	if now, _ := s.sessions.who(r); now != owner {
		t.stop("") // logged out in the meantime
	}
	go t.run()
	go s.watch(id, t)
	send(w, http.StatusOK, map[string]string{"id": id})
}

// watch ends a shell that no browser looks at, and forgets it.
func (s *Server) watch(id string, t *shell) {
	tick := time.NewTicker(min(s.terminals.alone/4, 5*time.Second))
	defer tick.Stop()
	for range tick.C {
		t.mu.Lock()
		lost := !t.watched && time.Since(t.since) > s.terminals.alone
		t.mu.Unlock()
		if lost {
			t.stop("")
			s.terminals.remove(id)
			return
		}
	}
}

// readTerminal streams the output.
func (s *Server) readTerminal(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	owner, _ := s.sessions.who(r)
	t := s.terminals.get(id, owner)
	if t == nil {
		fail(w, http.StatusNotFound, "this terminal is closed")
		return
	}
	// A browser that reconnects says how much it has.
	last := r.Header.Get("Last-Event-ID")
	from, _ := strconv.ParseInt(last, 10, 64)
	out := http.NewResponseController(w)
	put := func(format string, a ...any) bool {
		out.SetWriteDeadline(time.Now().Add(15 * time.Second))
		_, err := fmt.Fprintf(w, format, a...)
		return err == nil && out.Flush() == nil
	}

	t.mu.Lock()
	// The number of the end is one higher than that of all the output.
	if t.told && (last == "" && t.toldNew || from > t.size()) {
		t.mu.Unlock()
		fail(w, http.StatusNotFound, "this terminal is closed")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	t.viewer++
	me := t.viewer
	t.watched = true
	t.confirm(from)
	from = min(max(from, t.start), t.size())
	t.notify()
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		if t.viewer == me {
			t.watched, t.since = false, time.Now()
		}
		t.mu.Unlock()
	}()

	// With a number from the beginning, a browser that comes back always has one.
	if !put("id: %d\nretry: 1000\n\n", from) {
		return
	}
	beat := time.NewTicker(15 * time.Second)
	defer beat.Stop()
	for {
		t.mu.Lock()
		if t.viewer != me {
			t.mu.Unlock()
			return
		}
		from = max(from, t.start)
		b := t.buf[from-t.start:]
		b = append([]byte(nil), b[:min(len(b), pieces)]...)
		ended, why, wait := t.ended, t.why, t.changed
		if ended && len(b) == 0 {
			if r.Context().Err() != nil {
				t.mu.Unlock()
				return
			}
			// Before it is sent: whoever has the end finds the terminal closed.
			t.told = true
			t.toldNew = t.toldNew || last == ""
		}
		t.mu.Unlock()
		if len(b) > 0 {
			from += int64(len(b))
			if !put("id: %d\nevent: data\ndata: %s\n\n", from, base64.StdEncoding.EncodeToString(b)) {
				return
			}
			continue
		}
		if ended {
			put("id: %d\nevent: end\ndata: %q\n\n", from+1, why)
			return // watch forgets the shell
		}
		select {
		case <-r.Context().Done():
			return
		case <-wait:
		case <-beat.C:
			if !put(": still here\n\n") {
				return
			}
		}
	}
}

// writeTerminal takes keys, the size of the window, and how much output arrived.
func (s *Server) writeTerminal(w http.ResponseWriter, r *http.Request) {
	var q struct {
		terminal.Input
		Seen int64 `json:"seen"`
	}
	if !read(w, r, &q) {
		return
	}
	owner, _ := s.sessions.who(r)
	t := s.terminals.get(r.PathValue("id"), owner)
	if t == nil || t.over() {
		fail(w, http.StatusNotFound, "this terminal is closed")
		return
	}
	if q.Seen > 0 {
		t.mu.Lock()
		t.confirm(q.Seen)
		t.mu.Unlock()
		if len(q.Data) == 0 && q.Size == (terminal.Size{}) { // nobody pressed a key
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	t.write.Lock()
	err := t.client.Write(q.Input)
	t.write.Unlock()
	if err != nil {
		t.stop("")
		fail(w, http.StatusNotFound, "this terminal is closed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) closeTerminal(w http.ResponseWriter, r *http.Request) {
	owner, _ := s.sessions.who(r)
	id := r.PathValue("id")
	if t := s.terminals.get(id, owner); t != nil {
		t.stop("")
		s.terminals.remove(id)
	}
	w.WriteHeader(http.StatusNoContent)
}
