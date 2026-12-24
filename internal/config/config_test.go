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
		{`"via": "wan2"`, `"via": "wan9"`, "not a WAN, VPN or group"},
		{`"8000-8100"`, `"8100-8000"`, "not valid"},
		{`"to": "10.0.10.5"`, `"to": "10.0.99.5"`, "not a device"},
		{`9.9.9.9@dns.quad9.net`, `9.9.9.9@a\nserver:`, "must look like"},
		{`"name": "lan1"`, `"name": "br0"`, "not valid"},
		{`"type": "discord"`, `"type": "pager"`, "not known"},
		{`https://discord.com/api/webhooks/1/example`, `http://discord.com/api/webhooks/1/example`, "https://"},
		{`"events": ["wan.down", "wan.up", "config.failed"]`, `"events": ["wan.sideways"]`, "not a kind of alert"},
		{`"events": ["wan.down", "wan.up", "config.failed"]`, `"events": []`, "at least one"},
		{`"name": "private"`, `"name": "x { }"`, "not valid"},
		{`"from": ["web_visitors"`, `"from": ["nobody"`, "does not exist"},
		{`"cloudflare"`, `"cloudfare"`, "no premade list"},
		{`"192.0.2.7"`, `"192.0.2.7 }"`, "not an address"},
		{`"192.0.2.7"`, `"0.0.0.0/0"`, "not an IPv4"},
		{`"path": 10`, `"path": 2`, "used twice"},
		{`vpn.example.com:51820`, `vpn.example.com`, "endpoint"},
		{`vpn.example.com:51820`, `x\nPostUp=reboot:1`, "endpoint"},
		{`"address": "10.64.0.2"`, `"address": "10.0.20.9"`, "network iot (10.0.20.0/24) and VPN mullvad (10.0.20.9) overlap: change the address of network iot"},
		{`"dns": "10.64.0.1"`, `"dns": "10.0.20.9"`, "and VPN mullvad (10.0.20.9) overlap"},
		{`YNXtAzepDqRv9H52osJVDQnznT5AM11eCC3ESpwSt04=`, `hidden`, "key is hidden"},
		{`YNXtAzepDqRv9H52osJVDQnznT5AM11eCC3ESpwSt04=`, `YNXt`, "not a WireGuard key"},
		{`"via": "wan1", "endpoint"`, `"via": "home", "endpoint"`, "via must be a WAN"},
		{`"hostname"`, `"hostnam"`, "unknown field"},
		{`"to": "iot", "action"`, `"to": "iot", "protocol": "tcp; drop", "action"`, "unknown protocol"},
		{`"to_lists": ["office"`, `"to_lists": ["nobody"`, "does not exist"},
		{`"link": "vdsl"`, `"link": "fiber"`, "ethernet, docsis, vdsl or adsl"},
		{`"queues": {"off": true}`, `"queues": {}`, "need the download and upload speeds"},
		{`"up_kbit": 20000`, `"up_kbit": 40000001`, "line rates are not valid"},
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
