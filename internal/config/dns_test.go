package config

import (
	"net/netip"
	"os"
	"strings"
	"testing"
)

func TestOwnDNS(t *testing.T) {
	raw, err := os.ReadFile("testdata/full.json")
	if err != nil {
		t.Fatal(err)
	}
	try := func(tls []string, servers ...string) string {
		c, err := Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		c.DNS = DNS{TLSUpstreams: tls}
		for _, s := range servers {
			c.DNS.Servers = append(c.DNS.Servers, netip.MustParseAddr(s))
		}
		if _, err = Parse(c.JSON()); err != nil {
			return err.Error()
		}
		return ""
	}
	for _, x := range []struct {
		tls     []string
		servers []string
		want    string
	}{
		{nil, []string{"192.168.50.2"}, ""},
		{nil, []string{"10.0.10.5", "192.0.2.53"}, ""}, // also in a network of the router
		{EncryptedDNS, []string{"192.168.50.2"}, "either"},
		{[]string{"9.9.9.9@d"}, nil, "must look like"}, // half typed
		{[]string{"9.9.9.9@9.9.9.9"}, nil, "must look like"},
		{[]string{"9.9.9.9@dns.quad9.net"}, nil, ""},
		{nil, []string{"10.0.10.1"}, "itself"},
		{nil, []string{"198.51.100.2"}, "itself"},
		{nil, []string{"127.0.0.1"}, "must be"},
		{nil, []string{"0.0.0.0"}, "must be"},
		{nil, []string{"fd00::1"}, "must be"},
		{nil, []string{"192.0.2.1", "192.0.2.1"}, "twice"},
		{nil, []string{"192.0.2.1", "192.0.2.2", "192.0.2.3", "192.0.2.4", "192.0.2.5"}, "at most"},
	} {
		if got := try(x.tls, x.servers...); (got == "") != (x.want == "") || !strings.Contains(got, x.want) {
			t.Errorf("%v %v: %q, want %q", x.tls, x.servers, got, x.want)
		}
	}
}
