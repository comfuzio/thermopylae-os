package netd

// Counters of DNS questions, from unbound's dnstap: a frame stream of protocol
// buffers on a local socket, one message per answer. Only what the counters
// need is read: who asked, the name, and whether a zone blocked it.
// SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/netip"
	"os"
	"os/user"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/compile"
)

type NameCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type ClientCount struct {
	Address   string `json:"address"`
	Questions int    `json:"questions"`
	Blocked   int    `json:"blocked"`
}

type HourCount struct {
	Questions int `json:"questions"`
	Blocked   int `json:"blocked"`
}

// Counts covers the last 24 hours.
type Counts struct {
	Questions  int           `json:"questions"`
	Blocked    int           `json:"blocked"`
	Hours      []HourCount   `json:"hours"` // oldest first, the last one is this hour
	TopBlocked []NameCount   `json:"top_blocked"`
	TopClients []ClientCount `json:"top_clients"`
}

// Each hour keeps this many names and clients at most; the totals count all.
const keepNames, keepClients = 5000, 1000

type hour struct {
	n                  int64 // hours since 1970
	questions, blocked int
	names              map[string]int
	clients            map[string]*[2]int // questions, blocked
}

type counter struct {
	mu    sync.Mutex
	hours [24]hour
	conns int // connections from the DNS server
}

func (c *counter) add(now time.Time, client, name string, blocked bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := now.Unix() / 3600
	h := &c.hours[n%24]
	if h.n != n {
		*h = hour{n: n, names: map[string]int{}, clients: map[string]*[2]int{}}
	}
	h.questions++
	x := h.clients[client]
	if x == nil && len(h.clients) < keepClients {
		x = new([2]int)
		h.clients[client] = x
	}
	if x != nil {
		x[0]++
	}
	if !blocked {
		return
	}
	h.blocked++
	if x != nil {
		x[1]++
	}
	if _, ok := h.names[name]; ok || len(h.names) < keepNames {
		h.names[name]++
	}
}

func (c *counter) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hours = [24]hour{}
}

func (c *counter) report() Counts {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now().Unix() / 3600
	out := Counts{Hours: make([]HourCount, 24), TopBlocked: []NameCount{}, TopClients: []ClientCount{}}
	names, clients := map[string]int{}, map[string]*ClientCount{}
	for i := range 24 {
		h := c.hours[(now-23+int64(i))%24]
		if h.n != now-23+int64(i) {
			continue
		}
		out.Hours[i] = HourCount{h.questions, h.blocked}
		out.Questions += h.questions
		out.Blocked += h.blocked
		for k, v := range h.names {
			names[k] += v
		}
		for k, v := range h.clients {
			if clients[k] == nil {
				clients[k] = &ClientCount{Address: k}
			}
			clients[k].Questions += v[0]
			clients[k].Blocked += v[1]
		}
	}
	for k, v := range names {
		out.TopBlocked = append(out.TopBlocked, NameCount{k, v})
	}
	slices.SortFunc(out.TopBlocked, func(a, b NameCount) int {
		if a.Count != b.Count {
			return b.Count - a.Count
		}
		return strings.Compare(a.Name, b.Name)
	})
	for _, v := range clients {
		out.TopClients = append(out.TopClients, *v)
	}
	slices.SortFunc(out.TopClients, func(a, b ClientCount) int {
		if a.Questions != b.Questions {
			return b.Questions - a.Questions
		}
		return strings.Compare(a.Address, b.Address)
	})
	out.TopBlocked = out.TopBlocked[:min(len(out.TopBlocked), 10)]
	out.TopClients = out.TopClients[:min(len(out.TopClients), 10)]
	return out
}

func (c *counter) connected() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conns > 0
}

// ServeDNSTap takes the reports of the DNS server, for as long as netd runs.
func (d *Daemon) ServeDNSTap() {
	os.Remove(compile.DNSTap)
	l, err := net.Listen("unix", compile.DNSTap)
	if err != nil {
		log.Printf("DNS counters: %v", err)
		return
	}
	// Only the DNS server may report.
	if g, err := user.LookupGroup("unbound"); err == nil {
		gid, _ := strconv.Atoi(g.Gid)
		os.Chown(compile.DNSTap, -1, gid)
	}
	os.Chmod(compile.DNSTap, 0o660)
	for {
		conn, err := l.Accept()
		if err != nil {
			log.Printf("DNS counters: %v", err)
			return
		}
		go func() {
			d.counts.mu.Lock()
			d.counts.conns++
			d.counts.mu.Unlock()
			if err := readTap(conn, d.counts.add); err != nil && !errors.Is(err, io.EOF) {
				log.Printf("DNS counters: %v", err)
			}
			conn.Close()
			d.counts.mu.Lock()
			d.counts.conns--
			d.counts.mu.Unlock()
		}()
	}
}

