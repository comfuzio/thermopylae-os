package config

import (
	"strings"
	"testing"
)

func TestPackages(t *testing.T) {
	base := `{"version":1,"ports":[{"name":"wan1","mac":"02:00:00:00:00:01","role":"wan"},{"name":"lan1","mac":"02:00:00:00:00:02","role":"lan","network":"lan"}],
		"networks":[{"name":"lan","vlan":10,"address":"ADDR","management":true}],"wans":[{"port":"wan1","path":1,"addressing":"dhcp"}],EXTRA}`
	ts := `"packages":[{"name":"tailscale","version":"1.106.6"}]`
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
