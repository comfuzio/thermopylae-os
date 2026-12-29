package compile

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/lists"
)

func load(t *testing.T) *config.Config {
	t.Helper()
	raw, err := os.ReadFile("../config/testdata/full.json")
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// program runs a real program on our output, if the machine has it.
func program(t *testing.T, stdin, name string, args ...string) {
	t.Helper()
	if _, err := exec.LookPath(name); err != nil {
		t.Skip(name + " is not installed")
	}
	cmd := exec.Command(name, args...)
	cmd.Stdin = strings.NewReader(stdin)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("%s: %s\n%s", name, out, stdin)
	}
}

func TestPPPoERules(t *testing.T) {
	c := load(t)
	w := c.WAN("wan1")
	*w = config.WAN{Port: "wan1", Path: 1, Addressing: "pppoe", Username: "u", Password: "topsecret", VLAN: 7, Tier: 1, Weight: 1, Check: w.Check}
	r := Ruleset(c)
	for _, want := range []string{`"ppp.1" : 0x01`, `0x01 . "ppp.1"`, `iifname "ppp.1" fib daddr`} {
		if !strings.Contains(r, want) {
			t.Errorf("missing: %s", want)
		}
	}
	if strings.Contains(r, `"wan1"`) || strings.Contains(r, "topsecret") {
		t.Error("the port itself carries no addresses, and rules no secrets")
	}
	program(t, r+GroupUpdate(c, map[string]bool{"wan1": true}, nil), "unshare", "-n", "nft", "--check", "-f", "-")
}

func TestNftAcceptsRuleset(t *testing.T) {
	c := load(t)
	for _, up := range []map[string]bool{{"wan1": true, "wan2": true}, {"wan2": true}, {}} {
		program(t, Ruleset(c)+GroupUpdate(c, up, nil), "unshare", "-n", "nft", "--check", "-f", "-")
	}
	program(t, Ruleset(c)+ListUpdate(c, lists.Snapshot), "unshare", "-n", "nft", "--check", "-f", "-")
	none := *c
	none.WANs, none.VPNs, none.Rules, none.Groups, none.Forwards = nil, nil, nil, nil, nil // the rescue configuration
	program(t, Ruleset(&none)+GroupUpdate(&none, nil, nil), "unshare", "-n", "nft", "--check", "-f", "-")
}

func TestGroups(t *testing.T) {
	c := load(t)
	groups := map[string]config.Group{}
	for _, g := range c.AllGroups() {
		groups[g.Name] = g
	}
	both, one, none := map[string]bool{"wan1": true, "wan2": true}, map[string]bool{"wan2": true}, map[string]bool{}
	split := "meta nfproto ipv4 ct mark set jhash ip saddr . ip daddr mod 3 map { 0-1 : 0x01, 2 : 0x02 }"
	for _, x := range []struct {
		group string
		up    map[string]bool
		want  string
	}{
		{"default", both, split},
		{"default", one, "ct mark set 0x02"},
		{"default", none, split}, // keeps trying
		{"private", both, "ct mark set 0x01"},
		{"private", one, "counter drop"},     // kill-switch: never another way
		{"hidden_net", both, "counter drop"}, // its VPN is down
		{"hidden_net", map[string]bool{"mullvad": true}, "ct mark set 0x0a"},
		{"backup", both, "ct mark set 0x01"},
		{"backup", one, "ct mark set 0x02"},
		{"backup", none, "goto group_default"},
	} {
		if got := GroupRules(c, groups[x.group], x.up, nil); len(got) != 1 || got[0] != x.want {
			t.Errorf("%s %v: got %q, want %q", x.group, x.up, got, x.want)
		}
	}
}

