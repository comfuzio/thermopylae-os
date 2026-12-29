package zabbix

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

func TestSettings(t *testing.T) {
	c := &config.Config{Hostname: "gate", Zabbix: &config.Zabbix{Server: "10.0.10.5", From: []string{"lan"}}}
	s := Settings(c)
	for _, want := range []string{"\nServer=10.0.10.5\n", "\nTLSAccept=psk\n", "\nTLSConnect=psk\n", "\nTLSPSKIdentity=gate\n", "\nHostname=gate\n", "\nDenyKey=*\n"} {
		if !strings.Contains(s, want) {
			t.Errorf("%q is missing in\n%s", want, s)
		}
	}
	if strings.Contains(s, "ServerActive") || strings.Contains(s, "system.run") || !strings.HasSuffix(s, "DenyKey=*\n") {
		t.Errorf("too much:\n%s", s)
	}
	c.Zabbix = &config.Zabbix{Server: "zabbix.example.org", Send: true, Host: "Office 1"}
	if s = Settings(c); !strings.Contains(s, "\nStartAgents=0\n") || !strings.Contains(s, "\nServerActive=zabbix.example.org:10051\n") || !strings.Contains(s, "\nTLSPSKIdentity=Office 1\n") || strings.Contains(s, "\nServer=") {
		t.Errorf("sending only:\n%s", s)
	}
}

// Every value that the template asks the agent for must be allowed, every
// field that it takes out of the report must be there, and UUIDs are unique.
func TestTemplate(t *testing.T) {
	x := 1.0
	b, _ := json.Marshal(Report{Temperature: &x, Space: &Space{}, WANs: []Path{{Delay: &x, Loss: &x}}, VPNs: []Path{{}}, Ports: []Port{{}}, Services: []Part{{}}})
	for _, active := range []bool{false, true} {
		out := Template(active)
		if !bytes.Equal(out, Template(active)) {
			t.Fatal("not the same twice")
		}
		seen := map[string]bool{}
		for _, m := range regexp.MustCompile(`"uuid": "([^"]*)"`).FindAllStringSubmatch(string(out), -1) {
			if !regexp.MustCompile(`^[0-9a-f]{12}4[0-9a-f]{3}[89ab][0-9a-f]{15}$`).MatchString(m[1]) || seen[m[1]] {
				t.Errorf("uuid %s is wrong, or there twice", m[1])
			}
			seen[m[1]] = true
		}
		for _, m := range regexp.MustCompile(`"key": "([^"]*)"`).FindAllStringSubmatch(string(out), -1) {
			if strings.HasPrefix(m[1], "thermo.") {
				continue
			}
			ok := false
			for _, a := range allowed {
				ok = ok || a == m[1] || strings.HasSuffix(a, "[*]") && strings.HasPrefix(m[1], a[:len(a)-2]) // Zabbix does not take [*] for a key without brackets
			}
			if !ok {
				t.Errorf("the agent refuses %s", m[1])
			}
		}
		for _, m := range regexp.MustCompile(`"\$\.[^"]*?([a-z_]+)(\.first\(\))?"`).FindAllStringSubmatch(string(out), -1) {
			if !strings.Contains(string(b), `"`+m[1]+`":`) {
				t.Errorf("the report has no %q", m[1])
			}
		}
	}
}
