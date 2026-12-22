package tools

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/netip"
	"strings"
	"time"
)

// Answer is what a DNS server said.
type Answer struct {
	Server  string   `json:"server"`
	MS      float64  `json:"ms"`
	Status  string   `json:"status"` // ok, nothing, unknown (no such name), refused, failed, or a number
	Secure  bool     `json:"secure"` // the server checked the signatures (DNSSEC)
	Records []Record `json:"records"`
}

type Record struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	TTL   uint32 `json:"ttl"`
	Value string `json:"value"`
}

var typeNumbers = map[string]uint16{"A": 1, "NS": 2, "CNAME": 5, "SOA": 6, "PTR": 12, "MX": 15, "TXT": 16, "AAAA": 28, "SRV": 33, "CAA": 257}

func typeName(n uint16) string {
	for t, x := range typeNumbers {
		if x == n {
			return t
		}
	}
	return fmt.Sprintf("TYPE%d", n)
}

// reverse is the name that holds the name of an address.
func reverse(a netip.Addr) string {
	var b strings.Builder
	raw := a.AsSlice()
	for i := len(raw) - 1; i >= 0; i-- {
		if a.Is4() {
			fmt.Fprintf(&b, "%d.", raw[i])
		} else {
			fmt.Fprintf(&b, "%x.%x.", raw[i]&15, raw[i]>>4)
		}
	}
	return b.String() + map[bool]string{true: "in-addr.arpa", false: "ip6.arpa"}[a.Is4()]
}

func question(id uint16, name, kind string) ([]byte, error) {
	b := binary.BigEndian.AppendUint16(nil, id)
	b = append(b, 1, 0x20, 0, 1, 0, 0, 0, 0, 0, 0) // recursion wanted; tell whether signatures were checked
	for l := range strings.SplitSeq(strings.TrimSuffix(name, "."), ".") {
		if l == "" || len(l) > 63 {
			return nil, fmt.Errorf("%q is not a name", name)
		}
		b = append(append(b, byte(len(l))), l...)
	}
	b = append(b, 0)
	b = binary.BigEndian.AppendUint16(b, typeNumbers[kind])
	return append(b, 0, 1), nil
}

var errDNS = errors.New("the DNS server sent an answer that makes no sense")

// readName reads a name at off, and returns where it ends.
func readName(m []byte, off int) (string, int, error) {
	var b strings.Builder
	end := -1
	for range 128 { // a name that points to itself ends here
		if off >= len(m) {
			return "", 0, errDNS
		}
		n := int(m[off])
		switch {
		case n == 0:
			if end < 0 {
				end = off + 1
			}
			if b.Len() == 0 {
				return ".", end, nil
			}
			return clean(b.String(), 255), end, nil
		case n >= 0xc0:
			if off+1 >= len(m) {
				return "", 0, errDNS
			}
			if end < 0 {
				end = off + 2
			}
			off = (n&0x3f)<<8 | int(m[off+1])
		case n > 63 || off+1+n > len(m):
			return "", 0, errDNS
		default:
			if b.Len() > 0 {
				b.WriteByte('.')
			}
			b.Write(m[off+1 : off+1+n])
			off += 1 + n
		}
	}
	return "", 0, errDNS
}

func parseAnswer(m []byte, id uint16) (*Answer, error) {
	if len(m) < 12 || binary.BigEndian.Uint16(m) != id || m[2]&0x80 == 0 {
		return nil, errDNS
	}
	a := &Answer{Secure: m[3]&0x20 != 0, Records: []Record{}}
	off := 12
	for range binary.BigEndian.Uint16(m[4:]) {
		_, end, err := readName(m, off)
		if err != nil {
			return nil, err
		}
		off = end + 4
	}
	for range binary.BigEndian.Uint16(m[6:]) {
		n, end, err := readName(m, off)
		if err != nil || end+10 > len(m) {
			return nil, errDNS
		}
		kind, ttl, size := binary.BigEndian.Uint16(m[end:]), binary.BigEndian.Uint32(m[end+4:]), int(binary.BigEndian.Uint16(m[end+8:]))
		off = end + 10
		if off+size > len(m) {
			return nil, errDNS
		}
		v, err := value(m, off, size, kind)
		if err != nil {
			return nil, err
		}
		if len(a.Records) < 100 {
			a.Records = append(a.Records, Record{n, typeName(kind), ttl, clean(v, 1000)})
		}
		off += size
	}
	switch c := m[3] & 15; {
	case c == 0 && len(a.Records) > 0:
		a.Status = "ok"
	case c == 0:
		a.Status = "nothing"
	case c == 2:
		a.Status = "failed"
	case c == 3:
		a.Status = "unknown"
	case c == 5:
		a.Status = "refused"
	default:
		a.Status = fmt.Sprint(c)
	}
	return a, nil
}

