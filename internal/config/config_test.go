package config

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestFull(t *testing.T) {
	raw, err := os.ReadFile("testdata/full.json")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Parse(c.JSON())
	if err != nil || !bytes.Equal(again.JSON(), c.JSON()) {
		t.Errorf("does not survive writing and reading: %v", err)
	}

	// Each change must be refused, with a message that names the problem.
	for _, x := range []struct{ old, new, want string }{
		{`"role": "lan", "network": "lan"`, `"role": "lan"`, "exactly one network"},
		{`"management": true, `, ``, "lock yourself out"},
		{`10.0.20.1/24`, `10.0.10.129/25`, "overlap"},
		{`"vlan": 20`, `"vlan": 10`, "used twice"},
		{`02:00:00:00:00:02`, `02:00:00:00:00:01`, "used twice"},
		{`"path": 2`, `"path": 1`, "used twice"},
		{`10.0.10.200`, `10.0.11.200`, "DHCP range"},
		{`10.0.10.100`, `10.0.10.1`, "contains the gateway"},
		{`"gateway": "198.51.100.1", `, ``, "needs an IPv4 address and gateway"},
		{`"via": "wan2"`, `"via": "wan9"`, "not a WAN or group"},
		{`"8000-8100"`, `"8100-8000"`, "not valid"},
		{`"to": "10.0.10.5"`, `"to": "10.0.99.5"`, "not a device"},
		{`9.9.9.9@dns.quad9.net`, `9.9.9.9@a\nserver:`, "must look like"},
		{`"name": "lan1"`, `"name": "br0"`, "not valid"},
		{`"name": "private"`, `"name": "x { }"`, "not valid"},
		{`"from": ["web_visitors"`, `"from": ["nobody"`, "does not exist"},
		{`"cloudflare"`, `"cloudfare"`, "no premade list"},
		{`"192.0.2.7"`, `"192.0.2.7 }"`, "not an address"},
		{`"192.0.2.7"`, `"0.0.0.0/0"`, "not an IPv4"},
		{`"hostname"`, `"hostnam"`, "unknown field"},
		{`"to": "iot", "action"`, `"to": "iot", "protocol": "tcp; drop", "action"`, "unknown protocol"},
	} {
		changed := strings.Replace(string(raw), x.old, x.new, 1)
		if changed == string(raw) {
			t.Fatalf("%q is not in the example", x.old)
		}
		if _, err := Parse([]byte(changed)); err == nil || !strings.Contains(err.Error(), x.want) {
			t.Errorf("%s -> %s: got %v, want %q", x.old, x.new, err, x.want)
		}
	}
}
