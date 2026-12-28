package netd

import (
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/compile"
	"github.com/comfuzio/thermopylae-os/internal/config"
)

const (
	browsing = "tcp      6 431999 ESTABLISHED src=10.0.20.7 dst=192.0.2.9 sport=5000 dport=443 src=192.0.2.9 dst=198.51.100.2 sport=443 dport=5000 [ASSURED] mark=1 use=1"
	fast     = "tcp      6 src=10.0.20.7 dst=192.0.2.9 sport=5001 dport=22 src=192.0.2.9 dst=198.51.100.2 sport=22 dport=5001 [OFFLOAD] mark=1 use=2"
	server   = "tcp      6 300 ESTABLISHED src=192.0.2.9 dst=198.51.100.2 sport=4000 dport=80 src=10.0.10.5 dst=192.0.2.9 sport=8080 dport=4000 [ASSURED] mark=1 use=1"
	pinging  = "icmpv6   58 29 src=2001:db8::1 dst=2001:db8::2 type=128 code=0 id=7 src=2001:db8::2 dst=2001:db8::1 type=129 code=0 id=7 mark=0 use=1"
	own      = "udp      17 20 src=198.51.100.2 dst=9.9.9.9 sport=4444 dport=853 src=9.9.9.9 dst=198.51.100.2 sport=853 dport=4444 mark=0 use=1"
	ssh      = "tcp      6 300 ESTABLISHED src=10.0.10.9 dst=10.0.10.1 sport=4001 dport=22 src=10.0.10.1 dst=10.0.10.9 sport=22 dport=4001 [ASSURED] mark=0 use=1"
	intruder = "tcp      6 300 ESTABLISHED src=10.0.10.66 dst=10.0.10.1 sport=4001 dport=22 src=10.0.10.1 dst=10.0.10.66 sport=22 dport=4001 [ASSURED] mark=0 use=1"
	tunnel   = "udp      17 100 src=192.0.2.77 dst=198.51.100.2 sport=999 dport=51821 src=198.51.100.2 dst=192.0.2.77 sport=51821 dport=999 [ASSURED] mark=0 use=1"
)

func conns(t *testing.T, lines ...string) (l []tracked) {
	t.Helper()
	for _, s := range lines {
		x, ok := readConn(s)
		if !ok {
			t.Fatal(s)
		}
		l = append(l, x)
	}
	return l
}

