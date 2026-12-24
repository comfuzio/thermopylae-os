// Package terminal carries a shell from the router to the web interface. The
// web server has no rights and only passes bytes on. A process of its own, one
// for each terminal, checks the switch and the pass from the login, and starts
// the shell.
// SPDX-License-Identifier: AGPL-3.0-or-later
package terminal

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

// Idle is how long a terminal stays open without a key press.
const Idle = 15 * time.Minute

// Why a terminal ended, for the web interface.
const (
	EndExit = "exit" // the shell ended
	EndIdle = "idle"
	EndOff  = "off" // the administrator turned the terminal off
)

// Open is the first message.
type Open struct {
	User string `json:"user"`
	Pass string `json:"pass"` // from the login, see Passes
	From string `json:"from"` // the address of the browser, for the log
	Size
}

type Size struct {
	Cols uint16 `json:"cols,omitempty"`
	Rows uint16 `json:"rows,omitempty"`
}

func (s Size) valid() bool { return s.Cols > 0 && s.Rows > 0 && s.Cols <= 1000 && s.Rows <= 1000 }

// Input is every later message to the shell: keys, a new size, or both.
type Input struct {
	Data []byte `json:"data,omitempty"`
	Size
}

// Output is every message from the shell. The first one has neither data nor
// an error if the shell runs.
type Output struct {
	Data  []byte `json:"data,omitempty"`
	End   string `json:"end,omitempty"`
	Error string `json:"error,omitempty"`
	Code  int    `json:"code,omitempty"`
}

// messages reads JSON without letting the other side fill the memory.
type messages struct {
	limit io.LimitedReader
	dec   *json.Decoder
}

func reader(r io.Reader) *messages {
	m := &messages{limit: io.LimitedReader{R: r}}
	m.dec = json.NewDecoder(&m.limit)
	return m
}

func (m *messages) next(v any) error {
	m.limit.N = 2 << 20
	return m.dec.Decode(v)
}

// Client is the web server's end.
type Client struct {
	conn net.Conn
	in   *messages
}

// Dial asks for a shell. An *rpc.Error is a refusal; its code is 401 only if
// the pass is not valid.
func Dial(q Open) (*Client, error) {
	conn, err := net.DialTimeout("unix", rpc.Terminal, 3*time.Second)
	if err != nil {
		return nil, fmt.Errorf("the terminal does not answer: %w", err)
	}
	return Start(conn, q)
}

// Start is Dial with a connection that exists already.
func Start(conn net.Conn, q Open) (*Client, error) {
	c := &Client{conn, reader(conn)}
	conn.SetDeadline(time.Now().Add(30 * time.Second))
	var a Output
	err := json.NewEncoder(conn).Encode(q)
	if err == nil {
		err = c.in.next(&a)
	}
	if err == nil && a.Error != "" {
		err = &rpc.Error{Text: a.Error, Code: a.Code}
	}
	if err != nil {
		conn.Close()
		if errors.Is(err, io.EOF) {
			err = errors.New("the terminal ended before it started")
		}
		return nil, err
	}
	conn.SetDeadline(time.Time{})
	return c, nil
}

// Read waits for the next message from the shell.
func (c *Client) Read() (o Output, err error) { return o, c.in.next(&o) }

// Write is not safe for several goroutines at once.
func (c *Client) Write(q Input) error {
	c.conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
	return json.NewEncoder(c.conn).Encode(q)
}

func (c *Client) Close() error { return c.conn.Close() }
