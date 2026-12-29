package tftp

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"net"
	"net/netip"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Request is what a device asked for, and what became of it.
type Request struct {
	Time    time.Time  `json:"time"`
	Address netip.Addr `json:"address"`
	File    string     `json:"file"`
	// Result: sending, sent, stopped (the device did not take all of it), missing,
	// case (only capital letters differ, see Other), refused (a name that cannot
	// be), write (it wanted to store a file), busy, failed.
	Result string `json:"result"`
	Bytes  int64  `json:"bytes,omitempty"` // that arrived
	Size   int64  `json:"size,omitempty"`
	Other  string `json:"other,omitempty"` // the file that is there
	Count  int    `json:"count"`           // how often in a row
}

const (
	opRead, opWrite, opData, opAck, opError, opOptions = 1, 2, 3, 4, 5, 6

	mostRequests = 200  // that are remembered
	mostAtOnce   = 100  // transfers
	mostEach     = 8    // of one device
	largestBlock = 1468 // fits into one packet of 1500 bytes
	largestRow   = 16   // blocks that are sent without waiting
)

// Server answers devices.
type Server struct {
	Files *os.Root
	// Patience is how long it waits for a device before it sends again.
	Patience time.Duration
	Tries    int

	mu     sync.Mutex
	log    []*Request
	active map[netip.AddrPort]bool
	news   bool
	wg     sync.WaitGroup
}

// Run is thermo-tftp.service.
func Run() error {
	b, err := os.ReadFile(WishFile)
	if err != nil {
		return err
	}
	var w Wish
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	root, err := os.OpenRoot(Dir)
	if err != nil {
		return err
	}
	defer root.Close()
	ctx := context.Background()
	if !w.Until.IsZero() {
		c, cancel := context.WithDeadline(ctx, w.Until)
		defer cancel()
		ctx = c
	}
	s := &Server{Files: root, Patience: 2 * time.Second, Tries: 6}
	if old, err := os.ReadFile(LogFile); err == nil {
		json.Unmarshal(old, &s.log) // from before a restart
		s.log = slices.DeleteFunc(s.log, func(r *Request) bool { return r == nil })
		for _, r := range s.log {
			if r.Result == "sending" {
				r.Result = "stopped"
			}
		}
	}
	var on []*net.UDPConn
	for _, a := range w.Addresses {
		c, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(a, 69)))
		if err != nil {
			return err // a network that is not there yet: systemd tries again
		}
		on = append(on, c)
	}
	done := make(chan struct{})
	go func() {
		for {
			s.save(LogFile)
			select {
			case <-done:
				return
			case <-time.After(time.Second):
			}
		}
	}()
	s.Serve(ctx, on)
	close(done)
	s.save(LogFile)
	return nil
}

// Serve answers until ctx ends, and then finishes what it is sending: a phone
// that gets half of its firmware may be broken.
func (s *Server) Serve(ctx context.Context, on []*net.UDPConn) {
	s.active = map[netip.AddrPort]bool{}
	var listeners sync.WaitGroup
	for _, c := range on {
		listeners.Go(func() { s.listen(ctx, c) })
	}
	<-ctx.Done()
	for _, c := range on {
		c.Close()
	}
	listeners.Wait()
	s.wg.Wait()
}