func TestReadConn(t *testing.T) {
	a := netip.MustParseAddr
	got := conns(t, fast, server, pinging)
	want := []tracked{
		{Conn: compile.Conn{Protocol: "tcp", From: a("10.0.20.7"), To: a("192.0.2.9"), Port: 22, Target: a("192.0.2.9")}, number: 6, sport: 5001},
		{Conn: compile.Conn{Protocol: "tcp", From: a("192.0.2.9"), To: a("198.51.100.2"), Port: 80, Target: a("10.0.10.5")}, number: 6, sport: 4000},
		{Conn: compile.Conn{Protocol: "icmpv6", From: a("2001:db8::1"), To: a("2001:db8::2"), Target: a("2001:db8::2")}, number: 58, icmpType: 128, id: 7}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
	if _, ok := readConn("conntrack v1.4.9 (conntrack-tools): 2 flow entries have been shown."); ok {
		t.Error("not a connection")
	}
}

func TestRefused(t *testing.T) {
	was := &config.Config{
		Networks: []config.Network{{Name: "lan", VLAN: 10, Address: netip.MustParsePrefix("10.0.10.1/24"), Management: true}, {Name: "iot", VLAN: 20, Address: netip.MustParsePrefix("10.0.20.1/24")}},
		Forwards: []config.Forward{{WAN: "wan1", Protocol: "tcp", Port: 80, To: netip.MustParseAddr("10.0.10.5"), ToPort: 8080}}}
	now := *was
	now.Forwards = nil
	now.Firewall = []config.FirewallRule{{From: "iot", To: "internet", Protocol: "tcp", Ports: []string{"22"}, Action: "drop"}}
	if !judged(was, &now) || judged(was, was) || judged(nil, was) {
		t.Error("when to look")
	}
	all := conns(t, browsing, fast, server, pinging, own, ssh)
	j := func(c *config.Config) *compile.Judge { return compile.NewJudge(c, nil, nil, nil) }
	if got := notAllowed(all, j(was), j(&now)); !reflect.DeepEqual(got, conns(t, fast, server)) {
		t.Errorf("%+v", got)
	}
	if got := notAllowed(all, j(&now), j(was)); len(got) != 0 {
		t.Errorf("allowing more ended %+v", got)
	}
}

func TestOthers(t *testing.T) {
	a := netip.MustParseAddr
	mine := map[netip.Addr]bool{a("10.0.10.1"): true, a("198.51.100.2"): true}
	all := conns(t, browsing, server, own, ssh, intruder, tunnel)
	got := others(all, mine, compile.Keep{Dev: "br0.10", Addresses: []netip.Addr{a("10.0.10.9")}})
	if !reflect.DeepEqual(got, conns(t, browsing, server, intruder, tunnel)) {
		t.Errorf("%+v", got)
	}
	got = others(all, mine, compile.Keep{Dev: "wg-home", Port: 51821})
	if !reflect.DeepEqual(got, conns(t, browsing, server, ssh, intruder)) {
		t.Errorf("%+v", got)
	}
}

// The kernel's own table, in a network namespace of its own: the test starts
// itself again in one.
func TestEndConnections(t *testing.T) {
	if os.Getenv("THERMO_OWN_NET") == "" {
		for _, p := range []string{"conntrack", "nft", "ping"} {
			if _, err := exec.LookPath(p); err != nil {
				t.Skip(err)
			}
		}
		if exec.Command("unshare", "-n", "conntrack", "-L").Run() != nil {
			t.Skip("not allowed to make a network namespace")
		}
		cmd := exec.Command("unshare", "-n", os.Args[0], "-test.run=^TestEndConnections$", "-test.v")
		cmd.Env = append(os.Environ(), "THERMO_OWN_NET=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	var b strings.Builder
	const many = 20000
	for i := range many {
		a := fmt.Sprintf("10.1.%d.%d", i>>8, i&255)
		fmt.Fprintf(&b, "-I -p udp -s %s -d 192.0.2.1 --sport 1000 --dport 53 -r 192.0.2.1 -q %s --reply-port-src 53 --reply-port-dst 1000 -t 600\n", a, a)
	}
	b.WriteString(`-I -p tcp -s 10.0.20.7 -d 192.0.2.9 --sport 5000 --dport 443 -r 192.0.2.9 -q 198.51.100.2 --reply-port-src 443 --reply-port-dst 5000 -t 600 --state ESTABLISHED
-I -p tcp -s 2001:db8::1 -d 2001:db8::2 --sport 5000 --dport 443 -r 2001:db8::2 -q 2001:db8::1 --reply-port-src 443 --reply-port-dst 5000 -t 600 --state ESTABLISHED
`)
	path := t.TempDir() + "/insert"
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("conntrack", "-R", path).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	// The tool cannot make these up.
	if out, err := exec.Command("sh", "-ec", `ip link set lo up
		nft 'table inet t { chain c { type filter hook output priority 0; ct state new accept; }; }'
		ping -c 1 127.0.0.1; ping -c 1 ::1`).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	all := connections()
	if len(all) != many+4 {
		t.Fatal(len(all))
	}
	// Everything but every tenth of the many.
	i := 0
	cut := slices.DeleteFunc(slices.Clone(all), func(x tracked) bool {
		if x.Protocol != "udp" {
			return false
		}
		i++
		return i%10 == 0
	})
	begin := time.Now()
	if err := endConnections(cut); err != nil {
		t.Error(err)
	}
	if d := time.Since(begin); d > 5*time.Second {
		t.Errorf("it took %s", d)
	} else {
		t.Logf("ended %d in %s", len(cut), d)
	}
	left := connections()
	if len(left) != many/10 || slices.ContainsFunc(left, func(x tracked) bool { return x.Protocol != "udp" }) {
		t.Errorf("%d are left", len(left))
	}
	if err := endConnections(cut); err != nil {
		t.Errorf("again: %v", err)
	}
}
