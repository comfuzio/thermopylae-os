package netd

import (
	"fmt"
	"log"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/comfuzio/thermopylae-os/internal/compile"
	"github.com/comfuzio/thermopylae-os/internal/config"
)

// The firewall lets open connections pass, so a new rule alone would stop only
// new ones. What the rules allowed before a change, and refuse after it, is
// ended here. Everything else goes on as if nothing had happened.

type tracked struct {
	compile.Conn
	sport string
}

// readConn reads a line of "conntrack -L".
func readConn(line string) (x tracked, ok bool) {
	f := strings.Fields(line)
	if len(f) < 4 {
		return x, false
	}
	x.Protocol = f[0] // icmpv6 is not icmp: neither for the rules
	replies := false
	for _, w := range f {
		k, v, _ := strings.Cut(w, "=")
		switch {
		case k == "src" && !x.From.IsValid():
			x.From, _ = netip.ParseAddr(v)
		case k == "src": // whoever answers
			x.Target, _ = netip.ParseAddr(v)
			replies = true
		case k == "dst" && !replies:
			x.To, _ = netip.ParseAddr(v)
		case k == "sport" && !replies:
			x.sport = v
		case k == "dport" && !replies:
			x.Port, _ = strconv.Atoi(v)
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

// endConnections cuts these, all with one program: there may be thousands.
func endConnections(l []tracked) error {
	if len(l) == 0 {
		return nil
	}
	var b strings.Builder
	for _, x := range l {
		fmt.Fprintf(&b, "-D -f %s -s %s -d %s", map[bool]string{true: "ipv4", false: "ipv6"}[x.From.Is4()], x.From, x.To)
		if x.Protocol == "tcp" || x.Protocol == "udp" {
			fmt.Fprintf(&b, " -p %s --sport %s --dport %d", x.Protocol, x.sport, x.Port)
		}
		b.WriteByte('\n')
	}
	path := runDir + "/cut"
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		return err
	}
	defer os.Remove(path)
	_, err := run("", "conntrack", "-R", path) // no error for those that ended meanwhile
	return err
}

// judged tells whether a change can refuse what was allowed.
func judged(was, now *config.Config) bool {
	key := func(c *config.Config) string {
		return fmt.Sprintf("%+v", []any{c.Firewall, c.Forwards, c.Networks, c.Lists, c.Containers, c.DNS.Blocking, c.DNS.Servers})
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
	l := notAllowed(connections(), compile.NewJudge(was, d.nets6, current), compile.NewJudge(now, d.nets6, current))
	if err := endConnections(l); err != nil {
		log.Printf("open connections that the new rules refuse: %v", err)
		return
	}
	if len(l) > 0 {
		log.Printf("ended %d open connection(s) that the new rules refuse", len(l))
	}
}
