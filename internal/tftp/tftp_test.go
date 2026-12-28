package tftp

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func store(t *testing.T) *Store {
	return &Store{Dir: t.TempDir(), Free: func(string) (int64, error) { return 100 << 30, nil }}
}

func names(t *testing.T, s *Store) string {
	t.Helper()
	l, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range l {
		out = append(out, f.Name)
	}
	return strings.Join(out, " ")
}

func refused(t *testing.T, err error, with string) {
	t.Helper()
	var no *Refused
	if !errors.As(err, &no) || !strings.Contains(no.Text, with) {
		t.Errorf("want a refusal with %q, got %v", with, err)
	}
}

// zeros is a large file that nobody has to keep.
type zeros struct{}

func (zeros) Read(b []byte) (int, error) { clear(b); return len(b), nil }

func TestStore(t *testing.T) {
	s := store(t)
	for _, n := range []string{"term41.default.loads", "Ringtones/bell.raw", "Ringtones/a/b.raw", "SEP001122334455.cnf.xml"} {
		if err := s.Put(n, strings.NewReader("one")); err != nil {
			t.Fatal(n, err)
		}
	}
	if err := s.Put("term41.default.loads", strings.NewReader("a second one")); err != nil {
		t.Fatal(err)
	}
	if got := names(t, s); got != "Ringtones/a/b.raw Ringtones/bell.raw SEP001122334455.cnf.xml term41.default.loads" {
		t.Error(got)
	}
	if b, _ := os.ReadFile(filepath.Join(s.Dir, "term41.default.loads")); string(b) != "a second one" {
		t.Errorf("%q", b)
	}
	for _, n := range []string{"", "/etc/passwd", "../x", "a/../../x", ".new", "a/.hidden", "a//b", "a/", `a\b`, "a\x00b", "a\nb", "1/2/3/4/5/6", strings.Repeat("x", 251), "\xff"} {
		refused(t, s.Put(n, strings.NewReader("x")), "cannot be used")
		refused(t, s.Delete(n), "cannot be used")
	}
	refused(t, s.Put("Ringtones", strings.NewReader("x")), "a folder")
	refused(t, s.Put("term41.default.loads/x", strings.NewReader("x")), "a file already")
	refused(t, s.Delete("Ringtones"), "no file")
	refused(t, s.Delete("absent"), "no file")
	if err := s.Delete("Ringtones/a/b.raw"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "Ringtones/a")); !os.IsNotExist(err) {
		t.Error("an empty folder is left")
	}
	// Another change goes on.
	s.mu.Lock()
	if err := s.Put("x", strings.NewReader("x")); err != Busy {
		t.Error(err)
	}
	s.mu.Unlock()
	if err := s.Clear(); err != nil || names(t, s) != "" {
		t.Error(err, names(t, s))
	}
}

func TestLimits(t *testing.T) {
	s := store(t)
	s.Free = func(string) (int64, error) { return reserve + 1000, nil }
	refused(t, s.Put("large", io.LimitReader(zeros{}, 1001)), "no room")
	if err := s.Put("fits", io.LimitReader(zeros{}, 1000)); err != nil {
		t.Error(err)
	}
	s.Free = func(string) (int64, error) { return reserve - 1, nil }
	refused(t, s.Put("large", strings.NewReader("x")), "no room")
	if got := names(t, s); got != "fits" {
		t.Error(got)
	}
	// The others take up all but 10 bytes. These have no content on the disk.
	s.Free = func(string) (int64, error) { return 100 << 30, nil }
	os.WriteFile(filepath.Join(s.Dir, "hole"), nil, 0o600)
	os.Truncate(filepath.Join(s.Dir, "hole"), MostAll-1000-10)
	refused(t, s.Put("more", strings.NewReader("12345678901")), "no room")
	if err := s.Put("more", strings.NewReader("1234567890")); err != nil {
		t.Error(err)
	}
}

func zipped(t *testing.T, files ...string) []byte {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for i := 0; i < len(files); i += 2 {
		f, err := w.Create(files[i])
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(f, files[i+1])
	}
	w.Close()
	return b.Bytes()
}

