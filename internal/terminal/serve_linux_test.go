package terminal

import (
	"errors"
	"net"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

func pretend() (Guard, *atomic.Bool, *atomic.Int32) {
	var off atomic.Bool
	var opened atomic.Int32
	return Guard{
		Allowed: func() error {
			if off.Load() {
				return &rpc.Error{Text: "turned off", Code: 409}
			}
			return nil
		},
		Check: func(user, pass string) error {
			if user != "admin" || pass != "correct" {
				return errors.New("no")
			}
			return nil
		},
		Opened: func(user, from string) error { opened.Add(1); return nil },
		Shell: func(string) *exec.Cmd {
			cmd := exec.Command("sh")
			cmd.Env = []string{"PATH=/usr/bin:/bin", "PS1=$ "}
			return cmd
		},
		Idle: time.Minute, Every: 20 * time.Millisecond,
	}, &off, &opened
}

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

func connect(t *testing.T, g Guard, pass string) (*Client, error) {
	t.Helper()
	a, b := wire(t)
	go g.Serve(a)
	c, err := Start(b, Open{User: "admin", Pass: pass, Size: Size{100, 30}})
	if err == nil {
		t.Cleanup(func() { c.Close() })
	}
	return c, err
}

// until reads what the shell writes until text comes, or the end.
func until(t *testing.T, c *Client, text string) (string, string) {
	t.Helper()
	c.conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	var all string
	for {
		o, err := c.Read()
		if err != nil {
			t.Fatalf("%v, after %q", err, all)
		}
		all += string(o.Data)
		if o.End != "" || text != "" && strings.Contains(all, text) {
			return all, o.End
		}
	}
}

func TestShell(t *testing.T) {
	g, _, opened := pretend()
	c, err := connect(t, g, "correct")
	if err != nil {
		t.Fatal(err)
	}
	c.Write(Input{Data: []byte("test -t 0 && stty size; echo =$((40+2))=\n")})
	if s, _ := until(t, c, "=42="); !strings.Contains(s, "30 100") {
		t.Errorf("not a terminal of the right size: %q", s)
	}
	c.Write(Input{Size: Size{70, 20}})
	c.Write(Input{Data: []byte("stty size; exit\n")})
	if s, end := until(t, c, ""); !strings.Contains(s, "20 70") || end != EndExit {
		t.Errorf("after a new size: %q, end %q", s, end)
	}
	if opened.Load() != 1 {
		t.Errorf("announced %d times", opened.Load())
	}
}

func TestNoShell(t *testing.T) {
	g, off, opened := pretend()
	started := false
	shell := g.Shell
	g.Shell = func(u string) *exec.Cmd { started = true; return shell(u) }
	var no *rpc.Error
	if _, err := connect(t, g, "wrong"); !errors.As(err, &no) || no.Code != 401 {
		t.Errorf("a wrong pass: %v", err)
	}
	off.Store(true)
	if _, err := connect(t, g, "correct"); !errors.As(err, &no) || no.Code != 409 {
		t.Errorf("turned off: %v", err)
	}
	off.Store(false)
	quiet := g
	quiet.Opened = func(string, string) error { return errors.New("no answer") }
	if _, err := connect(t, quiet, "correct"); err == nil {
		t.Error("opened without telling the administrator")
	}
	broken := g
	broken.Allowed = func() error { return errors.New("no answer") }
	if _, err := connect(t, broken, "correct"); err == nil {
		t.Error("opened without knowing whether it is allowed")
	}
	if started || opened.Load() != 0 {
		t.Error("a shell started")
	}
}

func TestEnds(t *testing.T) {
	g, off, _ := pretend()
	g.Idle = 300 * time.Millisecond
	c, err := connect(t, g, "correct")
	if err != nil {
		t.Fatal(err)
	}
	if _, end := until(t, c, ""); end != EndIdle {
		t.Errorf("nobody typed: %q", end)
	}

	g.Idle = time.Minute
	// A program that ignores the hang-up must not stay.
	if c, err = connect(t, g, "correct"); err != nil {
		t.Fatal(err)
	}
	c.Write(Input{Data: []byte("trap '' HUP TERM; sleep 4321 & echo re''ady; wait\n")})
	until(t, c, "ready")
	off.Store(true)
	if _, end := until(t, c, ""); end != EndOff {
		t.Errorf("turned off while open: %q", end)
	}
	if out, _ := exec.Command("pgrep", "-f", "^sleep 4321").Output(); len(out) > 0 {
		t.Errorf("still running: %s", out)
	}
}
