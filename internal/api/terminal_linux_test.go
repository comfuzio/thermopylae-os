package api

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/terminal"
)

type guest struct {
	t      *testing.T
	server *httptest.Server
	cookie string
}

func (b *guest) do(ctx context.Context, method, path, body, last string) *http.Response {
	b.t.Helper()
	r, _ := http.NewRequestWithContext(ctx, method, b.server.URL+path, strings.NewReader(body))
	r.Header.Set("Cookie", b.cookie)
	r.Header.Set("Last-Event-ID", last)
	a, err := b.server.Client().Do(r)
	if err != nil {
		b.t.Fatal(err)
	}
	return a
}

func (b *guest) status(method, path, body string) int {
	b.t.Helper()
	a := b.do(b.t.Context(), method, path, body, "")
	a.Body.Close()
	return a.StatusCode
}

func (b *guest) open() string {
	b.t.Helper()
	a := b.do(b.t.Context(), "POST", "/api/terminal", `{"cols":80,"rows":24}`, "")
	defer a.Body.Close()
	var x struct{ ID string }
	if json.NewDecoder(a.Body).Decode(&x); a.StatusCode != 200 || x.ID == "" {
		b.t.Fatalf("not opened: %s", a.Status)
	}
	return x.ID
}

// until reads the stream until text or the end comes. It returns the output,
// the number of the last event, and the reason at the end.
func (b *guest) until(id, last, text string) (out, number, why string) {
	b.t.Helper()
	ctx, cancel := context.WithTimeout(b.t.Context(), 10*time.Second)
	defer cancel()
	a := b.do(ctx, "GET", "/api/terminal/"+id, "", last)
	defer a.Body.Close()
	event, seen := "", 0
	for in := bufio.NewScanner(a.Body); in.Scan(); {
		name, v, _ := strings.Cut(in.Text(), ": ")
		switch {
		case name == "id":
			number = v
		case name == "event":
			event = v
		case name == "data" && event == "end":
			return out, number, v
		case name == "data":
			d, _ := base64.StdEncoding.DecodeString(v)
			if out += string(d); strings.Contains(out, text) && text != "" {
				return out, number, ""
			}
			if len(out)-seen > 64<<10 { // as the web interface does
				seen = len(out)
				b.status("POST", "/api/terminal/"+id, `{"seen":`+number+`}`)
			}
		}
	}
	b.t.Fatalf("the stream ended after %q", out)
	return
}

func keys(s string) string { b, _ := json.Marshal(terminal.Input{Data: []byte(s)}); return string(b) }

