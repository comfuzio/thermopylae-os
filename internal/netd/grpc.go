package netd

// Just enough gRPC and protocol buffers to talk to a program's local socket,
// with nothing but the standard library: gRPC is HTTP/2 without TLS here.

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// pb builds a protocol buffers message. Fields are written in the order they
// are added; only the types we need are here.
type pb struct{ b []byte }

func (m *pb) key(n, wire int) { m.b = binary.AppendUvarint(m.b, uint64(n)<<3|uint64(wire)) }

func (m *pb) str(n int, s string) *pb {
	m.key(n, 2)
	m.b = binary.AppendUvarint(m.b, uint64(len(s)))
	m.b = append(m.b, s...)
	return m
}

// flag writes a bool even when it is false, as an "optional" field needs.
func (m *pb) flag(n int, v bool) *pb {
	m.key(n, 0)
	if v {
		m.b = append(m.b, 1)
	} else {
		m.b = append(m.b, 0)
	}
	return m
}

func (m *pb) num(n int, v int64) *pb {
	m.key(n, 0)
	m.b = binary.AppendUvarint(m.b, uint64(v))
	return m
}

// msg is a decoded message: for each field number, its values in order.
// A value is a number (varint) or bytes (strings and messages).
type msg map[int][]any

func decode(b []byte) (msg, error) {
	m := msg{}
	for len(b) > 0 {
		k, n := binary.Uvarint(b)
		if n <= 0 {
			return nil, errors.New("bad field")
		}
		b = b[n:]
		field, wire := int(k>>3), k&7
		switch wire {
		case 0:
			v, n := binary.Uvarint(b)
			if n <= 0 {
				return nil, errors.New("bad number")
			}
			m[field], b = append(m[field], v), b[n:]
		case 2:
			l, n := binary.Uvarint(b)
			if n <= 0 || uint64(len(b)-n) < l {
				return nil, errors.New("bad length")
			}
			m[field], b = append(m[field], b[n:n+int(l)]), b[n+int(l):]
		case 1:
			if len(b) < 8 {
				return nil, errors.New("short field")
			}
			b = b[8:]
		case 5:
			if len(b) < 4 {
				return nil, errors.New("short field")
			}
			b = b[4:]
		default:
			return nil, fmt.Errorf("field %d has wire type %d", field, wire)
		}
	}
	return m, nil
}

func (m msg) last(n int) any {
	if v := m[n]; len(v) > 0 {
		return v[len(v)-1]
	}
	return nil
}

func (m msg) str(n int) string {
	b, _ := m.last(n).([]byte)
	return string(b)
}

func (m msg) flag(n int) bool {
	v, _ := m.last(n).(uint64)
	return v != 0
}

func (m msg) num(n int) int64 {
	v, _ := m.last(n).(uint64)
	return int64(v)
}

func (m msg) sub(n int) msg {
	b, _ := m.last(n).([]byte)
	s, _ := decode(b)
	if s == nil {
		s = msg{}
	}
	return s
}

func (m msg) subs(n int) []msg {
	var out []msg
	for _, v := range m[n] {
		if b, ok := v.([]byte); ok {
			if s, err := decode(b); err == nil {
				out = append(out, s)
			}
		}
	}
	return out
}

// grpcClient calls the methods of one service on a Unix socket.
type grpcClient struct {
	service string // e.g. daemon.DaemonService
	http    *http.Client
}

func newGRPC(socket, service string) *grpcClient {
	var p http.Protocols
	p.SetUnencryptedHTTP2(true)
	return &grpcClient{service: service, http: &http.Client{Transport: &http.Transport{
		Protocols: &p, DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "unix", socket)
		}}}}
}

// call sends one request and waits for one answer, at most for the time given.
func (g *grpcClient) call(ctx context.Context, method string, in *pb, wait time.Duration) (msg, error) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	if in == nil {
		in = &pb{}
	}
	body := make([]byte, 5, 5+len(in.b))
	binary.BigEndian.PutUint32(body[1:], uint32(len(in.b)))
	body = append(body, in.b...)
	q, err := http.NewRequestWithContext(ctx, "POST", "http://localhost/"+g.service+"/"+method, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	q.Header.Set("Content-Type", "application/grpc")
	q.Header.Set("TE", "trailers")
	q.Header.Set("User-Agent", "thermo-netd")
	// No Content-Length, as gRPC clients send none: NetBird passes the headers
	// of a call on to its server, where a length would be wrong.
	q.ContentLength = -1
	r, err := g.http.Do(q)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	data, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	// The status comes in the trailers, or in the headers if there is no answer.
	status, text := r.Trailer.Get("Grpc-Status"), r.Trailer.Get("Grpc-Message")
	if status == "" {
		status, text = r.Header.Get("Grpc-Status"), r.Header.Get("Grpc-Message")
	}
	if r.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", method, r.Status)
	}
	if status != "0" {
		t, _ := url.PathUnescape(text)
		return nil, &grpcError{code: status, text: strings.TrimSpace(t)}
	}
	if len(data) < 5 || data[0] != 0 || int(binary.BigEndian.Uint32(data[1:5])) != len(data)-5 {
		return nil, fmt.Errorf("%s: not one plain answer", method)
	}
	return decode(data[5:])
}

type grpcError struct{ code, text string }

func (e *grpcError) Error() string {
	if e.text == "" {
		return "gRPC status " + e.code
	}
	return e.text
}
