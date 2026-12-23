package api

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

// realServer is the web interface behind a real listener, as "thermo api" runs
// it: how a server treats slow bodies cannot be seen without one. The password
// is "right"; "stuck" is a check that takes until the end of the test.
func realServer(t *testing.T) string {
	s := New(fstest.MapFS{"index.html": {Data: []byte("x")}})
	end := make(chan struct{})
	s.Call = func(_, op string, args, _ any, _ time.Duration) error {
		if op != "login" {
			return nil
		}
		switch args.(Credentials).Password {
		case "right":
			return nil
		case "stuck":
			<-end
		}
		return &rpc.Error{Text: "wrong"}
	}
	l, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	h := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second}
	go h.Serve(PerAddress(l, 64))
	t.Cleanup(func() { close(end); h.Close() })
	return fmt.Sprintf("127.0.0.1:%d", l.Addr().(*net.TCPAddr).Port)
}

// dial connects from a loopback address of its own, as another device would.
func dial(t *testing.T, server, from string) net.Conn {
	d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(from)}, Timeout: 5 * time.Second}
	c, err := d.Dial("tcp", server)
	if err != nil {
		t.Skip("no second loopback address here: ", err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// speak sends the start of a request, and returns the answer that comes within some seconds.
func speak(t *testing.T, server, from, request string, patience time.Duration) string {
	c := dial(t, server, from)
	io.WriteString(c, request)
	c.SetReadDeadline(time.Now().Add(patience))
	b := make([]byte, 4096)
	n, _ := c.Read(b)
	return string(b[:n])
}

func loginAs(password string) string {
	b := fmt.Sprintf(`{"user":"admin","password":%q}`, password)
	return fmt.Sprintf("POST /api/login HTTP/1.1\r\nHost: router\r\nContent-Length: %d\r\n\r\n%s", len(b), b)
}

const slowBody = " HTTP/1.1\r\nHost: router\r\nContent-Length: 4000\r\n%s\r\n{\"user\":\"" // and then nothing

// One device with a hundred slow requests cannot stop a login from another.
func TestSlowRequestsStopNobodyElse(t *testing.T) {
	for _, path := range []string{"POST /api/login", "POST /api/config", "POST /api/logout", "POST /", "GET /api/status", "nothing at all"} {
		server := realServer(t)
		for range 100 {
			c := dial(t, server, "127.0.0.2")
			if path != "nothing at all" {
				fmt.Fprintf(c, path+slowBody, "")
			}
		}
		time.Sleep(200 * time.Millisecond)
		if a := speak(t, server, "127.0.0.3", loginAs("right"), 3*time.Second); !strings.HasPrefix(a, "HTTP/1.1 204") {
			t.Errorf("%s: another device cannot log in: %q", path, a)
		}
	}
	// Also if the slow device is logged in, and its bodies are read.
	server := realServer(t)
	_, session, _ := strings.Cut(speak(t, server, "127.0.0.2", loginAs("right"), 3*time.Second), "Set-Cookie: ")
	session, _, _ = strings.Cut(session, ";")
	for range 100 {
		fmt.Fprintf(dial(t, server, "127.0.0.2"), "POST /api/config"+slowBody, "Cookie: "+session+"\r\n")
	}
	time.Sleep(200 * time.Millisecond)
	if a := speak(t, server, "127.0.0.3", loginAs("right"), 3*time.Second); !strings.HasPrefix(a, "HTTP/1.1 204") {
		t.Errorf("with a session: another device cannot log in: %q", a)
	}
}

// Without a session the answer comes before the body, and then the line is closed.
func TestRefusedBeforeTheBody(t *testing.T) {
	server := realServer(t)
	for _, size := range []string{"4000", "1000000"} {
		c := dial(t, server, "127.0.0.2")
		fmt.Fprintf(c, "POST /api/config HTTP/1.1\r\nHost: router\r\nContent-Length: %s\r\n\r\n{", size)
		start := time.Now()
		c.SetReadDeadline(start.Add(5 * time.Second))
		b := make([]byte, 4096)
		n, _ := c.Read(b)
		if took := time.Since(start); !strings.HasPrefix(string(b[:n]), "HTTP/1.1 401") || took > 500*time.Millisecond {
			t.Errorf("%s bytes: after %s: %q", size, took, b[:n])
		}
		if _, err := io.Copy(io.Discard, c); err != nil {
			t.Errorf("%s bytes: still connected after %s", size, time.Since(start))
		}
	}
	// A whole request, as from a page whose session has ended, gets its answer.
	if a := speak(t, server, "127.0.0.2", "POST /api/config HTTP/1.1\r\nHost: router\r\nContent-Length: 200000\r\n\r\n"+strings.Repeat("x", 200000), 3*time.Second); !strings.HasPrefix(a, "HTTP/1.1 401") {
		t.Errorf("a whole request: %q", a)
	}
}

func TestLoginBody(t *testing.T) {
	server := realServer(t)
	if a := speak(t, server, "127.0.0.2", loginAs(strings.Repeat("x", 5000)), 3*time.Second); !strings.HasPrefix(a, "HTTP/1.1 400") {
		t.Errorf("more than 4 KiB: %q", a)
	}
	if a := speak(t, server, "127.0.0.2", loginAs(strings.Repeat("x", 1000)), 3*time.Second); !strings.HasPrefix(a, "HTTP/1.1 401") {
		t.Errorf("a long password: %q", a)
	}
}

// Many addresses that guess at the same time cannot keep out one that logged in before.
func TestPlaceForKnownAddresses(t *testing.T) {
	server := realServer(t)
	if a := speak(t, server, "127.0.0.3", loginAs("right"), 3*time.Second); !strings.HasPrefix(a, "HTTP/1.1 204") {
		t.Fatalf("%q", a)
	}
	for i := range 20 {
		io.WriteString(dial(t, server, fmt.Sprintf("127.0.1.%d", i+1)), loginAs("stuck"))
	}
	time.Sleep(200 * time.Millisecond)
	if a := speak(t, server, "127.0.0.3", loginAs("right"), 3*time.Second); !strings.HasPrefix(a, "HTTP/1.1 204") {
		t.Errorf("a known address: %q", a)
	}
	if a := speak(t, server, "127.0.0.4", loginAs("right"), 7*time.Second); !strings.HasPrefix(a, "HTTP/1.1 503") {
		t.Errorf("a stranger takes the place of known ones: %q", a)
	}
}

// One address has one check at a time.
func TestOneCheckPerAddress(t *testing.T) {
	server := realServer(t)
	io.WriteString(dial(t, server, "127.0.0.2"), loginAs("stuck"))
	time.Sleep(200 * time.Millisecond)
	if a := speak(t, server, "127.0.0.2", loginAs("right"), 3*time.Second); !strings.HasPrefix(a, "HTTP/1.1 429") {
		t.Errorf("%q", a)
	}
}

// Closed connections are no longer counted.
func TestPerAddress(t *testing.T) {
	server := realServer(t)
	for range 200 {
		dial(t, server, "127.0.0.2").Close()
	}
	time.Sleep(200 * time.Millisecond)
	if a := speak(t, server, "127.0.0.2", loginAs("right"), 3*time.Second); !strings.HasPrefix(a, "HTTP/1.1 204") {
		t.Errorf("%q", a)
	}
}