func TestFixedAddresses(t *testing.T) {
	c := load(t)
	if strings.Contains(Ruleset(c), "table bridge") {
		t.Error("a table for ports that nobody asked for")
	}
	a := netip.MustParseAddr("10.0.10.7")
	c.Network("lan").DHCP.Fixed = []config.Fixed{{MAC: "02:00:00:00:00:0a", Address: a, Name: "Printer"}, {MAC: "02:00:00:00:00:0b", Address: a.Next(), Port: "lan1"}}
	r := Ruleset(c)
	if !strings.Contains(r, `ether saddr 02:00:00:00:00:0b iifname != { "lan1" } counter drop`) || strings.Contains(r, "02:00:00:00:00:0a") {
		t.Error(r)
	}
	var k struct {
		Dhcp4 struct {
			Subnet4 []struct {
				ID           int                 `json:"id"`
				Renew        int                 `json:"renew-timer"`
				Reservations []map[string]string `json:"reservations"`
			} `json:"subnet4"`
		}
	}
	if err := json.Unmarshal(kea(c), &k); err != nil {
		t.Fatal(err)
	}
	for _, s := range k.Dhcp4.Subnet4 {
		if s.Renew < 60 || s.Renew > 900 || (s.ID == c.Network("lan").VLAN) != (len(s.Reservations) == 2) {
			t.Errorf("%+v", s)
		}
	}
}

func TestKea(t *testing.T) {
	if !json.Valid(kea(load(t))) {
		t.Error("not JSON")
	}
	if HasDHCP(&config.Config{}) || !HasDHCP(load(t)) {
		t.Error("HasDHCP")
	}
}

// Your own devices reach a forward by the public address. One limited to lists
// stays limited. The router's own address in the LAN stays its own.
func TestHairpin(t *testing.T) {
	c := load(t)
	r := Ruleset(c)
	for _, want := range []string{
		"set addr_1 { type ipv4_addr; elements = { 198.51.100.2 } }", // static
		"set addr_2 { type ipv4_addr; }",                             // DHCP: filled at run time
		"set addr_10 { type ipv4_addr; elements = { 10.64.0.2 } }",   // a VPN
		// Limited to lists: the network that manages the router, and the listed addresses.
		`iifname { "br0.10" } ip daddr @addr_1 tcp dport 443 dnat ip to 10.0.10.5:443`,
		"iifname @lan_ifs ip saddr @list_web_visitors ip daddr @addr_1 tcp dport 443 dnat ip to 10.0.10.5:443",
		"iifname @lan_ifs ip saddr @list_office ip daddr @addr_1 tcp dport 443 dnat ip to 10.0.10.5:443",
		// Open to everyone: every network.
		"iifname @lan_ifs ip daddr @addr_1 tcp dport 8443 dnat ip to 10.0.10.5:443",
		"oifname @lan_ifs ct status dnat ip saddr @lan_nets masquerade",
	} {
		if !strings.Contains(r, want) {
			t.Errorf("missing: %s", want)
		}
	}
	if strings.Contains(r, "iifname @lan_ifs ip daddr @addr_1 tcp dport 443 dnat") {
		t.Error("a guest or IoT network would get around the lists of the forward")
	}
	if strings.Contains(r, "iifname @lan_ifs fib daddr type local tcp dport 443 dnat") {
		t.Error("the router's own web interface on its LAN address would be forwarded away")
	}
	u := AddressUpdate(c, "wan2", netip.MustParseAddr("203.0.113.40")) + AddressUpdate(c, "wan2", netip.Addr{})
	program(t, r+u, "unshare", "-n", "nft", "--check", "-f", "-")
}

func TestFirewallLists(t *testing.T) {
	r := Ruleset(load(t))
	for _, want := range []string{
		`iifname "br0.10" oifname @egress_ifs ip daddr @list_office tcp dport { 443 } accept`,
		`iifname "br0.10" oifname @egress_ifs ip daddr @list_web_visitors tcp dport { 443 } accept`,
	} {
		if !strings.Contains(r, want) {
			t.Errorf("missing: %s", want)
		}
	}
}

func TestTailscaleRules(t *testing.T) {
	c := load(t)
	if strings.Contains(Ruleset(c), config.TailscaleDev) {
		t.Error("rules for Tailscale without Tailscale")
	}
	lan := c.Networks[0]
	c.Packages = []config.Package{{Name: "tailscale", Version: "1"}}
	c.Tailscale = &config.Tailscale{Networks: []string{lan.Name}}
	r := Ruleset(c)
	for _, want := range []string{
		fmt.Sprintf("iifname \"tailscale0\" ip saddr 100.64.0.0/10 oifname %q accept", lan.Dev()),
		fmt.Sprintf("iifname \"tailscale0\" ip6 saddr fd7a:115c:a1e0::/48 oifname %q accept", lan.Dev()),
	} {
		if !strings.Contains(r, want) {
			t.Errorf("missing: %s", want)
		}
	}
	if strings.Count(r, config.TailscaleDev) != 2 {
		t.Error("only the named network should be open")
	}
	c.Tailscale.Manage = true
	r = Ruleset(c)
	if !strings.Contains(r, `iifname "tailscale0" ip saddr 100.64.0.0/10 tcp dport { 22, 443 } accept`) ||
		!strings.Contains(r, `iifname "tailscale0" ip6 saddr fd7a:115c:a1e0::/48 tcp dport { 22, 443 } accept`) || strings.Count(r, config.TailscaleDev) != 4 {
		t.Error("managing opens SSH and the web interface only")
	}
	assertOverlaySources(t, r, config.TailscaleDev)
}

