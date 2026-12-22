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
		{"100.64.1.1/24", ts, "addresses that Tailscale needs"},
		{"10.0.10.1/24", nb, ""},
		{"10.0.10.1/24", nb + `,"netbird":{"management_url":"https://netbird.example.eu:33073","hostname":"gate","manage":true,"networks":["lan"]}`, ""},
		{"10.0.10.1/24", nb + `,"netbird":{"management_url":"http://192.0.2.1"}`, ""},
		{"10.0.10.1/24", `"netbird":{"manage":true}`, "netbird: the package is not installed"},
		{"10.0.10.1/24", nb + `,"netbird":{"networks":["lan","lan"]}`, "twice"},
		{"10.0.10.1/24", nb + `,"netbird":{"management_url":"https://x.eu/api?a=b"}`, "must look like"},
		{"10.0.10.1/24", nb + `,"netbird":{"management_url":"ftp://x.eu"}`, "must look like"},
		{"10.0.10.1/24", nb + `,"netbird":{"hostname":"Not Valid"}`, "not valid"},
		{"100.64.1.1/24", nb, "addresses that NetBird needs"},
		{"10.0.10.1/24", both, "both use addresses in 100.64.0.0/10"},
		{"10.0.10.1/24", both + `,"netbird":{"range":"100.70.0.0/16"}`, "both use addresses in 100.64.0.0/10"},
		{"10.0.10.1/24", both + `,"netbird":{"range":"10.100.0.0/16"}`, ""},
		{"10.0.10.1/24", nb + `,"netbird":{"range":"100.70.0.0/16"}`, ""},
		{"100.64.1.1/24", nb + `,"netbird":{"range":"10.100.0.0/16"}`, ""},
		{"100.64.1.1/24", both + `,"netbird":{"range":"10.100.0.0/16"}`, "addresses that Tailscale needs"},
		{"10.100.1.1/24", nb + `,"netbird":{"range":"10.100.0.0/16"}`, "addresses that NetBird needs (10.100.0.0/16)"},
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
