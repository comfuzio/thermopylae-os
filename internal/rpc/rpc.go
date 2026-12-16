// Package rpc carries one JSON request and one JSON answer over a Unix socket
// that only root can open. SPDX-License-Identifier: AGPL-3.0-or-later
package rpc

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"time"
)

const (
	Netd  = "/run/thermopylae/netd.sock"
	Guard = "/run/thermopylae/guard.sock"
)

type request struct {
	Op   string          `json:"op"`
	Args json.RawMessage `json:"args,omitempty"`
}

type response struct {
	Error string          `json:"error,omitempty"`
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

func Serve(l net.Listener, h Handler) error {
	for {
		c, err := l.Accept()
		if err != nil {
			return err
		}
		go func() {
			defer c.Close()
			c.SetReadDeadline(time.Now().Add(10 * time.Second))
			var q request
			if err := json.NewDecoder(c).Decode(&q); err != nil {
				return
			}
			var r response
			data, err := h(q.Op, func(v any) error { return json.Unmarshal(q.Args, v) })
			if err != nil {
				r.Error = err.Error()
			} else if r.Data, err = json.Marshal(data); err != nil {
				r.Error = err.Error()
			}
			if err := json.NewEncoder(c).Encode(r); err != nil {
				log.Printf("answer to %s: %v", q.Op, err)
			}
		}()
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
	a, err := json.Marshal(args)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(c).Encode(request{op, a}); err != nil {
		return err
	}
	var r response
	if err := json.NewDecoder(c).Decode(&r); err != nil {
		return fmt.Errorf("%s: no answer to %s: %w", filepath.Base(path), op, err)
	}
	if r.Error != "" {
		return errors.New(r.Error)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(r.Data, out)
}
