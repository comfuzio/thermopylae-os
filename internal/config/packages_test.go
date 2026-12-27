package config

import (
	"strings"
	"testing"
)

func TestPackages(t *testing.T) {
	base := `{"version":1,"ports":[{"name":"wan1","mac":"02:00:00:00:00:01","role":"wan"},{"name":"lan1","mac":"02:00:00:00:00:02","role":"lan","network":"lan"}],
		"networks":[{"name":"lan","vlan":10,"address":"ADDR","management":true}],"wans":[{"port":"wan1","path":1,"addressing":"dhcp"}],EXTRA}`
	ts := `"packages":[{"name":"tailscale","version":"1.106.6"}]`
	cs := `"packages":[{"name":"crowdsec","version":"1.8.3"}]`
	nb := `"packages":[{"name":"netbird","version":"0.85.2"}]`
	su := `"packages":[{"name":"suricata","version":"8.0.9"}]`
	both := `"packages":[{"name":"tailscale","version":"1"},{"name":"netbird","version":"1"}]`
	for _, x := range []struct{ addr, extra, problem string }{
		{"10.0.10.1/24", ts, ""},
		{"10.0.10.1/24", ts + `,"tailscale":{"control_url":"https://hs.example.eu","hostname":"gate","manage":true,"networks":["lan"]}`, ""},
		{"10.0.10.1/24", `"tailscale":{"manage":true}`, "not installed"},
		{"10.0.10.1/24", ts + `,"tailscale":{"networks":["nope"]}`, "does not exist"},
		{"10.0.10.1/24", ts + `,"tailscale":{"control_url":"javascript:alert(1)"}`, "must look like"},
		{"10.0.10.1/24", ts + `,"tailscale":{"control_url":"https://user:pass@hs.example.eu"}`, "must look like"},
		{"10.0.10.1/24", `"packages":[{"name":"nope","version":"1"}]`, "no package"},
		{"10.0.10.1/24", `"packages":[{"name":"tailscale","version":"../../x"}]`, "not a version"},
		{"10.0.10.1/24", `"packages":[{"name":"tailscale","version":"1"},{"name":"tailscale","version":"2"}]`, "twice"},
		{"100.64.1.1/24", ts, "network lan (100.64.1.0/24) and Tailscale (100.64.0.0/10) overlap: change the address of network lan"},
		{"10.0.10.1/24", nb, ""},
		{"10.0.10.1/24", nb + `,"netbird":{"management_url":"https://netbird.example.eu:33073","hostname":"gate","manage":true,"networks":["lan"]}`, ""},
		{"10.0.10.1/24", nb + `,"netbird":{"management_url":"http://192.0.2.1"}`, ""},
		{"10.0.10.1/24", `"netbird":{"manage":true}`, "netbird: the package is not installed"},
		{"10.0.10.1/24", nb + `,"netbird":{"networks":["lan","lan"]}`, "twice"},
		{"10.0.10.1/24", nb + `,"netbird":{"management_url":"https://x.eu/api?a=b"}`, "must look like"},
		{"10.0.10.1/24", nb + `,"netbird":{"management_url":"ftp://x.eu"}`, "must look like"},
		{"10.0.10.1/24", nb + `,"netbird":{"hostname":"Not Valid"}`, "not valid"},
		{"100.64.1.1/24", nb, "network lan (100.64.1.0/24) and NetBird (100.64.0.0/10) overlap"},
		{"10.0.10.1/24", both, "Tailscale (100.64.0.0/10) and NetBird (100.64.0.0/10) overlap: enter the range that each of them really uses"},
		{"10.0.10.1/24", both + `,"netbird":{"range":"100.70.0.0/16"}`, "Tailscale (100.64.0.0/10) and NetBird (100.70.0.0/16) overlap"},
		{"10.0.10.1/24", both + `,"netbird":{"range":"10.100.0.0/16"}`, ""},
		{"10.0.10.1/24", both + `,"netbird":{"range":"100.91.0.0/16"},"tailscale":{"range":"100.64.0.0/16"}`, ""},
		{"10.0.10.1/24", both + `,"netbird":{"range":"100.91.0.0/16"},"tailscale":{"range":"100.64.0.0/11"}`, "Tailscale (100.64.0.0/11) and NetBird (100.91.0.0/16) overlap"},
		{"10.0.10.1/24", both + `,"tailscale":{"range":"100.64.0.0/16"}`, "Tailscale (100.64.0.0/16) and NetBird (100.64.0.0/10) overlap"},
		{"100.65.1.1/24", ts + `,"tailscale":{"range":"100.64.0.0/16"}`, ""},
		{"100.64.1.1/24", ts + `,"tailscale":{"range":"100.64.0.0/16"}`, "network lan (100.64.1.0/24) and Tailscale (100.64.0.0/16) overlap: change the address of network lan"},
		{"10.0.10.1/24", ts + `,"tailscale":{"range":"100.64.0.0/10"}`, ""},
		{"10.0.10.1/24", ts + `,"tailscale":{"range":"10.100.0.0/16"}`, "must be a part of 100.64.0.0/10"},
		{"10.0.10.1/24", ts + `,"tailscale":{"range":"100.0.0.0/8"}`, "must be a part of 100.64.0.0/10"},
		{"10.0.10.1/24", ts + `,"tailscale":{"range":"100.64.0.1/16"}`, "must be a part of 100.64.0.0/10"},
		{"10.0.10.1/24", ts + `,"tailscale":{"range":"100.64.0.0/25"}`, "must be a part of 100.64.0.0/10"},
		{"10.0.10.1/24", ts + `,"tailscale":{"range":"fd7a:115c:a1e0::/64"}`, "must be a part of 100.64.0.0/10"},
		{"10.0.10.1/24", nb + `,"netbird":{"range":"100.70.0.0/16"}`, ""},
		{"100.64.1.1/24", nb + `,"netbird":{"range":"10.100.0.0/16"}`, ""},
		{"100.64.1.1/24", both + `,"netbird":{"range":"10.100.0.0/16"}`, "network lan (100.64.1.0/24) and Tailscale (100.64.0.0/10) overlap: change the address of network lan"},
		{"10.100.1.1/24", nb + `,"netbird":{"range":"10.100.0.0/16"}`, "and NetBird (10.100.0.0/16) overlap: change the address of network lan"},
		{"10.0.10.1/24", nb + `,"netbird":{"range":"10.100.0.1/16"}`, "must be a private one"},
		{"10.0.10.1/24", nb + `,"netbird":{"range":"10.100.0.0/25"}`, "must be a private one"},
		{"10.0.10.1/24", nb + `,"netbird":{"range":"8.8.0.0/16"}`, "must be a private one"},
		{"10.0.10.1/24", nb + `,"netbird":{"range":"172.0.0.0/8"}`, "must be a private one"},
		{"10.0.10.1/24", nb + `,"netbird":{"range":"0.0.0.0/0"}`, "must be a private one"},
		{"10.0.10.1/24", nb + `,"netbird":{"range":"fd00::/64"}`, "must be a private one"},
		{"10.0.10.1/24", cs + `,"crowdsec":{"community":"share","allow":["203.0.113.5","198.51.100.0/24","2001:db8::/32"]}`, ""},
		{"10.0.10.1/24", `"crowdsec":{"community":"receive"}`, "crowdsec: the package is not installed"},
		{"10.0.10.1/24", cs + `,"crowdsec":{"community":"yes"}`, "off, receive or share"},
		{"10.0.10.1/24", cs + `,"crowdsec":{"allow":["example.eu"]}`, "not an address"},
		{"10.0.10.1/24", cs + `,"crowdsec":{"allow":["0.0.0.0/0"]}`, "not an address"},
		{"10.0.10.1/24", su + `,"suricata":{"mode":"ips","ignore":[2000001,2100498]}`, ""},
		{"10.0.10.1/24", `"suricata":{"mode":"ids"}`, "suricata: the package is not installed"},
		{"10.0.10.1/24", su + `,"suricata":{"mode":"block"}`, "ids or ips"},
		{"10.0.10.1/24", su + `,"suricata":{"ignore":[5,5]}`, "is there twice"},
		{"10.0.10.1/24", su + `,"suricata":{"ignore":[0]}`, "not the number of a rule"},
		{"10.0.10.1/24", su + `,"suricata":{"mode":"ips","kinds":{"torrents":"stop","tor":"tell","chat":"off"},"except":{"devices":["02:00:00:00:00:AA"],"networks":["lan"]}}`, ""},
		{"10.0.10.1/24", su + `,"suricata":{"kinds":{"tor":"stop"}}`, "to stop tor, the mode must be ips"},
		{"10.0.10.1/24", su + `,"suricata":{"kinds":{"ads":"tell"}}`, "is not a kind of traffic"},
		{"10.0.10.1/24", su + `,"suricata":{"kinds":{"tor":"yes"}}`, "off, tell or stop"},
		{"10.0.10.1/24", su + `,"suricata":{"except":{"devices":["02:00"]}}`, "is not valid"},
		{"10.0.10.1/24", su + `,"suricata":{"except":{"devices":["02:00:00:00:00:aa","02:00:00:00:00:AA"]}}`, "there twice"},
		{"10.0.10.1/24", su + `,"suricata":{"except":{"networks":["nowhere"]}}`, "there is no network"},
	} {
		_, err := Parse([]byte(strings.NewReplacer("ADDR", x.addr, "EXTRA", x.extra).Replace(base)))
		if (err == nil) != (x.problem == "") || (err != nil && !strings.Contains(err.Error(), x.problem)) {
			t.Errorf("%s %s: got %v, want %q", x.addr, x.extra, err, x.problem)
		}
	}
	c := new(Config)
	c.SetPackage("tailscale", "1")
	c.SetPackage("tailscale", "2")
	if c.Package("tailscale") != "2" || len(c.Packages) != 1 || c.Package("x") != "" {
		t.Error(c.Packages)
	}
}