func TestUnzip(t *testing.T) {
	s := store(t)
	put := func(name string, b []byte) {
		t.Helper()
		if err := s.Put(name, bytes.NewReader(b)); err != nil {
			t.Fatal(err)
		}
	}
	put("fw.zip", zipped(t, "sip.loads", "1", `Ringtones\bell.raw`, "2", "__MACOSX/x", "3", ".DS_Store", "4", "English/", ""))
	if n, err := s.Unzip("fw.zip"); err != nil || n != 2 || names(t, s) != "Ringtones/bell.raw sip.loads" {
		t.Error(n, err, names(t, s))
	}
	put("sip.loads", []byte("mine"))
	good := zipped(t, "sip.loads", "theirs", "other", "12345")
	for name, x := range map[string]struct {
		b    []byte
		want string
	}{
		"leaves the folder": {zipped(t, "sip.loads", "theirs", "../../etc/x", "1"), "cannot be used"},
		"absolute":          {zipped(t, "sip.loads", "theirs", "/etc/x", "1"), "cannot be used"},
		"no zip":            {[]byte("hello"), "not a .zip"},
		"empty":             {zipped(t), "no files"},
		"twice":             {zipped(t, "sip.loads", "theirs", "sip.loads", "1"), "twice"},
		"damaged":           {bytes.Replace(good, []byte{0x2a, 0x49, 0x2d}, []byte{0x2a, 0x49, 0x2e}, 1), ""},
	} {
		if name == "damaged" {
			i := bytes.Index(good, []byte("other")) + len("other")
			b := bytes.Clone(good)
			b[i+2] ^= 0xff
			x.b, x.want = b, "damaged"
		}
		put("bad.zip", x.b)
		_, err := s.Unzip("bad.zip")
		refused(t, err, x.want)
		if b, _ := os.ReadFile(filepath.Join(s.Dir, "sip.loads")); string(b) != "mine" {
			t.Errorf("%s: a file was replaced", name)
		}
	}
	// A small one that grows.
	s.Clear()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	f, _ := w.Create("huge")
	io.Copy(f, io.LimitReader(zeros{}, 3<<20))
	w.Close()
	put("grows.zip", b.Bytes())
	s.Free = func(string) (int64, error) { return reserve + 2<<20, nil }
	_, err := s.Unzip("grows.zip")
	refused(t, err, "no room")
	if got := names(t, s); got != "grows.zip" {
		t.Error(got)
	}
	if l, _ := os.ReadDir(s.Dir); len(l) != 1 {
		t.Error("something is left behind")
	}
}

// server serves the files of a store on this computer.
func server(t *testing.T, s *Store) (*Server, netip.AddrPort, context.CancelFunc, chan struct{}) {
	root, err := os.OpenRoot(s.Dir)
	if err != nil {
		t.Fatal(err)
	}
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	x := &Server{Files: root, Patience: 60 * time.Millisecond, Tries: 40} // a busy machine may pause this test for a while
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { x.Serve(ctx, []*net.UDPConn{c}); close(done) }()
	t.Cleanup(func() { stop(); <-done; root.Close() })
	return x, c.LocalAddr().(*net.UDPAddr).AddrPort(), stop, done
}

func words(op uint16, s ...string) []byte {
	return append(binary.BigEndian.AppendUint16(nil, op), strings.Join(s, "\x00")+"\x00"...)
}