// Frame streams: a frame is its length and its data; a length of 0 starts a
// control frame, which has a length of its own, a type and fields.
const (
	fsAccept, fsStart, fsStop, fsReady, fsFinish = 1, 2, 3, 4, 5
	contentType                                  = "protobuf:dnstap.Dnstap"
)

func control(typ uint32, fields bool) []byte {
	b := binary.BigEndian.AppendUint32(nil, typ)
	if fields {
		b = binary.BigEndian.AppendUint32(b, 1) // content type
		b = binary.BigEndian.AppendUint32(b, uint32(len(contentType)))
		b = append(b, contentType...)
	}
	return append(binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, 0), uint32(len(b))), b...)
}

// readFrame returns a frame, and for a control frame its type.
func readFrame(r io.Reader) (ctl uint32, data []byte, err error) {
	var n uint32
	if err = binary.Read(r, binary.BigEndian, &n); err != nil {
		return 0, nil, err
	}
	if n == 0 {
		if err = binary.Read(r, binary.BigEndian, &n); err != nil {
			return 0, nil, err
		}
		if n < 4 || n > 512 {
			return 0, nil, errors.New("bad control frame")
		}
		b := make([]byte, n)
		if _, err = io.ReadFull(r, b); err != nil {
			return 0, nil, err
		}
		return binary.BigEndian.Uint32(b), nil, nil
	}
	if n > 1<<17 {
		return 0, nil, errors.New("frame too large")
	}
	data = make([]byte, n)
	_, err = io.ReadFull(r, data)
	return 0, data, err
}

// readTap reads one connection until it ends, and counts each answer.
func readTap(conn io.ReadWriter, add func(time.Time, string, string, bool)) error {
	r := bufio.NewReader(conn)
	for {
		ctl, data, err := readFrame(r)
		if err != nil {
			return err
		}
		switch ctl {
		case fsReady:
			if _, err := conn.Write(control(fsAccept, true)); err != nil {
				return err
			}
		case fsStop:
			conn.Write(control(fsFinish, false))
			return io.EOF
		case 0:
			if client, name, blocked, ok := answer(data); ok {
				add(time.Now(), client, name, blocked)
			}
		}
	}
}

// answer reads a dnstap message: an answer to a device, with its address, the
// name asked for, and whether a zone blocked it.
func answer(b []byte) (client, name string, blocked, ok bool) {
	top, err := decode(b)
	if err != nil {
		return
	}
	mb, _ := top.last(14).([]byte)
	m, err := decode(mb)
	if err != nil || m.num(1) != 6 { // CLIENT_RESPONSE
		return
	}
	addr, _ := m.last(4).([]byte)
	a, okAddr := netip.AddrFromSlice(addr)
	if !okAddr || a.Unmap().IsLoopback() {
		return // the router itself
	}
	msg, _ := m.last(14).([]byte)
	if len(msg) < 13 || binary.BigEndian.Uint16(msg[4:]) != 1 {
		return
	}
	var labels []string
	for i := 12; i < len(msg) && msg[i] != 0; {
		l := int(msg[i])
		if l > 63 || i+1+l > len(msg) {
			return
		}
		labels = append(labels, strings.ToLower(string(msg[i+1:i+1+l])))
		i += 1 + l
	}
	name = plainName(strings.Join(labels, "."))
	if name == "" {
		name = "."
	}
	rd, ra, rcode := msg[2]&1 != 0, msg[3]&0x80 != 0, msg[3]&15
	// Blocked answers are "no such name" without "recursion available" (rpz-signal-nxdomain-ra).
	return a.Unmap().String(), name, rcode == 3 && rd && !ra, true
}

// plainName writes a name as DNS tools do: a device may ask for one with any
// bytes in it, also such that change a terminal.
func plainName(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return s
	}
	var b strings.Builder
	for _, c := range []byte(s) {
		if c <= ' ' || c > '~' {
			fmt.Fprintf(&b, "\\%03d", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}