func TestZeroTier(t *testing.T) {
	base := `{"version":1,"ports":[{"name":"wan1","mac":"02:00:00:00:00:01","role":"wan"},{"name":"lan1","mac":"02:00:00:00:00:02","role":"lan","network":"lan"}],
		"networks":[{"name":"lan","vlan":10,"address":"10.0.10.1/24","management":true}],"wans":[{"port":"wan1","path":1,"addressing":"dhcp"}],EXTRA}`
	zt := `"packages":[{"name":"zerotier","version":"1.16.2"}],"zerotier":[`
	ok := `{"name":"office","id":"8056c2e21c000001","range":"10.147.17.0/24","manage":true,"networks":["lan"]}`
	for _, x := range []struct{ extra, problem string }{
		{zt + ok + `]`, ""},
		{zt + ok + `,{"name":"lab","id":"8056c2e21c000002","range":"10.147.18.0/24"}]`, ""},
		{`"zerotier":[` + ok + `]`, "zerotier: the package is not installed"},
		{zt + `{"name":"Office","id":"8056c2e21c000001","range":"10.147.17.0/24"}]`, "not valid"},
		{zt + `{"name":"averylongname1","id":"8056c2e21c000001","range":"10.147.17.0/24"}]`, "not valid"},
		{zt + `{"name":"office","id":"8056C2E21C000001","range":"10.147.17.0/24"}]`, "not a network ID"},
		{zt + ok + `,{"name":"lab","id":"8056c2e21c000001","range":"10.147.18.0/24"}]`, "there twice"},
		{zt + ok + `,{"name":"office","id":"8056c2e21c000002","range":"10.147.18.0/24"}]`, "used twice"},
		{zt + `{"name":"office","id":"8056c2e21c000001","range":"8.8.8.0/24"}]`, "must be a private network"},
		{zt + `{"name":"office","id":"8056c2e21c000001","range":"10.147.17.1/24"}]`, "must be a private network"},
		{zt + `{"name":"office","id":"8056c2e21c000001"}]`, "must be a private network"},
		{zt + `{"name":"office","id":"8056c2e21c000001","range":"10.147.17.0/24","networks":["nope"]}]`, "does not exist"},
		{zt + `{"name":"office","id":"8056c2e21c000001","range":"10.0.0.0/16"}]`, "network lan (10.0.10.0/24) and ZeroTier network office (10.0.0.0/16) overlap: change the address of network lan"},
		{zt + ok + `,{"name":"lab","id":"8056c2e21c000002","range":"10.147.0.0/16"}]`, "ZeroTier network office (10.147.17.0/24) and ZeroTier network lab (10.147.0.0/16) overlap"},
	} {
		_, err := Parse([]byte(strings.Replace(base, "EXTRA", x.extra, 1)))
		if (err == nil) != (x.problem == "") || (err != nil && !strings.Contains(err.Error(), x.problem)) {
			t.Errorf("%s: got %v, want %q", x.extra, err, x.problem)
		}
	}
}