func TestNetBirdRules(t *testing.T) {
	c := load(t)
	if strings.Contains(Ruleset(c), `"wt0"`) {
		t.Error("rules for NetBird without NetBird")
	}
	lan := c.Networks[0]
	c.Packages = []config.Package{{Name: "netbird", Version: "1"}}
	c.NetBird = &config.NetBird{}
	if strings.Contains(Ruleset(c), `"wt0"`) {
		t.Error("nothing is open to NetBird by default")
	}
	c.NetBird = &config.NetBird{Manage: true, Networks: []string{lan.Name}}
	r := Ruleset(c)
	for _, want := range []string{
		fmt.Sprintf("iifname \"wt0\" ip saddr 100.64.0.0/10 oifname %q accept", lan.Dev()),
		`iifname "wt0" ip saddr 100.64.0.0/10 tcp dport { 22, 443 } accept`,
	} {
		if !strings.Contains(r, want) {
			t.Errorf("missing: %s", want)
		}
	}
	if strings.Count(r, `"wt0"`) != 2 {
		t.Error("NetBird runs without IPv6, so there is one rule per permission")
	}
	assertOverlaySources(t, r, config.NetBirdDev)

	// Next to Tailscale: each only from its own addresses.
	c.NetBird.Range = netip.MustParsePrefix("10.100.0.0/16")
	c.Tailscale = &config.Tailscale{Manage: true, Networks: []string{lan.Name}}
	for line := range strings.Lines(Ruleset(c)) {
		if strings.Contains(line, `iifname "wt0"`) && !strings.Contains(line, "ip saddr 10.100.0.0/16 ") ||
			strings.Contains(line, `iifname "tailscale0"`) && strings.Contains(line, "ip saddr") && !strings.Contains(line, "ip saddr 100.64.0.0/10 ") {
			t.Errorf("not its own addresses: %s", line)
		}
	}
	// Or both in the same large range, each in its own part.
	c.NetBird.Range, c.Tailscale.Range = netip.MustParsePrefix("100.91.0.0/16"), netip.MustParsePrefix("100.64.0.0/16")
	r = Ruleset(c)
	if strings.Contains(r, "saddr 100.64.0.0/10") || strings.Count(r, `iifname "tailscale0" ip saddr 100.64.0.0/16 `) != 2 || strings.Count(r, `iifname "wt0" ip saddr 100.91.0.0/16 `) != 2 {
		t.Error("each should be let in from its own part only")
	}
	if r := Ruleset(c); strings.Count(r, `"wt0"`) != 2 || strings.Count(r, `"tailscale0"`) != 4 {
		t.Error("rules are missing with both")
	}
}

// The agent's port opens for the Zabbix server only, and only where it asks.
func TestZabbixRules(t *testing.T) {
	c := load(t)
	lan := c.Networks[0]
	c.Packages = []config.Package{{Name: "zabbix", Version: "1"}}
	if strings.Contains(Ruleset(c), "10050") {
		t.Error("nobody was named")
	}
	c.Zabbix = &config.Zabbix{Server: "10.0.10.5", Send: true, Key: strings.Repeat("5a", 32)}
	if strings.Contains(Ruleset(c), "10050") {
		t.Error("an agent that only sends needs no open port")
	}
	c.Zabbix.From = []string{lan.Name}
	want := fmt.Sprintf("iifname { %q } ip saddr 10.0.10.5 tcp dport 10050 accept", lan.Dev())
	if r := Ruleset(c); strings.Count(r, "10050") != 1 || !strings.Contains(r, want) {
		t.Error("the firewall has not only", want)
	}
}

