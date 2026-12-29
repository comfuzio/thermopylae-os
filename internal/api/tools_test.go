package api

import (
	"strings"
	"testing"
)

func TestTools(t *testing.T) {
	f, _, b := start(t)
	b.want(401, "GET", "/api/tools", "")
	b.want(401, "POST", "/api/tools", "{}")
	b.want(401, "POST", "/api/report", "{}")
	b.want(401, "GET", "/api/speed-server", "")
	b.want(401, "POST", "/api/speed-server", "{}")
	b.want(401, "POST", "/api/dhcp/clear", "{}")
	b.want(204, "POST", "/api/login", right)
	if s := b.want(200, "GET", "/api/tools", ""); strings.TrimSpace(s) != `{"last":null}` {
		t.Error(s)
	}
	b.want(204, "POST", "/api/tools", `{"tool":"ping","target":"a","client":"1.2.3.4"}`)
	if !strings.HasPrefix(f.asked, `tool {"tool":"ping"`) || strings.Contains(f.asked, "1.2.3.4") {
		t.Error(f.asked)
	}
	b.want(400, "POST", "/api/tools", `{"command":"reboot"}`)
	b.want(204, "POST", "/api/tools/stop", "")
	if f.asked != "tool-stop" {
		t.Error(f.asked)
	}
	b.want(200, "GET", "/api/speed-server", "")
	b.want(204, "POST", "/api/speed-server", `{"on":["network:lan"],"minutes":15}`)
	if f.asked != `speed-server-set {"on":["network:lan"],"minutes":15}` {
		t.Error(f.asked)
	}
	b.want(400, "POST", "/api/speed-server", `{"port":22}`)
	b.want(200, "POST", "/api/dhcp/clear", `{"network":"lan","clear":true}`)
	if f.asked != `dhcp-clear {"network":"lan","clear":true}` {
		t.Error(f.asked)
	}
	b.want(400, "POST", "/api/dhcp/clear", `{"everything":true}`)
	for body, want := range map[string]string{`{}`: "report true", `{"hide":true}`: "report true", `{"hide":false}`: "report false"} {
		if b.want(200, "POST", "/api/report", body); f.asked != want {
			t.Error(body, f.asked)
		}
	}
}
