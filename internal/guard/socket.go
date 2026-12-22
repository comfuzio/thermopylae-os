package guard

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"time"
)

// The control socket takes one JSON request per connection and sends one JSON
// response. Its file mode decides who may arm and confirm: thermo-api reaches
// it through the socket's group. Root (the console) may confirm without the
// nonce, since being at the console is the proof the nonce stands for.

// Listen creates the control socket at path with the given file mode.
func Listen(path string, mode os.FileMode) (*net.UnixListener, error) {
	_ = os.Remove(path)
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, mode); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

// Serve answers requests on l until it is closed.
func (g *Guard) Serve(l *net.UnixListener) error {
	for {
		c, err := l.AcceptUnix()
		if errors.Is(err, net.ErrClosed) {
			return nil
		}
		if err != nil {
			return err
		}
		go g.serveConn(c)
	}
}

func (g *Guard) serveConn(c *net.UnixConn) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	uid, err := peerUID(c)
	if err != nil {
		g.logf("peer credentials: %v", err)
		return
	}
	var req Request
	dec := json.NewDecoder(bufio.NewReader(&limited{c, 64 << 10}))
	var resp Response
	if err := dec.Decode(&req); err != nil {
		resp.Error = fmt.Sprintf("bad request: %v", err)
	} else {
		resp = g.Do(req, uid == 0)
	}
	_ = json.NewEncoder(c).Encode(resp)
}

// Call sends one request to the guard at path.
func Call(path string, req Request) (Response, error) {
	var resp Response
	c, err := net.DialTimeout("unix", path, 5*time.Second)
	if err != nil {
		return resp, err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(15 * time.Second))
	if err := json.NewEncoder(c).Encode(req); err != nil {
		return resp, err
	}
	err = json.NewDecoder(c).Decode(&resp)
	return resp, err
}

type limited struct {
	c *net.UnixConn
	n int
}

func (l *limited) Read(p []byte) (int, error) {
	if l.n <= 0 {
		return 0, errors.New("request too large")
	}
	if len(p) > l.n {
		p = p[:l.n]
	}
	n, err := l.c.Read(p)
	l.n -= n
	return n, err
}