func TestZeroTierRules(t *testing.T) {
	c := load(t)
	lan := c.Networks[0]
	c.Packages = []config.Package{{Name: "zerotier", Version: "1"}}
	c.ZeroTier = []config.ZeroTierNet{{Name: "lab", ID: "8056c2e21c000002", Range: netip.MustParsePrefix("10.147.18.0/24")}}
	if strings.Contains(Ruleset(c), `"zt-lab"`) {
		t.Error("nothing is open to a ZeroTier network by default")
	}
	c.ZeroTier = append(c.ZeroTier, config.ZeroTierNet{Name: "office", ID: "8056c2e21c000001", Range: netip.MustParsePrefix("10.147.17.0/24"), Manage: true, Networks: []string{lan.Name}})
	r := Ruleset(c)
	for _, want := range []string{
		fmt.Sprintf("iifname \"zt-office\" ip saddr 10.147.17.0/24 oifname %q accept", lan.Dev()),
		`iifname "zt-office" ip saddr 10.147.17.0/24 tcp dport { 22, 443 } accept`,
	} {
		if !strings.Contains(r, want) {
			t.Errorf("missing: %s", want)
		}
	}
	if strings.Count(r, `"zt-office"`) != 2 || strings.Contains(r, `"zt-lab"`) {
		t.Error("each ZeroTier network gets only what it is allowed")
	}
	assertOverlaySources(t, r, "zt-office")
}

// assertOverlaySources fails if a rule takes a mesh VPN's interface without
// checking the source: its server could let a peer send from any address.
func assertOverlaySources(t *testing.T, r, dev string) {
	t.Helper()
	for _, l := range strings.Split(r, "\n") {
		if strings.Contains(l, fmt.Sprintf("iifname %q", dev)) && !strings.Contains(l, " saddr ") {
			t.Errorf("no source check: %s", strings.TrimSpace(l))
		}
	}
}

func TestProviderService(t *testing.T) {
	c := load(t)
	c.WANs = append(c.WANs, config.WAN{Port: "wan1", Name: "voice", Path: 77, VLAN: 837, Addressing: "dhcp", Only: []netip.Prefix{netip.MustParsePrefix("10.99.0.0/16")}, Tier: 1, Weight: 1})
	r := Ruleset(c)
	choose := r[strings.Index(r, "chain choose_path {"):]
	if !strings.HasPrefix(choose, "chain choose_path {\n    ip daddr @service_77 ct mark set 0x4d return\n") || !strings.Contains(r, "elements = { 10.99.0.0/16 } }") {
		t.Error("the service's addresses must come before all rules")
	}
	// Its own traffic, and answers to the DNS questions about it.
	if strings.Count(r, "ct mark set 0x4d") != 2 || !strings.Contains(r, `oifname "isp.77" ct mark 0 ct mark set 0x4d`) {
		t.Error("nothing else may use the service")
	}
	program(t, r, "nft", "-c", "-f", "-")
}

func TestProviderNames(t *testing.T) {
	c := &config.Config{WANs: []config.WAN{{Port: "wan1", Path: 1}, {Port: "wan1", Name: "voice", Path: 2, Domains: []string{"ims.example.gr"}}}}
	with := WANDNS(c, func(w *config.WAN) []netip.Addr {
		if w.Name == "voice" {
			return []netip.Addr{netip.MustParseAddr("10.99.7.53")}
		}
		return nil
	})
	if !strings.Contains(with, "name: \"ims.example.gr\"\n  forward-first: no\n  forward-addr: 10.99.7.53\n") || strings.Contains(with, "refuse") {
		t.Error(with)
	}
	without := WANDNS(c, func(*config.WAN) []netip.Addr { return nil })
	if !strings.Contains(without, `local-zone: "ims.example.gr" always_refuse`) || strings.Contains(without, "forward") {
		t.Error("without a server, nobody may be asked:\n" + without)
	}
}

func TestTV(t *testing.T) {
	c := load(t)
	c.WANs = append(c.WANs, config.WAN{Port: "wan1", Name: "tv", Path: 78, VLAN: 836, Addressing: "dhcp", Only: []netip.Prefix{netip.MustParsePrefix("10.36.0.0/16")}, TV: []string{c.Networks[0].Name}})
	r := Ruleset(c)
	dev := c.Networks[0].Dev()
	if !strings.Contains(r, fmt.Sprintf(`iifname "isp.78" ip daddr 224.0.0.0/4 oifname { %q } meta l4proto udp accept`, dev)) {
		t.Error("streams must reach the network that asked for them, and no other")
	}
	if !strings.Contains(r, fmt.Sprintf(`iifname { "isp.78", %q } meta l4proto igmp accept`, dev)) {
		t.Error("the router must hear who asks for a channel")
	}
	program(t, r, "unshare", "-n", "nft", "--check", "-f", "-")
	c.WANs = c.WANs[:len(c.WANs)-1]
	if r := Ruleset(c); strings.Contains(r, "igmp") || strings.Contains(r, "224.0.0.0/4") {
		t.Error("without TV, nothing of it")
	}
}