func (s *Server) listen(ctx context.Context, c *net.UDPConn) {
	b := make([]byte, 2048)
	here := c.LocalAddr().(*net.UDPAddr).AddrPort().Addr().Unmap()
	for {
		n, from, err := c.ReadFromUDPAddrPort(b)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			log.Print(err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		from = netip.AddrPortFrom(from.Addr().Unmap(), from.Port())
		q, ok := parse(b[:n])
		if !ok {
			continue
		}
		s.mu.Lock()
		again, each := s.active[from], 0
		for a := range s.active {
			if a.Addr() == from.Addr() {
				each++
			}
		}
		full := each >= mostEach || len(s.active) >= mostAtOnce
		if !again && !full {
			s.active[from] = true
		}
		s.mu.Unlock()
		switch {
		case again: // it asked twice, and has its answer
		case full:
			s.add(from.Addr(), q.name, "busy")
		default:
			s.wg.Go(func() {
				defer func() {
					s.mu.Lock()
					delete(s.active, from)
					s.mu.Unlock()
				}()
				s.answer(here, from, q)
			})
		}
	}
}

type question struct {
	write   bool
	name    string
	text    bool // netascii: lines end with CR LF
	options [][2]string
}

func parse(b []byte) (q question, ok bool) {
	if len(b) < 4 {
		return q, false
	}
	op := binary.BigEndian.Uint16(b)
	if op != opRead && op != opWrite || b[len(b)-1] != 0 {
		return q, false
	}
	f := strings.Split(string(b[2:len(b)-1]), "\x00")
	if len(f) < 2 {
		return q, false
	}
	q.write, q.name = op == opWrite, f[0]
	switch strings.ToLower(f[1]) {
	case "octet":
	case "netascii":
		q.text = true
	default:
		return q, false
	}
	for i := 2; i+1 < len(f) && len(q.options) < 10; i += 2 {
		q.options = append(q.options, [2]string{strings.ToLower(f[i]), f[i+1]})
	}
	return q, true
}

// clean is the name as we write it: devices put / or ./ before it, or use \.
func clean(name string) string {
	name = strings.ReplaceAll(name, `\`, "/")
	for {
		short := strings.TrimPrefix(strings.TrimPrefix(name, "/"), "./")
		if short == name {
			return name
		}
		name = short
	}
}

// shown is what a stranger sent, made safe to show.
func shown(name string) string {
	r := []rune(strings.ToValidUTF8(name, "?"))
	for i, c := range r {
		if !unicode.IsPrint(c) {
			r[i] = '?'
		}
	}
	return string(r[:min(len(r), 128)])
}

func (s *Server) add(from netip.Addr, file, result string) *Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := &Request{Time: time.Now().UTC().Truncate(time.Second), Address: from, File: shown(file), Result: result, Count: 1}
	// Devices ask for the same again and again.
	if i := slices.IndexFunc(s.log, func(o *Request) bool {
		return o.Address == from && o.File == r.File && o.Result == result && result != "sending"
	}); i >= 0 {
		r.Count += s.log[i].Count
		s.log = slices.Delete(s.log, i, i+1)
	}
	if s.log = append(s.log, r); len(s.log) > mostRequests {
		s.log = slices.Delete(s.log, 0, len(s.log)-mostRequests)
	}
	s.news = true
	return r
}

func (s *Server) change(r *Request, f func(*Request)) {
	s.mu.Lock()
	f(r)
	s.news = true
	s.mu.Unlock()
}

// Requests returns what was asked, the newest first.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Request{}
	for _, r := range slices.Backward(s.log) {
		out = append(out, *r)
	}
	return out
}

func (s *Server) save(to string) {
	s.mu.Lock()
	news := s.news
	s.news = false
	b, err := json.Marshal(s.log)
	s.mu.Unlock()
	if !news {
		return
	}
	if err = cmp.Or(err, os.WriteFile(to+".new", b, 0o640)); err == nil {
		err = os.Rename(to+".new", to)
	}
	if err != nil {
		log.Print(err)
	}
}

func packet(op uint16, n uint16, rest string) []byte {
	b := binary.BigEndian.AppendUint16(nil, op)
	return append(binary.BigEndian.AppendUint16(b, n), rest...)
}

// answer handles one request, from a port of its own, as TFTP wants it.
func (s *Server) answer(here netip.Addr, to netip.AddrPort, q question) {
	c, err := net.DialUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(here, 0)), net.UDPAddrFromAddrPort(to))
	if err != nil {
		log.Print(err)
		return
	}
	defer c.Close()
	name := clean(q.name)
	no := func(code uint16, result, text, other string) {
		r := s.add(to.Addr(), name, result) // before the answer, so that whoever has that finds it in the list
		s.change(r, func(r *Request) { r.Other = other })
		c.Write(packet(opError, code, text+"\x00"))
	}
	if q.write {
		no(2, "write", "this server only gives out files", "")
		return
	}
	if CheckName(name) != nil {
		no(2, "refused", "not a name of a file here", "")
		return
	}
	f, size, err := s.open(name)
	if errors.Is(err, fs.ErrNotExist) {
		if other := s.similar(name); other != "" {
			no(1, "case", "file not found", other)
		} else {
			no(1, "missing", "file not found", "")
		}
		return
	}
	if err != nil {
		log.Printf("%s: %v", shown(name), err)
		no(0, "failed", "the file cannot be read", "")
		return
	}
	defer f.Close()
	r := s.add(to.Addr(), name, "sending")
	s.change(r, func(r *Request) { r.Size = size })
	result := s.send(c, f, size, q, func(n int64) { s.change(r, func(r *Request) { r.Bytes = min(n, size) }) })
	s.change(r, func(r *Request) { r.Result = result })
}

func (s *Server) open(name string) (*os.File, int64, error) {
	f, err := s.Files.Open(name)
	if err != nil {
		return nil, 0, err
	}
	i, err := f.Stat()
	if err == nil && !i.Mode().IsRegular() {
		err = fs.ErrNotExist // a folder
	}
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, i.Size(), nil
}

// similar finds a file whose name differs only in capital letters, or in its folder.
func (s *Server) similar(name string) string {
	all, _ := list(s.Files)
	for _, f := range all {
		if strings.EqualFold(f.Name, name) {
			return f.Name
		}
	}
	for _, f := range all {
		if strings.EqualFold(path.Base(f.Name), path.Base(name)) {
			return f.Name
		}
	}
	return ""
}

// netascii gives lines the ends that TFTP has for text.
type netascii struct {
	r    *bufio.Reader
	next []byte
}

func (t *netascii) Read(b []byte) (n int, err error) {
	for n < len(b) {
		if len(t.next) > 0 {
			b[n], t.next = t.next[0], t.next[1:]
			n++
			continue
		}
		c, err := t.r.ReadByte()
		if err != nil {
			return n, err
		}
		switch c {
		case '\n':
			t.next = []byte("\r\n")
		case '\r':
			t.next = []byte("\r\x00")
		default:
			t.next = []byte{c}
		}
	}
	return n, nil
}

// send sends a file, and says how it ended.
func (s *Server) send(c *net.UDPConn, f io.Reader, size int64, q question, progress func(int64)) string {
	block, row, patience := 512, 1, s.Patience
	if q.text {
		f = &netascii{r: bufio.NewReader(f)}
	}
	var agreed bytes.Buffer
	for _, o := range q.options {
		n, err := strconv.Atoi(o[1])
		if err != nil {
			continue
		}
		switch {
		case o[0] == "blksize" && n >= 8:
			block = min(n, largestBlock)
			n = block
		case o[0] == "windowsize" && n >= 1:
			row = min(n, largestRow)
			n = row
		case o[0] == "timeout" && n >= 1 && n <= 255:
			patience = min(time.Duration(n)*time.Second, 10*time.Second)
		case o[0] == "tsize" && !q.text:
			n = int(size)
		default:
			continue
		}
		agreed.WriteString(o[0] + "\x00" + strconv.Itoa(n) + "\x00")
	}
	in := make([]byte, 600)
	// wait returns the number of the block that arrived.
	wait := func(until time.Time) (n uint16, answer, over bool) {
		for {
			c.SetReadDeadline(until)
			l, err := c.Read(in)
			var slow net.Error
			switch {
			case errors.As(err, &slow) && slow.Timeout():
				return 0, false, false
			case err != nil:
				return 0, false, true // nobody listens there any more
			case l >= 4 && binary.BigEndian.Uint16(in) == opAck:
				return binary.BigEndian.Uint16(in[2:]), true, false
			case l >= 2 && binary.BigEndian.Uint16(in) == opError:
				return 0, false, true
			}
		}
	}
	if agreed.Len() > 0 {
		hello := append(binary.BigEndian.AppendUint16(nil, opOptions), agreed.Bytes()...)
		for try := 0; ; try++ {
			if try == s.Tries {
				return "stopped"
			}
			c.Write(hello)
			n, answer, over := wait(time.Now().Add(patience))
			if over {
				return "stopped"
			}
			if answer && n == 0 {
				break
			}
		}
	}
	var blocks [][]byte // sent, or about to be, and not confirmed
	first, last, done, tries := uint16(1), false, int64(0), 0
	sent, again := 0, false // how many of them were sent, and whether one got lost already
	for {
		for len(blocks) < row && !last {
			b := make([]byte, 4+block)
			n, err := io.ReadFull(f, b[4:])
			if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
				log.Print(err)
				c.Write(packet(opError, 0, "the file cannot be read\x00"))
				return "failed"
			}
			binary.BigEndian.PutUint16(b, opData)
			binary.BigEndian.PutUint16(b[2:], first+uint16(len(blocks)))
			blocks, last = append(blocks, b[:4+n]), n < block
		}
		if len(blocks) == 0 {
			return "sent"
		}
		for ; sent < len(blocks); sent++ {
			c.Write(blocks[sent])
		}
		until := time.Now().Add(patience)
		for {
			n, answer, over := wait(until)
			if over {
				return "stopped"
			}
			if !answer {
				if tries++; tries >= s.Tries {
					return "stopped"
				}
				sent = 0
				break
			}
			got := int(n - first + 1) // of the blocks here; the numbers start again after 65535
			if n-first+1 == 0 && row > 1 && !again {
				sent, again = 0, true // it lost the first one of this row
				break
			}
			if got < 1 || got > len(blocks) {
				continue // an old answer, that came twice: never send twice for it
			}
			for _, b := range blocks[:got] {
				done += int64(len(b) - 4)
			}
			blocks, first, tries = blocks[got:], first+uint16(got), 0
			sent, again = 0, false // what is left of the row got lost
			progress(done)
			break
		}
	}
}