// fetch is a device. lose says which of the packets it gets are lost.
func fetch(at netip.AddrPort, lose func() bool, ask ...string) (data []byte, options string, err error) {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return nil, "", err
	}
	defer c.Close()
	c.WriteToUDPAddrPort(words(opRead, ask...), at)
	block, row, next, got := 512, 1, uint16(1), 0
	b := make([]byte, 70000)
	for {
		c.SetReadDeadline(time.Now().Add(5 * time.Second))
		n, from, err := c.ReadFromUDPAddrPort(b)
		if err != nil {
			return data, options, err
		}
		if lose != nil && lose() {
			continue
		}
		ack := func(n uint16) { c.WriteToUDPAddrPort(packet(opAck, n, ""), from) }
		switch p := b[:n]; binary.BigEndian.Uint16(p) {
		case opError:
			return data, options, fmt.Errorf("error %d", binary.BigEndian.Uint16(p[2:]))
		case opOptions:
			f := strings.Split(string(p[2:n-1]), "\x00")
			options = strings.Join(f, " ")
			for i := 0; i+1 < len(f); i += 2 {
				fmt.Sscan(f[i+1], map[string]*int{"blksize": &block, "windowsize": &row, "tsize": new(int), "timeout": new(int)}[f[i]])
			}
			ack(0)
		case opData:
			if binary.BigEndian.Uint16(p[2:]) != next {
				ack(next - 1) // what it has so far
				got = 0
				continue
			}
			data = append(data, p[4:]...)
			next++
			if got++; got == row || n-4 < block {
				ack(next - 1)
				got = 0
			}
			if n-4 < block {
				return data, options, nil
			}
		}
	}
}

func TestServe(t *testing.T) {
	s := store(t)
	want := map[string][]byte{}
	for _, n := range []int{0, 1, 511, 512, 513, 1468, 100000} {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(rand.Uint32())
		}
		want[fmt.Sprint("f", n)] = b
		s.Put(fmt.Sprint("f", n), bytes.NewReader(b))
	}
	_, at, _, _ := server(t, s)
	r := rand.New(rand.NewPCG(1, 2))
	for name, b := range want {
		for _, o := range [][]string{nil, {"blksize", "1468"}, {"BLKSIZE", "8192", "tsize", "0"}, {"blksize", "1000", "windowsize", "8"}, {"windowsize", "64", "timeout", "nonsense"}} {
			for _, lose := range []func() bool{nil, func() bool { return r.IntN(20) == 0 }} {
				got, options, err := fetch(at, lose, append([]string{name, "octet"}, o...)...)
				if err != nil || !bytes.Equal(got, b) {
					t.Errorf("%s %v: %d of %d bytes, %v", name, o, len(got), len(b), err)
				}
				if len(o) == 4 && o[0] == "BLKSIZE" && options != fmt.Sprintf("blksize 1468 tsize %d", len(b)) {
					t.Errorf("%s: %s", name, options)
				}
			}
		}
	}
}

// The number of a block has 16 bits, and firmware has more blocks.
func TestLong(t *testing.T) {
	s := store(t)
	b := bytes.Repeat([]byte("12345678"), 70000)
	s.Put("long", bytes.NewReader(b))
	_, at, _, _ := server(t, s)
	for _, o := range [][]string{{"blksize", "8"}, {"blksize", "8", "windowsize", "16"}} {
		if got, _, err := fetch(at, nil, append([]string{"long", "octet"}, o...)...); err != nil || !bytes.Equal(got, b) {
			t.Error(len(got), err)
		}
	}
}

func TestText(t *testing.T) {
	s := store(t)
	s.Put("a", strings.NewReader("one\ntwo\r"))
	_, at, _, _ := server(t, s)
	if got, o, err := fetch(at, nil, "a", "NetASCII", "tsize", "0"); string(got) != "one\r\ntwo\r\x00" || o != "" || err != nil {
		t.Errorf("%q %s %v", got, o, err)
	}
}

