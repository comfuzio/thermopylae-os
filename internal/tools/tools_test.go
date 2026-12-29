package tools

import (
	"encoding/binary"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestCheck(t *testing.T) {
	for _, w := range []Wish{{Tool: "ping", Target: " example.org "}, {Tool: "trace", Target: "2001:db8::1"}, {Tool: "port", Target: "192.0.2.1", Port: 443},
		{Tool: "dns", Target: "_dmarc.example.org.", Type: "TXT"}, {Tool: "dns", Target: "192.0.2.1", Server: "9.9.9.9"}, {Tool: "scan"}, {Tool: "neighbours"},
		{Tool: "speed", Target: "10.0.10.5"}, {Tool: "blocked"}, {Tool: "blocked", Target: "10.0.10.5", To: "192.0.2.1", Protocol: "tcp", Port: 22}} {
		if err := w.Check(); err != nil {
			t.Errorf("%+v: %v", w, err)
		}
	}
	for _, w := range []Wish{{}, {Tool: "shell"}, {Tool: "ping"}, {Tool: "ping", Target: "-f"}, {Tool: "ping", Target: "a b"}, {Tool: "ping", Target: "$(reboot)"}, {Tool: "trace", Target: "fe80::1%eth0"},
		{Tool: "port", Target: "a"}, {Tool: "port", Target: "a", Port: 70000}, {Tool: "dns", Target: "a", Type: "AXFR"}, {Tool: "dns", Target: "a", Type: "A", Server: "ns1"},
		{Tool: "speed", Target: "host"}, {Tool: "blocked", Target: "nas"}, {Tool: "blocked", To: "nas"}, {Tool: "blocked", Target: "10.0.0.1", To: "::1"}, {Tool: "blocked", Protocol: "tcp; drop"}, {Tool: "blocked", Protocol: "icmp", Port: 1}} {
		if w.Check() == nil {
			t.Errorf("%+v was accepted", w)
		}
	}
}

func TestPing(t *testing.T) {
	p := &Ping{}
	for n, ms := range []int{3, 1, 5} {
		p.heard(n, "192.0.2.1", time.Duration(ms)*time.Millisecond)
	}
	if p.Received != 3 || p.Min != 1 || p.Avg != 3 || p.Max != 5 || len(p.Lines) != 3 || p.Lines[1] != "answer 2 from 192.0.2.1 after 1.00 ms" {
		t.Errorf("%+v", p)
	}
	header := make([]byte, 20)
	header[0] = 0x45
	if !replied(append(header, 0, 0, 0, 0), true) || replied(append(header, 3, 1, 0, 0), true) || !replied([]byte{129, 0}, false) || replied([]byte{1, 0}, false) {
		t.Error("a router's refusal is not an answer")
	}
}

func TestPath(t *testing.T) {
	p, at := &path{sent: map[uint16]time.Time{}}, time.Now()
	after := func(n uint16, from string, last bool, ms int) string {
		return p.answer(n, from, last, at.Add(time.Duration(ms)*time.Millisecond))
	}
	a, b, c, d := p.next(0, 1, at), p.next(0, 2, at), p.next(0, 3, at), p.next(0, 4, at)
	if after(a, "10.0.0.1", false, 1) != "10.0.0.1" || len(p.hops()) != 1 {
		t.Errorf("%+v", p.hops())
	}
	after(d, "192.0.2.1", true, 9)
	after(c, "192.0.2.1", true, 5)
	e := p.next(1, 1, at)
	if after(e, "10.0.0.1", false, 3) != "" || after(e, "10.0.0.1", false, 4) != "" || after(999, "10.0.0.9", false, 4) != "" {
		t.Error("an answer that is not new")
	}
	h := p.hops()
	if len(h) != 3 || h[0].Sent != 2 || h[0].Received != 2 || h[0].Avg != 2 || h[0].Best != 1 || h[0].Worst != 3 || h[1].Address != "" || h[2].Address != "192.0.2.1" || b == c {
		t.Errorf("%+v", h)
	}
}

func TestEcho(t *testing.T) {
	head4 := append([]byte{0x46, 0, 0, 0, 0, 0, 0, 0, 64, 1}, make([]byte, 14)...) // with an option
	head6 := append([]byte{0x60, 0, 0, 0, 0, 40, 58, 1}, make([]byte, 32)...)
	for _, v4 := range []bool{true, false} {
		ask := echo(v4, 7, 0x1234)
		head, reply, exceeded, unreachable := head6, byte(129), byte(3), byte(1)
		if v4 {
			head, reply, exceeded, unreachable = head4, 0, 11, 3
			sum := uint32(0)
			for i := 0; i < len(ask); i += 2 {
				sum += uint32(binary.BigEndian.Uint16(ask[i:]))
			}
			if sum>>16+sum&0xffff != 0xffff {
				t.Errorf("checksum %x", sum)
			}
		}
		pack := func(b ...byte) []byte {
			if v4 {
				return append(append([]byte{}, head...), b...)
			}
			return b
		}
		whole := pack(append(append([]byte{exceeded, 0, 0, 0, 0, 0, 0, 0}, head...), ask...)...)
		if n, last, ok := echoed(whole, v4, 7); n != 0x1234 || last || !ok {
			t.Error(v4, n, last, ok)
		}
		if _, _, ok := echoed(whole, v4, 8); ok {
			t.Error("the question of another program")
		}
		if n, last, ok := echoed(pack(append([]byte{unreachable, 0, 0, 0, 0, 0, 0, 0}, append(append([]byte{}, head...), ask...)...)...), v4, 7); n != 0x1234 || !last || !ok {
			t.Error(v4, n, last, ok)
		}
		if n, last, ok := echoed(pack(append([]byte{reply}, ask[1:]...)...), v4, 7); n != 0x1234 || !last || !ok {
			t.Error(v4, n, last, ok)
		}
		if _, _, ok := echoed(pack(ask...), v4, 7); ok {
			t.Error("a question is no answer")
		}
		if _, _, ok := echoed(pack(append([]byte{reply}, make([]byte, 39)...)...), v4, 0); ok {
			t.Error("an answer to another program with the same id")
		}
		for i := range whole {
			echoed(whole[:i], v4, 7)
			for _, x := range []byte{0, 0x0f, 0xff} {
				b := append([]byte{}, whole...)
				b[i] = x
				echoed(b, v4, 7)
			}
		}
	}
}

func dnsMessage(id uint16, flags uint16, records ...[]byte) []byte {
	b := binary.BigEndian.AppendUint16(nil, id)
	b = binary.BigEndian.AppendUint16(b, flags)
	b = append(b, 0, 1, 0, byte(len(records)), 0, 0, 0, 0)
	b = append(b, "\x07example\x03org\x00\x00\x01\x00\x01"...)
	for _, r := range records {
		b = append(b, r...)
	}
	return b
}

func record(kind uint16, data string) []byte {
	b := append([]byte{0xc0, 12}, 0, 0, 0, 1, 0, 0, 0, 60)
	binary.BigEndian.PutUint16(b[2:], kind)
	b = binary.BigEndian.AppendUint16(b, uint16(len(data)))
	return append(b, data...)
}

func TestDNS(t *testing.T) {
	q, err := question(7, "example.org.", "MX")
	if err != nil || string(q[12:]) != "\x07example\x03org\x00\x00\x0f\x00\x01" {
		t.Errorf("%q %v", q, err)
	}
	if _, err := question(7, "a..b", "A"); err == nil {
		t.Error("an empty label")
	}
	a, err := parseAnswer(dnsMessage(7, 0x81a0, record(1, "\xc0\x00\x02\x01"), record(15, "\x00\x0a\x04mail\xc0\x0c"), record(16, "\x02hi\x03\x1b[m"), record(257, "\x00\x05issueca.example"), record(99, "\x01\x02")), 7)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range a.Records {
		got = append(got, r.Type+" "+r.Value)
	}
	if want := "A 192.0.2.1|MX 10 mail.example.org|TXT hi [m|CAA 0 issue ca.example|TYPE99 0102"; strings.Join(got, "|") != want || !a.Secure || a.Status != "ok" {
		t.Errorf("%v %+v", got, a)
	}
	if a, err := parseAnswer(dnsMessage(7, 0x8183), 7); err != nil || a.Status != "unknown" {
		t.Error(a, err)
	}
	// Whatever is cut off or points in circles gives an error, never a crash.
	whole := dnsMessage(7, 0x8180, record(15, "\x00\x0a\x04mail\xc0\x0c"), record(6, "\xc0\x0c\xc0\x0c"+strings.Repeat("\x01", 20)))
	for i := range whole {
		parseAnswer(whole[:i], 7)
		for _, x := range []byte{0, 0x3f, 0xc0, 0xff} {
			b := append([]byte{}, whole...)
			b[i] = x
			parseAnswer(b, 7)
		}
	}
	if _, err := parseAnswer(dnsMessage(7, 0x8180, record(2, "\xc0\x2d")), 7); err == nil {
		t.Error("a name that points to itself")
	}
	if r := reverse(netip.MustParseAddr("192.0.2.1")); r != "1.2.0.192.in-addr.arpa" {
		t.Error(r)
	}
	if r := reverse(netip.MustParseAddr("2001:db8::1")); !strings.HasPrefix(r, "1.0.0.0.") || !strings.HasSuffix(r, ".8.b.d.0.1.0.0.2.ip6.arpa") {
		t.Error(r)
	}
}

func TestARP(t *testing.T) {
	mac, _ := net.ParseMAC("02:00:00:00:00:05")
	own := netip.MustParseAddr("10.0.10.1")
	b := arpAsk(mac, own, netip.MustParseAddr("10.0.10.9"))
	if a, m, ok := arpFrom(b); len(b) != 60 || !ok || a != own || m != mac.String() {
		t.Error(a, m, ok)
	}
	if _, _, ok := arpFrom(arpAsk(mac, netip.IPv4Unspecified(), own)); ok {
		t.Error("a question without a sender tells nothing")
	}
	f := found{}
	f.add(netip.MustParseAddr("10.0.10.20"), "b")
	f.add(netip.MustParseAddr("10.0.10.3"), "a")
	f.add(own, "z")
	f.add(own, "y")
	f.add(own, "y")
	d := f.devices(own)
	if len(d) != 3 || d[0].Address != "10.0.10.1" || !d[0].Own || strings.Join(d[0].MACs, "") != "yz" || d[1].Address != "10.0.10.3" {
		t.Errorf("%+v", d)
	}
}

func tlv(kind int, v string) string {
	return string(binary.BigEndian.AppendUint16(nil, uint16(kind<<9|len(v)))) + v
}

func TestNeighbours(t *testing.T) {
	head := strings.Repeat("\x01", 12)
	l := head + "\x88\xcc" + tlv(1, "\x04\x02\x00\x00\x00\x00\x09") + tlv(2, "\x05ge-0/0/7") + tlv(3, "\x00\x78") + tlv(4, "to the router") + tlv(5, "switch\x1b1") + tlv(6, "A switch") + tlv(8, "\x05\x01\x0a\x00\x0a\x02\x02\x00\x00\x00\x01\x00") + tlv(0, "")
	n, ok := neighbour([]byte(l))
	if !ok || n.Name != "switch 1" || n.Remote != "ge-0/0/7 (to the router)" || n.Address != "10.0.10.2" || n.About != "A switch" || n.Protocol != "LLDP" {
		t.Errorf("%+v %v", n, ok)
	}
	c := head + "\x00\x50\xaa\xaa\x03\x00\x00\x0c\x20\x00" + "\x02\xb4\x00\x00" + "\x00\x01\x00\x08old1" + "\x00\x03\x00\x09Gi0/1" + "\x00\x02\x00\x11\x00\x00\x00\x01\x01\x01\xcc\x00\x04\x0a\x00\x0a\x03" + "\x00\x06\x00\x07cat"
	n, ok = neighbour([]byte(c))
	if !ok || n.Name != "old1" || n.Remote != "Gi0/1" || n.Address != "10.0.10.3" || n.About != "cat" {
		t.Errorf("%+v %v", n, ok)
	}
	for _, s := range []string{l, c} {
		for i := range s {
			neighbour([]byte(s[:i]))
			b := []byte(s)
			b[i] = 0xff
			neighbour(b)
		}
	}
}

func TestSpeed(t *testing.T) {
	if b, err := iperfResult([]byte(`{"end":{"sum_received":{"bits_per_second":941000000.5}}}`)); err != nil || b < 9.4e8 {
		t.Error(b, err)
	}
	if _, err := iperfResult([]byte(`{"error":"unable to connect to server: Connection refused"}`)); err == nil || !strings.Contains(err.Error(), "iperf3 -s") {
		t.Error(err)
	}
	if _, err := iperfResult(nil); err == nil {
		t.Error("nothing was a result")
	}
}

// trace is what nftables 1.1.6 printed for one packet each.
func trace(id, port, end string) string {
	p := ` ether saddr 9a:78:fe:b6:73:10 ip saddr 10.0.10.5 ip daddr 10.0.20.5 ip dscp cs0 ip protocol tcp ip length 60 tcp sport 59848 tcp dport ` + port + ` tcp flags == syn tcp window 64240 `
	return "trace id " + id + ` inet thermopylae_trace start conntrack: ct direction original ct state new ct id 386553883 
trace id ` + id + ` inet thermopylae_trace start packet: iif "br0.10"` + p + `
trace id ` + id + ` inet thermopylae_trace start policy accept 
trace id ` + id + ` inet thermopylae prerouting_mark policy accept 
` + strings.ReplaceAll(end, "ID", "trace id "+id+" inet") + "\n"
}

func TestBlocked(t *testing.T) {
	yes := true
	tr := Tracer{Answered: func(protocol, from, sport, to string, port int) *bool {
		if protocol != "tcp" || from != "10.0.10.5" || sport != "59848" || to != "10.0.20.5" || port != 80 {
			t.Error(protocol, from, sport, to, port)
		}
		return &yes
	}}
	at := time.Now()
	fwd := `ID thermopylae forward packet: iif "br0.10" oif "br0.20" ip saddr 10.0.10.5 ip daddr 10.0.20.9 ip protocol tcp tcp sport 1 tcp dport 1` + "\n"
	for _, s := range []string{
		trace("a1", "22", fwd+`ID thermopylae forward rule iifname "br0.10" oifname "br0.20" tcp dport 22 drop comment "rule 3" (verdict drop)`),
		trace("a2", "80", fwd+`ID thermopylae forward rule iifname "br0.10" accept comment "rule 2" (verdict accept)`),
		trace("a3", "443", `ID thermopylae forward policy drop `),
		trace("a4", "443", `ID thermopylae forward policy drop `),
		trace("a5", "53", `ID thermopylae input policy drop `),
		trace("a6", "54", `ID thermopylae input rule tcp dport 54 accept (verdict accept)`),
		trace("a7", "1", `ID thermopylae group_private rule counter packets 0 bytes 0 drop (verdict drop)`),
		trace("a8", "2", `ID thermopylae egress_guard rule iifname @lan_ifs oifname @egress_ifs counter packets 0 bytes 0 drop (verdict drop)`),
		trace("a9", "3", `ID thermopylae_blocks prerouting rule ip saddr @blocked4 counter name "refused" drop (verdict drop)`),
		trace("b1", "4", ``),
		trace("b2", "5", `ID mine c rule tcp dport 5 drop (verdict drop)`),
		"rubbish\n",
	} {
		for l := range strings.Lines(s) {
			tr.Line(l, at)
		}
	}
	tr.Quiet(at)
	if len(tr.Findings) != 7 {
		t.Errorf("too early: %+v", tr.Findings)
	}
	tr.Quiet(at.Add(2 * time.Second))
	got := map[int]Finding{}
	for _, f := range tr.Findings {
		if f.From != "10.0.10.5" || f.To != "10.0.20.5" || f.Protocol != "tcp" {
			t.Errorf("%+v", f)
		}
		got[f.Port] = f
	}
	for port, want := range map[int]Finding{22: {Result: "dropped", Why: "rule", Rule: 3, Now: "10.0.20.9"}, 80: {Result: "passed", Out: "br0.20", Answered: &yes}, 443: {Result: "dropped", Why: "policy", Count: 2}, 53: {Result: "dropped", Why: "router"},
		54: {Result: "router"}, 1: {Result: "dropped", Why: "path", Group: "private"}, 2: {Result: "dropped", Why: "guard"}, 3: {Result: "dropped", Why: "crowdsec"}, 4: {Result: "nowhere"}, 5: {Result: "dropped", Why: "other", Text: "mine c tcp dport 5 drop"}} {
		f := got[port]
		if f.Result != want.Result || f.Why != want.Why || f.Rule != want.Rule || f.Group != want.Group || f.Text != want.Text || want.Out != "" && f.Out != want.Out || want.Now != "" && f.Now != want.Now || f.Count != max(1, want.Count) || (f.Answered == nil) != (want.Answered == nil) {
			t.Errorf("port %d: %+v, want %+v", port, f, want)
		}
	}
}

func TestTraceTable(t *testing.T) {
	r := func(w Wish) string { return Trace(&Request{Dev: "br0.10", Wish: w}) }
	for want, w := range map[string]Wish{
		`iifname "br0.10" ct state new`: {}, `ip saddr 10.0.10.5 ip daddr 1.1.1.1 tcp dport 22 ct state`: {Target: "10.0.10.5", To: "1.1.1.1", Protocol: "tcp", Port: 22},
		`ip6 saddr 2001:db8::1 meta l4proto { icmp, ipv6-icmp } ct`: {Target: "2001:db8::1", Protocol: "icmp"}, `meta l4proto { tcp, udp } th dport 53 ct`: {Port: 53}, `meta l4proto udp ct`: {Protocol: "udp"},
		`ip saddr 10.0.10.5 ip daddr 10.0.10.1 tcp dport 443 accept`: {Client: netip.MustParseAddr("10.0.10.5"), Router: netip.MustParseAddr("10.0.10.1")},
	} {
		if s := r(w); !strings.Contains(s, want) {
			t.Errorf("%s\nlacks %s", s, want)
		}
	}
}

func TestConntrackAnswer(t *testing.T) {
	list := "tcp 6 117 SYN_SENT src=10.0.10.5 dst=1.1.1.1 sport=5 dport=80 [UNREPLIED] src=1.1.1.1 dst=2.2.2.2 sport=80 dport=5 use=1\ntcp 6 9 CLOSE src=10.0.10.5 dst=1.1.1.1 sport=6 dport=80 src=1.1.1.1 dst=2.2.2.2 sport=80 dport=6 use=1\n"
	a, b, c := ConntrackAnswer(list, "5"), ConntrackAnswer(list, "6"), ConntrackAnswer(list, "7")
	if a == nil || *a || b == nil || !*b || c != nil {
		t.Error(a, b, c)
	}
}
