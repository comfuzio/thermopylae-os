package config

import (
	"strings"
	"testing"
)

func TestZabbix(t *testing.T) {
	base := func(z string) string {
		return `{"version":1,"hostname":"gate","ports":[{"name":"wan1","mac":"02:00:00:00:00:01","role":"wan"},{"name":"lan1","mac":"02:00:00:00:00:02","role":"lan","network":"lan"}],
		"networks":[{"name":"lan","vlan":10,"address":"10.0.10.1/24","management":true}],"wans":[{"port":"wan1","path":1,"addressing":"dhcp"}],"packages":[{"name":"zabbix","version":"7.0.33"}],"zabbix":` + z + `}`
	}
	for _, x := range []struct{ z, want string }{
		{`{"server":"10.0.10.5","from":["lan"]}`, ""},
		{`{"server":"zabbix.example.org","send":true,"host":"Office 1"}`, ""},
		{`{"server":"10.0.10.5"}`, "let the agent send"},
		{`{"server":"zabbix.example.org","from":["lan"]}`, "give its address"},
		{`{"server":"10.0.10.5,0.0.0.0/0","from":["lan"]}`, "an IPv4 address, or a name"},
		{`{"server":"0.0.0.0","from":["lan"]}`, "an IPv4 address, or a name"},
		{`{"server":"fd00::1","send":true}`, "an IPv4 address, or a name"},
		{`{"server":"10.0.10.5","from":["wan1"]}`, `no network or VPN "wan1"`},
		{`{"server":"10.0.10.5","from":["lan","lan"]}`, "there twice"},
		{`{"server":"10.0.10.5","from":["lan"],"host":"a\nServer=0.0.0.0/0"}`, "host may have"},
		{`{"server":"10.0.10.5","from":["lan"],"key":"abc"}`, "64 digits"},
		{`{"server":"10.0.10.5","from":["lan"],"key":"hidden"}`, "the router has none"},
	} {
		_, err := Parse([]byte(base(x.z)))
		if got := ""; err != nil {
			got = err.Error()
			if x.want == "" || !strings.Contains(got, x.want) {
				t.Errorf("%s: %v, want %q", x.z, err, x.want)
			}
		} else if x.want != "" {
			t.Errorf("%s: no error, want %q", x.z, x.want)
		}
	}
	// The key is made by the router, hidden when shown, and kept when it comes back hidden.
	c, err := Parse([]byte(base(`{"server":"10.0.10.5","from":["lan"]}`)))
	if err != nil || len(c.Zabbix.Key) != 64 {
		t.Fatal("no key:", err)
	}
	shown := c.WithoutSecrets()
	if shown.Zabbix.Key != Hidden || c.Zabbix.Key == Hidden || strings.Contains(string(shown.JSON()), c.Zabbix.Key) {
		t.Fatal("the key is not hidden, or was lost")
	}
	back, err := ParseWith(shown.JSON(), c)
	if err != nil || back.Zabbix.Key != c.Zabbix.Key {
		t.Fatal("the key did not come back:", err)
	}
}