func TestContainerRules(t *testing.T) {
	c := load(t)
	r := Ruleset(c)
	for _, want := range []string{
		`set lan_ifs { type ifname; elements = { "br0.10", "br0.20", "ct-apps" } }`,
		`iifname { "br0.10", "br0.20" } oifname "ct-apps" ip daddr 10.89.0.10 tcp dport { 80, 8000-8100 } accept`,
		`iifname { "br0.10", "br0.20" } oifname "ct-apps" ip daddr 10.89.0.10 udp dport { 53 } accept`,
		`iifname "wan2" fib daddr type local tcp dport 8080 dnat ip to 10.89.0.10:80`,
	} {
		if !strings.Contains(r, want) {
			t.Errorf("missing: %s", want)
		}
	}
	if strings.Contains(r, "10.89.0.11") {
		t.Error("a stopped container is not reachable")
	}
	// Never the router's own SSH or web interface, and never another network by itself.
	for _, l := range strings.Split(r, "\n") {
		if strings.Contains(l, "dport { 22, 443 }") && strings.Contains(l, "ct-apps") || strings.Contains(l, `iifname "ct-apps"`) {
			t.Errorf("too open: %s", l)
		}
	}
	if !strings.Contains(string(kea(c)), "br0.10") || strings.Contains(string(kea(c)), "ct-apps") {
		t.Error("no DHCP for containers")
	}
	if !strings.Contains(unbound(c), "interface: 10.89.0.1\n  access-control: 10.89.0.0/24 allow") {
		t.Error("containers ask the router for names")
	}
	program(t, r+GroupUpdate(c, map[string]bool{"wan1": true, "wan2": true}, nil), "unshare", "-n", "nft", "--check", "-f", "-")
}

func TestFastPath(t *testing.T) {
	c := load(t)
	only := []netip.Prefix{netip.MustParsePrefix("10.99.0.0/16")}
	c.WANs = []config.WAN{{Port: "wan1", Path: 1}, {Port: "wan2", Path: 2, DownKbit: 1000, UpKbit: 1000},
		{Port: "wan3", Path: 3, VLAN: 835, Addressing: "pppoe"}, {Port: "wan3", Name: "voice", Path: 4, VLAN: 837, Only: only},
		{Port: "wan4", Path: 5}, {Port: "wan4", Name: "two", Path: 6, VLAN: 9}, {Port: "wan5", Path: 7}}
	c.Through = []config.Through{{Name: "tv", Port: "wan5", VLAN: 836}}
	ports, devs := FastPorts(c)
	for _, x := range []string{"wan1", "wan3"} {
		if !slices.Contains(ports, x) {
			t.Errorf("%s is missing: %v", x, ports)
		}
	}
	for _, x := range []string{"wan2", "wan4", "wan5"} { // shaped, two ways to the internet, TV
		if slices.Contains(ports, x) {
			t.Errorf("%s must stay on the normal way: %v", x, ports)
		}
	}
	if len(devs) != len(c.Networks)+2 || !slices.Contains(devs, "ppp.3") || !slices.Contains(devs, c.Networks[0].Dev()) {
		t.Errorf("networks and plain WANs, and no VPNs: %v", devs)
	}
	c = load(t)
	r := Ruleset(c)
	if jump, est := strings.Index(r, "jump fast_path"), strings.Index(r, "ct state established,related accept"); jump < 0 || jump > est || strings.Index(r, "ip6 saddr . iifname != @lan_src6") > jump {
		t.Error("after the source check, before everything known is accepted")
	}
	if strings.Contains(r, "flow add") || strings.Contains(r, "flowtable") {
		t.Error("the ruleset must load on kernels without a fast path")
	}
	if f := FastPath([]string{"lan1", "wan1"}, []string{"br0.10", "wan1"}); !strings.Contains(f, `devices = { "lan1", "wan1" }`) || !strings.Contains(f, `iifname { "br0.10", "wan1" } oifname { "br0.10", "wan1" } flow add @fast`) || strings.Contains(FastPath(nil, nil), "flow add") {
		t.Error(f)
	}
	c.FastPath = "off"
	if ports, _ := FastPorts(c); len(ports) > 0 {
		t.Error("it is off")
	}
}

