// Package rpc carries one JSON request and one JSON answer over a Unix socket
// that only root can open, or the API where that is said. SPDX-License-Identifier: AGPL-3.0-or-later
package rpc

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"time"
)

const (
	Netd  = "/run/thermopylae/netd.sock"
	Guard = "/run/thermopylae/guard.sock"

	// The web interface's process may open these, but not the ones above. The
	// directory hands its group to everything created in it.
	NetdAPI   = "/run/thermopylae/api/netd.sock"
	GuardAPI  = "/run/thermopylae/api/guard.sock"
	Auth      = "/run/thermopylae/api/auth.sock" // opened by systemd
	AlertsAPI = "/run/thermopylae/api/alerts.sock"
	Terminal  = "/run/thermopylae/api/terminal.sock" // opened by systemd

	// To thermo-cloud, which systemd starts when someone asks; and from it, for
	// the little that the cloud may know and ask.
	Cloud     = "/run/thermopylae/api/cloud.sock"
	NetdCloud = "/run/thermopylae/cloud/netd.sock"

	// To thermo-assistant, which systemd starts when someone asks. It asks
	// nobody: the web interface's process hands it what the owner agreed to send.
	Assistant = "/run/thermopylae/api/assistant.sock"

	// Members of the group thermo-view may open these: the status, read only,
	// without secrets.
	NetdView  = "/run/thermopylae/view/netd.sock"
	GuardView = "/run/thermopylae/view/guard.sock"
)

// Error is what the other side refused, as opposed to a broken connection.
type Error struct {
	Text string
	Code int // an HTTP status, or 0
}

func (e *Error) Error() string { return e.Text }

type request struct {
	Op   string          `json:"op"`
	Args json.RawMessage `json:"args,omitempty"`
}

type response struct {
	Error string          `json:"error,omitempty"`
	Code  int             `json:"code,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
}

// Handler answers one operation. decode fills in the arguments.
type Handler func(op string, decode func(any) error) (any, error)

func Listen(path string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	os.Remove(path) // left over from a crash; systemd runs only one of us
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	return l, os.Chmod(path, 0o600)
}

// ServeAPI answers a less trusted process: the web interface, or members of
// thermo-view. In the background: routing must go on without it, so an error
// here is only logged.
func ServeAPI(path string, h Handler) {
	os.Remove(path)
	l, err := net.Listen("unix", path)
	if err == nil {
		err = os.Chmod(path, 0o660)
	}
	if err != nil {
		log.Printf("no socket at %s: %v", path, err)
		return
	}
	go Serve(l, h)
}

func Serve(l net.Listener, h Handler) error {
	for {
		c, err := l.Accept()
		if err != nil {
			return err
		}
		go Answer(c, h)
	}
}

// Answer handles the one request of a connection.
func Answer(c net.Conn, h Handler) {
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	var q request
	if err := json.NewDecoder(io.LimitReader(c, 4<<20)).Decode(&q); err != nil {
		return
	}
	var r response
	data, err := h(q.Op, func(v any) error { return json.Unmarshal(q.Args, v) })
	if err == nil {
		r.Data, err = encode(data)
	}
	if err != nil {
		r.Error = err.Error()
		var e *Error
		if errors.As(err, &e) {
			r.Code = e.Code
		}
	}
	if err := encoder(c).Encode(r); err != nil {
		log.Printf("answer to %s: %v", q.Op, err)
	}
}

// Call sends one request. out may be nil.
func Call(path, op string, args, out any, timeout time.Duration) error {
	c, err := net.DialTimeout("unix", path, 3*time.Second)
	if err != nil {
		return fmt.Errorf("%s does not answer: %w", filepath.Base(path), err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(timeout))
	a, err := encode(args)
	if err != nil {
		return err
	}
	if err := encoder(c).Encode(request{op, a}); err != nil {
		return err
	}
	var r response
	if err := json.NewDecoder(c).Decode(&r); err != nil {
		return fmt.Errorf("%s: no answer to %s: %w", filepath.Base(path), op, err)
	}
	if r.Error != "" {
		return &Error{r.Error, r.Code}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(r.Data, out)
}

// encoder writes < > & as they are: nothing here is HTML, and JSON that passes
// through, such as a summary for the assistant, must arrive as it was written.
func encoder(w io.Writer) *json.Encoder {
	e := json.NewEncoder(w)
	e.SetEscapeHTML(false)
	return e
}

func encode(v any) (json.RawMessage, error) {
	var b bytes.Buffer
	if err := encoder(&b).Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}
