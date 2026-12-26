package compile

import (
	"net/netip"
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/countries"
)

func abroad() *config.Config {
	a := netip.MustParseAddr
	return &config.Config{
		Ports:    []config.Port{{Name: "wan1", Role: "wan"}},
		WANs:     []config.WAN{{Port: "wan1", Path: 1, Addressing: "dhcp"}},
		Networks: []config.Network{{Name: "lan", VLAN: 10, Address: netip.MustParsePrefix("10.0.10.1/24")}, {Name: "iot", VLAN: 20, Address: netip.MustParsePrefix("10.0.20.1/24")}},
		Forwards: []config.Forward{
			{WAN: "wan1", Protocol: "tcp", Port: 80, To: a("10.0.10.5"), ToPort: 8080},
			{WAN: "wan1", Protocol: "tcp", Port: 443, To: a("10.0.10.5"), ToPort: 8443, Countries: config.CountryRule{Only: []string{"GR", "DE"}}},
			{WAN: "wan1", Protocol: "udp", Port: 443, To: a("10.0.10.5"), ToPort: 8443, Countries: config.CountryRule{Except: []string{"FR"}}}},
		Countries: &config.Countries{Networks: []config.NetworkCountries{{Network: "iot", Block: []string{"DE", "GR"}}}, Allow: []string{"203.0.113.7"}},
	}
}

func TestCountryTable(t *testing.T) {
	asked := []string{}
	s := CountryTable(abroad(), func(codes []string) (v4, v6 []countries.Range) {
		asked = append(asked, strings.Join(codes, " "))
		return []countries.Range{{First: netip.MustParseAddr("2.0.0.0"), Last: netip.MustParseAddr("2.0.0.9")}}, nil
	})
	if got := strings.Join(asked, ","); got != "DE GR,FR" {
		t.Errorf("the same countries are loaded twice, or not at all: %s", got)
	}
	for _, x := range []string{
		`iifname { "wan1" } ct state new fib daddr type local tcp dport 443 jump rule1`,
		"ip saddr @c1_4 return\n    ip6 saddr @c1_6 return\n    counter name rule1",       // only
		"ip saddr != @c2_4 return\n    ip6 saddr != @c2_6 return\n    counter name rule2", // except
		"ip daddr != @c1_4 return\n    ip6 daddr != @c1_6 return\n    counter name rule3",
		`oifname @wans ct state new jump rule3`,
		"203.0.113.7/32", "10.0.0.0/8",
		"add element inet thermopylae_countries c1_4 { 2.0.0.0-2.0.0.9 }",
	} {
		if !strings.Contains(s, x) {
			t.Errorf("missing: %s\n%s", x, s)
		}
	}
	for _, x := range []string{" accept\n", "dport 80 "} { // it may only refuse
		if strings.Contains(strings.ReplaceAll(s, "policy accept;", ""), x) {
			t.Errorf("has %q", x)
		}
	}
	if s := CountryTable(&config.Config{}, nil); s != NoCountries {
		t.Errorf("without rules: %s", s)
	}
}

func TestJudgeCountries(t *testing.T) {
	where := func(a netip.Addr) string {
		return map[string]string{"2.0.0.1": "GR", "3.0.0.1": "FR", "203.0.113.7": "FR", "2001:db8::1": "DE", "10.0.10.7": "GR"}[a.String()]
	}
	j := NewJudge(abroad(), nil, nil, where)
	for _, x := range []struct {
		proto, from, to, target string
		port                    int
		want                    bool
	}{
		{"tcp", "2.0.0.1", "198.51.100.2", "10.0.10.5", 443, true},
		{"tcp", "3.0.0.1", "198.51.100.2", "10.0.10.5", 443, false},
		{"tcp", "4.0.0.1", "198.51.100.2", "10.0.10.5", 443, false}, // in no country
		{"tcp", "203.0.113.7", "198.51.100.2", "10.0.10.5", 443, true},
		{"tcp", "10.0.10.7", "198.51.100.2", "10.0.10.5", 443, true},
		{"tcp", "3.0.0.1", "198.51.100.2", "10.0.10.5", 80, true},
		{"udp", "3.0.0.1", "198.51.100.2", "10.0.10.5", 443, false},
		{"udp", "4.0.0.1", "198.51.100.2", "10.0.10.5", 443, true},
		{"tcp", "10.0.20.7", "2.0.0.1", "", 443, false},
		{"tcp", "10.0.20.7", "2001:db8::1", "", 443, false},
		{"tcp", "10.0.20.7", "3.0.0.1", "", 443, true},
		{"tcp", "10.0.20.7", "4.0.0.1", "", 443, true},
		{"tcp", "10.0.10.7", "2.0.0.1", "", 443, true}, // another network
	} {
		if x.target == "" {
			x.target = x.to
		}
		c := Conn{Protocol: x.proto, From: netip.MustParseAddr(x.from), To: netip.MustParseAddr(x.to), Port: x.port, Target: netip.MustParseAddr(x.target)}
		if is := j.Allows(c); is != x.want {
			t.Errorf("%+v: %v", x, is)
		}
	}
}