// The fast path would carry connections past the forward chain where Suricata's
// IPS queue sits, and past what it reads off the cards in IDS mode. So while
// Suricata is on, in either mode, no card takes the fast path.
func TestFastPathOffWithSuricata(t *testing.T) {
	c := load(t)
	if p, d := FastPorts(c); len(p) == 0 || len(d) == 0 {
		t.Fatalf("without Suricata some cards should be fast, got %v %v", p, d)
	}
	c.Packages = append(c.Packages, config.Package{Name: "suricata", Version: "1.0"})
	for _, mode := range []string{"", "ids", "ips"} {
		c.Suricata = &config.Suricata{Mode: mode}
		if p, d := FastPorts(c); p != nil || d != nil {
			t.Errorf("Suricata mode %q: the fast path is still on: ports=%v devs=%v", mode, p, d)
		}
		if strings.Contains(FastPath(FastPorts(c)), "flow add") {
			t.Errorf("Suricata mode %q: a flow-offload rule was produced", mode)
		}
	}
}

// A public name must not lead into your networks, in whichever form the address is written.
func TestResolverRefusesPrivateAnswers(t *testing.T) {
	var refused []netip.Prefix
	for _, l := range strings.Split(unbound(load(t)), "\n") {
		if x, ok := strings.CutPrefix(l, "  private-address: "); ok {
			refused = append(refused, netip.MustParsePrefix(x))
		}
	}
	refuses := func(s string) bool {
		a := netip.MustParseAddr(s)
		return slices.ContainsFunc(refused, func(p netip.Prefix) bool { return p.Contains(a) })
	}
	for _, a := range []string{"10.0.10.1", "192.168.1.1", "100.64.0.1", "::1", "fe80::1", "fd00::1", "64:ff9b::a00:a01"} {
		if !refuses(a) {
			t.Errorf("%s is handed out", a)
		}
	}
	if !slices.Contains(refused, netip.MustParsePrefix("::ffff:0:0/96")) { // netip never matches these
		t.Error("IPv4 addresses written as IPv6 are handed out")
	}
	// A Pi-hole answers 0.0.0.0 and :: for blocked names, and blocklists for mail 127.0.0.x.
	for _, a := range []string{"0.0.0.0", "::", "127.0.0.2", "192.0.2.80", "2001:db8::1"} {
		if refuses(a) {
			t.Errorf("%s is refused", a)
		}
	}
}

// A device that is turned off has no way anywhere, whatever it could reach before.
func TestPeerTurnedOff(t *testing.T) {
	c := load(t)
	c.WireGuard = config.WireGuards{{Name: "home", Port: 51820, Range: netip.MustParsePrefix("10.100.0.0/24"), Range6: config.WireGuardRange6,
		Peers: []config.Peer{{Name: "phone", Address: netip.MustParseAddr("10.100.0.2"), Reach: config.ReachAll}}}}
	has := func() bool { return strings.Contains(strings.Join(peerForward(c), "\n"), "10.100.0.2") }
	if !has() {
		t.Fatal("a device that may reach everything has no rule")
	}
	c.WireGuard[0].Peers[0].Off = true
	if has() {
		t.Error("a device that is turned off still has a rule")
	}
}

