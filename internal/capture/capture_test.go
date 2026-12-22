package capture

import (
	"bytes"
	"encoding/binary"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

func TestRequest(t *testing.T) {
	client, router := netip.MustParseAddr("10.0.10.5"), netip.MustParseAddr("10.0.10.1")
	for _, x := range []struct {
		name   string
		w      Wish
		tagged bool
		want   string
	}{
		{"everything", Wish{}, false, ""},
		{"a device", Wish{Address: " 10.0.10.7 "}, false, "host 10.0.10.7"},
		{"a range", Wish{Address: "2001:db8::1/64", Protocol: "tcp"}, false, "net 2001:db8::/64 and tcp"},
		{"by hardware", Wish{Address: "02:00:00:AA:00:01", Protocol: "arp"}, false, "ether host 02:00:00:aa:00:01 and arp"},
		{"DNS", Wish{Port: 53}, false, "port 53"},
		{"web", Wish{Port: 443, Protocol: "tcp"}, false, "tcp port 443"},
		{"ping", Wish{Protocol: "icmp"}, false, "(icmp or icmp6)"},
		{"own filter", Wish{Port: 53, Filter: "greater 500 or arp"}, false, "port 53 and (greater 500 or arp)"},
		{"not this page", Wish{Client: client, Router: router}, false, "not (host 10.0.10.5 and host 10.0.10.1 and tcp port 443)"},
		{"with tags", Wish{Port: 53, Client: client, Router: router}, true, "(port 53) or (vlan and (port 53))"},
		{"with tags, everything", Wish{Client: client, Router: router}, true, ""},
	} {
		x.w.Seconds, x.w.MB = 60, 20
		q, err := x.w.Request("br0.10", x.tagged, now)
		if err != nil || q.Filter != x.want || q.ID != "20261222-120000" {
			t.Errorf("%s: %+v %v, want %q", x.name, q, err, x.want)
		}
	}
	for name, w := range map[string]Wish{
		"too long": {Seconds: 4000, MB: 1}, "too large": {Seconds: 60, MB: 501}, "no time": {MB: 1},
		"address": {Seconds: 60, MB: 1, Address: "10.0.0.1 or host 1.1.1.1"}, "protocol": {Seconds: 60, MB: 1, Protocol: "tcp or udp"},
		"port": {Seconds: 60, MB: 1, Port: 70000}, "port of arp": {Seconds: 60, MB: 1, Port: 5, Protocol: "arp"},
		"out of its brackets": {Seconds: 60, MB: 1, Filter: "tcp) or (udp"}, "two lines": {Seconds: 60, MB: 1, Filter: "tcp\nudp"},
	} {
		if q, err := w.Request("br0.10", false, now); err == nil {
			t.Errorf("%s was accepted: %+v", name, q)
		}
	}
}

func TestCommand(t *testing.T) {
	args := command(&Request{Dev: "br0.10", Filter: "-w /etc/passwd"})
	if n := slices.Index(args, "--"); n < 0 || n != len(args)-2 || !slices.Contains(args, "128") {
		t.Error("the filter must not be read as an option:", args)
	}
	if !slices.Contains(command(&Request{Full: true}), "262144") {
		t.Error("whole packets were wanted")
	}
}

func packets(order binary.ByteOrder, sizes ...int) []byte {
	b := make([]byte, 24)
	order.PutUint32(b, 0xa1b2c3d4)
	for _, n := range sizes {
		h := make([]byte, 16)
		order.PutUint32(h[8:], uint32(n))
		order.PutUint32(h[12:], uint32(n))
		b = append(append(b, h...), make([]byte, n)...)
	}
	return b
}

func TestCopyEndsWithAWholePacket(t *testing.T) {
	for _, order := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		in := packets(order, 100, 100, 100)
		for name, x := range map[string]struct {
			in    []byte
			limit int64
			want  []byte
			full  bool
		}{
			"all":         {in, 1000, in, false},
			"limit":       {in, 300, packets(order, 100, 100), true},
			"cut off":     {in[:len(in)-7], 1000, packets(order, 100, 100), false},
			"none":        {in[:24], 1000, in[:24], false},
			"not started": {nil, 1000, nil, false},
		} {
			r, full := &recorder{}, false
			txt := &text{packets: make(chan []byte, 10), done: make(chan struct{}), r: r, off: true}
			var out bytes.Buffer
			if err := r.copy(&out, bytes.NewReader(x.in), x.limit, txt, func() { full = true }); err != nil {
				t.Error(name, err)
			}
			if !bytes.Equal(out.Bytes(), x.want) || full != x.full || r.c.Bytes != int64(len(x.want)) {
				t.Errorf("%s: %d bytes, want %d; full %v", name, out.Len(), len(x.want), full)
			}
		}
	}
	if err := (&recorder{}).copy(&bytes.Buffer{}, strings.NewReader("this is not a capture file at all"), 1000, nil, nil); err == nil {
		t.Error("nonsense was accepted")
	}
}

func TestLines(t *testing.T) {
	r := &recorder{}
	r.line("a\x1b[31m\xff" + strings.Repeat("x", 400))
	if s := r.c.Lines[0]; strings.ContainsAny(s, "\x1b\xff") || len(s) > 310 {
		t.Errorf("%q", s)
	}
	for range 500 {
		r.line("x")
	}
	if len(r.c.Lines) != kept {
		t.Error(len(r.c.Lines))
	}
}

func TestListDeletesOldOnes(t *testing.T) {
	dir := t.TempDir()
	put := func(at time.Time, done bool) string {
		id := at.Format("20060102-150405")
		os.WriteFile(filepath.Join(dir, id+".pcap"), nil, 0o600)
		if done {
			write(filepath.Join(dir, id+".json"), Capture{Request: Request{ID: id}, State: "done"})
		}
		return id
	}
	put(now.Add(-26*time.Hour), true)
	var want []string
	for i := range 6 {
		want = append(want, put(now.Add(-time.Duration(i+1)*time.Hour), true))
	}
	running := put(now, false)
	os.WriteFile(filepath.Join(dir, "other.pcap"), nil, 0o600)
	var got []string
	for _, c := range List(dir, now) {
		got = append(got, c.ID)
	}
	if !slices.Equal(got, want[:most]) {
		t.Errorf("got %v, want %v", got, want[:most])
	}
	left, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(left) != 2*most+2 { // and the one that runs, and the other file
		t.Error(left)
	}
	if err := Delete(dir, "../"+running); err == nil {
		t.Error("a name with a path")
	}
	if _, err := File("../../etc/shadow"); err == nil {
		t.Error("a name with a path")
	}
}

func TestProblem(t *testing.T) {
	if got := problem("tcpdump: data link type LINUX_SLL2\ntcpdump: syntax error in filter expression: syntax error\n", nil).Error(); got != "syntax error in filter expression: syntax error" {
		t.Error(got)
	}
}