// wire is a connection as on the router. net.Pipe has no buffer: there, a side
// that writes waits until the other has read everything, also the last newline.
func wire(t *testing.T) (net.Conn, net.Conn) {
	t.Helper()
	l, err := net.Listen("unix", filepath.Join(t.TempDir(), "s"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	b, err := net.Dial("unix", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	a, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	return a, b
}

func withTerminal(t *testing.T) (*Server, func() *guest) {
	f := &router{}
	s := New(nil)
	s.Call = f.call
	g := terminal.Guard{
		Allowed: func() error { return nil },
		Check: func(user, pass string) error {
			if user != "admin" || pass != "pass for admin" {
				return errors.New("no")
			}
			return nil
		},
		Opened: func(string, string) error { return nil },
		Shell:  func(string) *exec.Cmd { return exec.Command("sh") },
		Idle:   time.Minute, Every: time.Second,
	}
	s.Shell = func(q terminal.Open) (*terminal.Client, error) {
		a, b := wire(t)
		go g.Serve(a)
		return terminal.Start(b, q)
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return s, func() *guest {
		b := &guest{t: t, server: srv}
		a := b.do(t.Context(), "POST", "/api/login", `{"user":"admin","password":"correct"}`, "")
		a.Body.Close()
		if a.StatusCode != 204 {
			t.Fatal(a.Status)
		}
		b.cookie = strings.Split(a.Header.Get("Set-Cookie"), ";")[0]
		return b
	}
}

func TestTerminal(t *testing.T) {
	s, login := withTerminal(t)
	me, other := login(), login()
	stranger := &guest{t: t, server: me.server}

	if got := stranger.status("POST", "/api/terminal", `{}`); got != 401 {
		t.Errorf("without a login: %d", got)
	}
	// Not 401: the page would think that the session has ended.
	old := login()
	s.sessions.mu.Lock()
	s.sessions.open[strings.TrimPrefix(old.cookie, cookie+"=")].pass = "too old"
	s.sessions.mu.Unlock()
	if got := old.status("POST", "/api/terminal", `{}`); got != 422 {
		t.Errorf("a login whose pass is too old: %d", got)
	}
	id := me.open()
	if got := me.status("POST", "/api/terminal/"+id, keys("echo =$((40+2))=\n")); got != 204 {
		t.Fatalf("keys: %d", got)
	}
	_, last, _ := me.until(id, "", "=42=")

	// The connection breaks. What came meanwhile is there afterwards, once.
	me.status("POST", "/api/terminal/"+id, keys("echo =$((50+2))=\n"))
	if out, _, _ := me.until(id, last, "=52="); strings.Contains(out, "=42=") {
		t.Errorf("sent twice: %q", out)
	}

	// Another session cannot use it, not even that of the same person.
	for _, b := range []*guest{other, stranger} {
		for _, m := range []string{"GET", "POST"} {
			if got := b.status(m, "/api/terminal/"+id, keys("x")); got != 404 && got != 401 {
				t.Errorf("%s by someone else: %d", m, got)
			}
		}
		b.status("DELETE", "/api/terminal/"+id, "")
	}
	if got := me.status("POST", "/api/terminal/"+id, keys("exit\n")); got != 204 {
		t.Fatalf("someone else closed it: %d", got)
	}
	if _, _, why := me.until(id, "", ""); why != `"exit"` {
		t.Errorf("the end: %q", why)
	}
	if got := me.status("GET", "/api/terminal/"+id, ""); got != 404 {
		t.Errorf("after the end: %d", got)
	}

	// Logging out closes it, and there are never too many.
	for range mostTerminals {
		id = me.open()
	}
	if got := me.status("POST", "/api/terminal", `{}`); got != 409 {
		t.Errorf("too many: %d", got)
	}
	sh := s.terminals.get(id, strings.TrimPrefix(me.cookie, cookie+"="))
	me.status("POST", "/api/logout", "")
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if !sh.ended {
		t.Error("open after logging out")
	}
}

// line is a connection under the control of the test. It takes everything, as
// a broken one does until the router notices.
type line struct {
	*httptest.ResponseRecorder
	write func(string) // called before each write
}

func (l line) Write(b []byte) (int, error) {
	if l.write != nil {
		l.write(string(b))
	}
	return l.ResponseRecorder.Write(b)
}

func (b *guest) over(l line, method, path, body, last string) line {
	l.ResponseRecorder = httptest.NewRecorder()
	r := httptest.NewRequestWithContext(b.t.Context(), method, b.server.URL+path, strings.NewReader(body))
	r.Header.Set("Cookie", b.cookie)
	r.Header.Set("Last-Event-ID", last)
	b.server.Config.Handler.ServeHTTP(l, r)
	return l
}

// Whoever has the end finds the terminal closed, however fast the next request is.
func TestTerminalAnswersAfterEnd(t *testing.T) {
	_, login := withTerminal(t)
	me := login()
	path := "/api/terminal/" + me.open()
	if got := me.status("POST", path, keys("exit\n")); got != 204 {
		t.Fatalf("keys: %d", got)
	}
	asked := false
	me.over(line{write: func(s string) {
		if asked || !strings.Contains(s, "event: end") {
			return
		}
		asked = true
		// The end is on its way at this moment.
		if got := me.over(line{}, "GET", path, "", "").Code; got != 404 {
			t.Errorf("reading after the end: %d", got)
		}
		if got := me.over(line{}, "POST", path, keys("x"), "").Code; got != 404 {
			t.Errorf("writing after the end: %d", got)
		}
	}}, "GET", path, "", "")
	if !asked {
		t.Error("no end")
	}
}

// The end goes into a broken connection. The browser gets it when it is back.
func TestTerminalEndLost(t *testing.T) {
	_, login := withTerminal(t)
	me := login()
	id := me.open()
	path := "/api/terminal/" + id
	me.status("POST", path, keys("echo =$((40+2))=\n"))
	_, last, _ := me.until(id, "", "=42=")
	typed := false
	lost := me.over(line{write: func(string) {
		if !typed { // this connection is the latest now, so the end goes to it
			typed = true
			me.over(line{}, "POST", path, keys("echo =$((50+2))=; exit\n"), "")
		}
	}}, "GET", path, "", last).Body.String()
	if !strings.Contains(lost, "event: end") {
		t.Fatalf("the broken connection did not take the end: %q", lost)
	}

	a := me.over(line{}, "GET", path, "", last)
	if n := strings.Count(a.Body.String(), "event: end"); a.Code != 200 || n != 1 {
		t.Fatalf("back after the end: %d, %d times the end", a.Code, n)
	}
	out, number, why := me.until(id, last, "")
	if !strings.Contains(out, "=52=") || strings.Contains(out, "=42=") || why != `"exit"` {
		t.Errorf("back after the end: %q, %s", out, why)
	}
	if got := me.over(line{}, "GET", path, "", number).Code; got != 404 {
		t.Errorf("a browser that has the end: %d", got)
	}
	// It is only kept for that browser, and does not count as open.
	for range mostTerminals {
		me.open()
	}

	// Without a number, nobody can tell whether it is the same browser: one gets it.
	if got := me.over(line{}, "GET", path, "", "").Code; got != 200 {
		t.Errorf("the first without a number: %d", got)
	}
	if got := me.over(line{}, "GET", path, "", "").Code; got != 404 {
		t.Errorf("the second without a number: %d", got)
	}
}

func TestTerminalForgotten(t *testing.T) {
	s, login := withTerminal(t)
	s.terminals.alone = 200 * time.Millisecond
	me := login()
	id := me.open()
	me.status("POST", "/api/terminal/"+id, keys("exit\n"))
	me.over(line{}, "GET", "/api/terminal/"+id, "", "")
	for range 200 {
		if s.terminals.get(id, strings.TrimPrefix(me.cookie, cookie+"=")) == nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Error("still there long after the end")
}

// A browser that got no output yet can come back too.
func TestTerminalNumberFromStart(t *testing.T) {
	_, login := withTerminal(t)
	me := login()
	path := "/api/terminal/" + me.open()
	first := ""
	me.status("POST", path, keys("exit\n"))
	me.over(line{write: func(s string) {
		if first == "" {
			first = s
		}
	}}, "GET", path, "", "")
	if !strings.HasPrefix(first, "id: 0\n") {
		t.Fatalf("the stream starts with %q", first)
	}
	if a := me.over(line{}, "GET", path, "", "0"); a.Code != 200 || strings.Count(a.Body.String(), "event: end") != 1 {
		t.Errorf("back after the end: %d %q", a.Code, a.Body)
	}
}

func TestTerminalMuchOutput(t *testing.T) {
	_, login := withTerminal(t)
	me := login()
	id := me.open()
	me.status("POST", "/api/terminal/"+id, keys("seq 300000; echo do''ne\n"))
	time.Sleep(300 * time.Millisecond)
	out, _, _ := me.until(id, "", "done")
	if len(out) < 2_000_000 || !strings.Contains(out, "\r\n150000\r\n150001\r\n") {
		t.Errorf("lost some of it: %d bytes", len(out))
	}
}

// Several MB can be on the way when a connection breaks. The browser confirms
// nothing here, and has read only a little each time.
func TestTerminalLostOnTheWay(t *testing.T) {
	_, login := withTerminal(t)
	me := login()
	id := me.open()
	me.status("POST", "/api/terminal/"+id, keys("seq 300000; echo do''ne\n"))
	var out strings.Builder
	last := ""
	done := func() bool { return strings.Contains(out.String()[max(0, out.Len()-100):], "done") }
	for n := 0; !done(); n++ {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		a := me.do(ctx, "GET", "/api/terminal/"+id, "", last)
		if n%10 == 0 {
			time.Sleep(200 * time.Millisecond) // the buffers fill
		}
		in, events := bufio.NewReader(a.Body), 0
		for events < 3 && !done() {
			s, err := in.ReadString('\n')
			if err != nil {
				t.Fatalf("after %d bytes: %v", out.Len(), err)
			}
			name, v, _ := strings.Cut(strings.TrimSpace(s), ": ")
			if name == "id" {
				last = v
			} else if name == "data" {
				d, _ := base64.StdEncoding.DecodeString(v)
				out.Write(d)
				events++
			}
		}
		cancel()
		a.Body.Close()
	}
	want := 1
	for s := range strings.Lines(out.String()) {
		if s = strings.TrimSpace(s); s == strconv.Itoa(want) {
			want++
		} else if _, err := strconv.Atoi(s); err == nil && want > 1 && want <= 300000 {
			t.Fatalf("%q where %d should be", s, want)
		}
	}
	if want != 300001 {
		t.Errorf("only up to %d", want-1)
	}
}

func TestTerminalAlone(t *testing.T) {
	s, login := withTerminal(t)
	s.terminals.alone = 200 * time.Millisecond
	me := login()
	id := me.open()
	for range 50 {
		if me.status("POST", "/api/terminal/"+id, `{"cols":80,"rows":24}`) == 404 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Error("still open without a browser")
}