// Each server has its own port, rules and count; one that is off has none.
func TestWireGuardServers(t *testing.T) {
	c := load(t)
	server := func(name string, port int, net, net6, dev string) config.WireGuard {
		return config.WireGuard{Name: name, Port: port, Range: netip.MustParsePrefix(net), Range6: netip.MustParsePrefix(net6),
			Peers: []config.Peer{{Name: "x", Address: netip.MustParseAddr(dev), Reach: config.ReachAll}}}
	}
	c.WireGuard = config.WireGuards{server("family", 51820, "10.100.0.0/24", "fd3c:9e4b:1a07::/64", "10.100.0.2"), server("work", 51821, "10.101.0.0/24", "fd3c:9e4b:1a07:1::/64", "10.101.0.2"), server("old", 51822, "10.102.0.0/24", "fd3c:9e4b:1a07:2::/64", "10.102.0.2")}
	c.WireGuard[2].Off = true
	c.WireGuard[1].WANs = []string{c.WANs[0].ID()}
	r := Ruleset(c)
	program(t, r+GroupUpdate(c, map[string]bool{"wan1": true}, nil), "unshare", "-n", "nft", "--check", "-f", "-")
	for _, want := range []string{
		"udp dport 51820 accept", `iifname { "` + c.WANs[0].Dev() + `" } udp dport 51821 accept`,
		"udp dport 51821 limit rate over 1000/second burst 1000 packets counter name wg_flood_work drop",
		"udp dport 51821 update @wg_from4_work { ip saddr }", "counter wg_flood_family { }",
		`iifname "wgs-work" ip saddr 10.101.0.2 `, `iifname { "wgs-family", "wgs-work" } oifname @egress_ifs counter drop`,
		`iifname "wgs-work" ip saddr 10.101.0.0/24 tcp dport { 22, 443 } accept`,
	} {
		if !strings.Contains(r, want) {
			t.Errorf("missing: %s", want)
		}
	}
	if strings.Contains(r, "51822") || strings.Contains(r, "10.102.0") || strings.Contains(r, "wgs-old") {
		t.Error("a server that is off has rules")
	}
}

func TestControllers(t *testing.T) {
	c := load(t)
	x := &c.Containers[0]
	x.Address = netip.MustParseAddr("10.89.0.30")
	if strings.Contains(string(kea(c))+unbound(c), "unifi") || strings.Contains(string(kea(c)), "vendor-encapsulated") {
		t.Error("nobody asked for a controller")
	}
	c.Controllers = []config.Controller{{Kind: config.UniFi, Container: x.Name, Networks: []string{"lan"}}, {Kind: config.Omada, Container: x.Name, Networks: []string{"lan"}}}
	var k struct {
		Dhcp4 struct {
			Subnet4 []struct {
				Interface  string
				OptionData []struct{ Name, Data string } `json:"option-data"`
			}
		}
	}
	if err := json.Unmarshal(kea(c), &k); err != nil {
		t.Fatal(err)
	}
	for _, n := range k.Dhcp4.Subnet4 {
		got := map[string]string{}
		for _, o := range n.OptionData {
			got[o.Name] = o.Data
		}
		lan := n.Interface == c.Network("lan").Dev()
		if (got["vendor-encapsulated-options"] == "01040A59001E") != lan || (got["capwap-ac-v4"] == "10.89.0.30") != lan {
			t.Errorf("%s: %v", n.Interface, got)
		}
	}
	if !strings.Contains(unbound(c), `local-data: "unifi. 60 IN A 10.89.0.30"`) {
		t.Error("the name unifi")
	}
}

func TestTFTP(t *testing.T) {
	c := load(t)
	if strings.Contains(Ruleset(c), "dport 69") || strings.Contains(string(kea(c)), "tftp") {
		t.Error("nobody asked for files")
	}
	c.TFTP = &config.TFTP{Networks: []string{"lan"}}
	c.Network("lan").DHCP.TFTP = "router"
	var k struct {
		Dhcp4 struct {
			Subnet4 []struct {
				Interface  string
				OptionData []struct {
					Name, Data string
					Code       int
				} `json:"option-data"`
			}
		}
	}
	if err := json.Unmarshal(kea(c), &k); err != nil {
		t.Fatal(err)
	}
	a := c.Network("lan").Address.Addr()
	for _, n := range k.Dhcp4.Subnet4 {
		found := 0
		for _, o := range n.OptionData {
			if o.Code == 150 && o.Data == fmt.Sprintf("%X", a.As4()) || o.Name == "tftp-server-name" && o.Data == a.String() {
				found++
			}
		}
		if (found == 2) != (n.Interface == c.Network("lan").Dev()) {
			t.Errorf("%s: %+v", n.Interface, n.OptionData)
		}
	}
	if want := fmt.Sprintf("iifname { %q } udp dport 69 accept", c.Network("lan").Dev()); strings.Count(Ruleset(c), "dport 69") != 1 || !strings.Contains(Ruleset(c), want) {
		t.Error("the firewall has not only", want)
	}
}