func TestRequests(t *testing.T) {
	s := store(t)
	s.Put("SEP00AA.cnf.xml", strings.NewReader("x"))
	s.Put("fw/term.loads", strings.NewReader("x"))
	outside := filepath.Join(filepath.Dir(s.Dir), "outside")
	os.WriteFile(outside, []byte("secret"), 0o600)
	os.Symlink(outside, filepath.Join(s.Dir, "link"))
	x, at, _, _ := server(t, s)
	for _, q := range []struct{ name, err, result, other string }{
		{"SEP00AA.cnf.xml", "", "sent", ""},
		{"/SEP00AA.cnf.xml", "", "sent", ""},
		{"./fw\\term.loads", "", "sent", ""},
		{"SEP00aa.cnf.xml", "error 1", "case", "SEP00AA.cnf.xml"},
		{"term.loads", "error 1", "case", "fw/term.loads"},
		{"CTLSEP00AA.tlv", "error 1", "missing", ""},
		{"fw", "error 1", "missing", ""},
		{"../outside", "error 2", "refused", ""},
		{"fw/../../outside", "error 2", "refused", ""},
		{".new", "error 2", "refused", ""},
	} {
		_, _, err := fetch(at, nil, q.name, "octet")
		if got := fmt.Sprint(err); err != nil && got != q.err || err == nil && q.err != "" {
			t.Errorf("%s: %v", q.name, err)
		}
		for range 100 { // it notes the end after the last packet
			if r := x.Requests()[0]; r.Result != "sending" {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if r := x.Requests()[0]; r.Result != q.result || r.Other != q.other {
			t.Errorf("%s: %+v", q.name, r)
		}
	}
	if got, _, err := fetch(at, nil, "link", "octet"); err == nil || len(got) > 0 {
		t.Errorf("a link leads out of the folder: %q", got)
	}
	// Again and again the same one.
	for range 3 {
		fetch(at, nil, "absent", "octet")
	}
	if r := x.Requests()[0]; r.File != "absent" || r.Count != 3 {
		t.Errorf("%+v", r)
	}
	// Storing, and nonsense, which gets no answer.
	c, _ := net.Dial("udp4", at.String())
	defer c.Close()
	for _, b := range [][]byte{{}, {0}, {0, 1, 0, 0}, words(9, "a", "octet"), words(opRead, "a"), words(opRead, "a", "mail"), []byte("\x00\x01a\x00octet")} {
		c.Write(b)
	}
	c.Write(words(opWrite, "new\n<b>", "octet"))
	u, _ := net.ListenUDP("udp4", nil)
	defer u.Close()
	u.WriteToUDPAddrPort(words(opWrite, "new", "octet"), at)
	b := make([]byte, 100)
	u.SetReadDeadline(time.Now().Add(2 * time.Second))
	if n, _, err := u.ReadFromUDPAddrPort(b); err != nil || !bytes.HasPrefix(b[:n], []byte{0, opError, 0, 2}) {
		t.Errorf("%q %v", b[:n], err)
	}
	seen := false
	for range 200 { // it answers several at the same time
		for _, r := range x.Requests() {
			seen = seen || r.Result == "write" && r.File == "new?<b>"
		}
		if seen {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !seen || strings.Contains(names(t, s), "new") {
		t.Errorf("%+v", x.Requests())
	}
	for i := range 2 * mostRequests {
		x.add(at.Addr(), fmt.Sprint(i), "missing")
	}
	if n := len(x.Requests()); n != mostRequests {
		t.Error(n)
	}
}

// A device that goes away, and the end of the time in the middle of a file.
func TestEnds(t *testing.T) {
	s := store(t)
	s.Put("f", io.LimitReader(zeros{}, 200000))
	x, at, stop, done := server(t, s)
	c, _ := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	defer c.Close()
	c.WriteToUDPAddrPort(words(opRead, "f", "octet"), at)
	for range 1000 {
		if l := x.Requests(); len(l) > 0 && l[0].Result == "stopped" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if r := x.Requests()[0]; r.Result != "stopped" || r.Bytes != 0 || r.Size != 200000 {
		t.Errorf("%+v", r)
	}
	n := 0
	got, _, err := fetch(at, func() bool {
		if n++; n == 20 {
			stop()
		}
		return false
	}, "f", "octet")
	if err != nil || len(got) != 200000 {
		t.Error(len(got), err)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Error("it goes on after its end")
	}
	if r := x.Requests()[0]; r.Result != "sent" || r.Bytes != 200000 {
		t.Errorf("%+v", r)
	}
}

func FuzzParse(f *testing.F) {
	f.Add(words(opRead, "a", "octet", "blksize", "1468"))
	f.Fuzz(func(t *testing.T, b []byte) {
		if q, ok := parse(b); ok {
			clean(q.name)
			for _, r := range shown(q.name) {
				if r < ' ' {
					t.Errorf("%q", q.name)
				}
			}
		}
	})
}
