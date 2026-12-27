package netd

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/comfuzio/thermopylae-os/internal/compile"
	"github.com/comfuzio/thermopylae-os/internal/config"
)

// The firewall lets open connections pass, so a new rule alone would stop only
// new ones. What the rules allowed before a change, and refuse after it, is
// ended here. Everything else goes on as if nothing had happened.

// tracked is a connection with everything the kernel knows it by.
type tracked struct {
	compile.Conn
	number             uint8 // of the protocol
	sport, id          uint16
	icmpType, icmpCode uint8
}

// readConn reads a line of "conntrack -L".
func readConn(line string) (x tracked, ok bool) {
	f := strings.Fields(line)
	if len(f) < 4 {
		return x, false
	}
	x.Protocol = f[0] // icmpv6 is not icmp: neither for the rules
	number := func(s string) uint16 { n, _ := strconv.ParseUint(s, 0, 16); return uint16(n) }
	x.number = uint8(number(f[1]))
	replies := false
	for _, w := range f[2:] {
		k, v, _ := strings.Cut(w, "=")
		if k == "src" && x.From.IsValid() { // whoever answers
			x.Target, _ = netip.ParseAddr(v)
			replies = true
		}
		if replies {
			continue
		}
		switch k {
		case "src":
			x.From, _ = netip.ParseAddr(v)
		case "dst":
			x.To, _ = netip.ParseAddr(v)
		case "sport", "srckey":
			x.sport = number(v)
		case "dport", "dstkey":
			x.Port = int(number(v))
		case "type":
			x.icmpType = uint8(number(v))
		case "code":
			x.icmpCode = uint8(number(v))
		case "id":
			x.id = number(v)
		}
	}
	return x, x.From.IsValid() && x.To.IsValid() && x.Target.IsValid()
}

func connections() (all []tracked) {
	for _, family := range []string{"ipv4", "ipv6"} {
		out, err := run("", "conntrack", "-L", "-f", family)
		if err != nil {
			log.Print(err)
		}
		for l := range strings.Lines(string(out)) {
			if x, ok := readConn(l); ok {
				all = append(all, x)
			}
		}
	}
	return all
}

// Parts of the kernel's messages about connections (nfnetlink_conntrack.h).
const (
	ctDelete   = 1<<8 | 2 // NFNL_SUBSYS_CTNETLINK, IPCTNL_MSG_CT_DELETE
	ctOriginal = 1        // CTA_TUPLE_ORIG
	ctNested   = 1 << 15
)

// attribute is a field of a netlink message, padded to 4 bytes.
func attribute(kind uint16, parts ...[]byte) []byte {
	data := bytes.Join(parts, nil)
	b := binary.NativeEndian.AppendUint16(nil, uint16(4+len(data)))
	b = append(binary.NativeEndian.AppendUint16(b, kind), data...)
	return append(b, make([]byte, -len(b)&3)...)
}

// ending is the message that ends a connection.
func ending(x tracked) []byte {
	port := func(n uint16) []byte { return binary.BigEndian.AppendUint16(nil, n) }
	family, from := byte(syscall.AF_INET), uint16(1) // CTA_IP_V4_SRC, and DST after it
	if x.From.Is6() {
		family, from = syscall.AF_INET6, 3
	}
	proto := [][]byte{attribute(1, []byte{x.number})}
	switch x.Protocol {
	case "icmp", "icmpv6":
		first := uint16(4) // CTA_PROTO_ICMP_ID, TYPE, CODE
		if x.Protocol == "icmpv6" {
			first = 7
		}
		proto = append(proto, attribute(first, port(x.id)), attribute(first+1, []byte{x.icmpType}), attribute(first+2, []byte{x.icmpCode}))
	default:
		proto = append(proto, attribute(2, port(x.sport)), attribute(3, port(uint16(x.Port))))
	}
	body := append([]byte{family, 0, 0, 0}, attribute(ctOriginal|ctNested,
		attribute(1|ctNested, attribute(from, x.From.AsSlice()), attribute(from+1, x.To.AsSlice())),
		attribute(2|ctNested, proto...))...)
	b := binary.NativeEndian.AppendUint32(nil, uint32(16+len(body)))
	b = binary.NativeEndian.AppendUint16(b, ctDelete)
	b = binary.NativeEndian.AppendUint16(b, syscall.NLM_F_REQUEST|syscall.NLM_F_ACK)
	return append(append(b, make([]byte, 8)...), body...)
}

// endConnections cuts these. The kernel finds each by what it is known by,
// while "conntrack -D" would read all of them for every single one: in a flood
// that takes hours.
func endConnections(l []tracked) error {
	if len(l) == 0 {
		return nil
	}
	s, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC, syscall.NETLINK_NETFILTER)
	if err != nil {
		return err
	}
	defer syscall.Close(s)
	if err := syscall.SetsockoptTimeval(s, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &syscall.Timeval{Sec: 5}); err != nil {
		return err
	}
	var failed error
	answer := make([]byte, 4096)
	for _, x := range l {
		if err := syscall.Sendto(s, ending(x), 0, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}); err != nil {
			return err
		}
		n, _, err := syscall.Recvfrom(s, answer, 0)
		if err != nil {
			return err
		}
		if n < 20 {
			return errors.New("the kernel gave a short answer")
		}
		// It may have ended by itself meanwhile.
		if e := syscall.Errno(-int32(binary.NativeEndian.Uint32(answer[16:]))); e != 0 && e != syscall.ENOENT {
			failed = fmt.Errorf("%s from %s to %s: %w", x.Protocol, x.From, x.To, e)
		}
	}
	return failed
}

// judged tells whether a change can refuse what was allowed.
func judged(was, now *config.Config) bool {
	key := func(c *config.Config) string {
		return fmt.Sprintf("%+v", []any{c.Firewall, c.Forwards, c.Networks, c.Lists, c.Containers, c.DNS.Blocking, c.DNS.Servers, compile.CountryRules(c), compile.CountryAllow(c)})
	}
	return was != nil && key(was) != key(now)
}

// notAllowed are the connections that the new configuration would not let begin,
// while the old one did.
func notAllowed(all []tracked, was, now *compile.Judge) []tracked {
	return slices.DeleteFunc(slices.Clone(all), func(x tracked) bool { return now.Allows(x.Conn) || !was.Allows(x.Conn) })
}

// cutRefused runs after the new rules are in place. The caller holds the lock.
func (d *Daemon) cutRefused(was, now *config.Config) {
	if !judged(was, now) {
		return
	}
	where, done := whereabouts()
	defer done()
	l := notAllowed(connections(), compile.NewJudge(was, d.nets6, current, where), compile.NewJudge(now, d.nets6, current, where))
	if err := endConnections(l); err != nil {
		log.Printf("open connections that the new rules refuse: %v", err)
		return
	}
	if len(l) > 0 {
		log.Printf("ended %d open connection(s) that the new rules refuse", len(l))
	}
}