func value(m []byte, off, size int, kind uint16) (string, error) {
	d := m[off : off+size]
	numbers := func(n int) string { // that stand before a name
		var s string
		for i := range n {
			s += fmt.Sprint(binary.BigEndian.Uint16(d[2*i:]), " ")
		}
		return s
	}
	named := func(skip int) (string, error) {
		if size <= 2*skip {
			return "", errDNS
		}
		n, _, err := readName(m, off+2*skip)
		return numbers(skip) + n, err
	}
	switch typeName(kind) {
	case "A", "AAAA":
		if a, ok := netip.AddrFromSlice(d); ok {
			return a.String(), nil
		}
		return "", errDNS
	case "NS", "CNAME", "PTR":
		return named(0)
	case "MX":
		return named(1)
	case "SRV":
		return named(3)
	case "SOA":
		ns, end, err1 := readName(m, off)
		mail, end, err2 := readName(m, end)
		if err1 != nil || err2 != nil || end+20 > len(m) {
			return "", errDNS
		}
		return fmt.Sprintf("%s %s %d", ns, mail, binary.BigEndian.Uint32(m[end:])), nil
	case "TXT":
		var s strings.Builder
		for len(d) > 0 {
			n := int(d[0])
			if 1+n > len(d) {
				return "", errDNS
			}
			s.Write(d[1 : 1+n])
			d = d[1+n:]
		}
		return s.String(), nil
	case "CAA":
		if len(d) < 2 || 2+int(d[1]) > len(d) {
			return "", errDNS
		}
		return fmt.Sprintf("%d %s %s", d[0], d[2:2+int(d[1])], d[2+int(d[1]):]), nil
	}
	return hex.EncodeToString(d[:min(len(d), 100)]), nil
}

// ownServer is Unbound, which the devices in the networks ask, too.
const ownServer = "127.0.0.1"

func (j *job) dns(ctx context.Context, q *Request) error {
	server, name := q.Server, q.Target
	if server == "" {
		server = ownServer
	}
	if a, ok := address(name); ok {
		name = reverse(a)
	}
	id := uint16(rand.Uint32())
	ask, err := question(id, name, q.Type)
	if err != nil {
		return err
	}
	began := time.Now()
	d := net.Dialer{Timeout: 5 * time.Second, Control: q.control}
	exchange := func(network string) ([]byte, error) {
		c, err := d.DialContext(ctx, network, net.JoinHostPort(server, "53"))
		if err != nil {
			return nil, err
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(4 * time.Second))
		if network == "udp" {
			b := make([]byte, 4096)
			c.Write(ask)
			for {
				n, err := c.Read(b)
				if err != nil {
					return nil, err
				}
				if n >= 12 && binary.BigEndian.Uint16(b) == id {
					return b[:n], nil
				}
			}
		}
		c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(ask))), ask...))
		size := make([]byte, 2)
		if _, err := io.ReadFull(c, size); err != nil {
			return nil, err
		}
		b := make([]byte, binary.BigEndian.Uint16(size))
		_, err = io.ReadFull(c, b)
		return b, err
	}
	m, err := exchange("udp")
	if err != nil && ctx.Err() == nil {
		m, err = exchange("udp")
	}
	if err == nil && m[2]&2 != 0 { // too long for one packet
		m, err = exchange("tcp")
	}
	if err != nil {
		return fmt.Errorf("the DNS server %s does not answer", server)
	}
	a, err := parseAnswer(m, id)
	if err != nil {
		return err
	}
	a.Server, a.MS = server, float64(time.Since(began).Microseconds())/1000
	j.set(func(r *Result) { r.DNS = a })
	return nil
}
