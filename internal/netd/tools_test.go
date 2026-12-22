package netd

import (
	"os"
	"testing"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/tools"
)

func TestToolRequest(t *testing.T) {
	raw, err := os.ReadFile("../config/testdata/full.json")
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	n, w, v := &c.Networks[0], &c.WANs[0], &c.VPNs[0]
	get := func(x tools.Wish) *tools.Request {
		t.Helper()
		q, err := toolRequest(c, x, time.Now())
		if err != nil {
			t.Fatal(x, err)
		}
		return q
	}
	if q := get(tools.Wish{Tool: "ping", Target: "a"}); q.Mark != 0 || q.Dev != "" {
		t.Errorf("%+v", q)
	}
	if q := get(tools.Wish{Tool: "ping", Target: "a", Via: "wan:" + w.ID()}); q.Mark != w.Path || q.Dev != w.Dev() {
		t.Errorf("%+v", q)
	}
	if q := get(tools.Wish{Tool: "trace", Target: "a", Via: "vpn:" + v.Name}); q.Mark != v.Path || q.Dev != v.Name {
		t.Errorf("%+v", q)
	}
	if q := get(tools.Wish{Tool: "scan", Via: "network:" + n.Name}); q.Net != n.Address || q.Dev != n.Dev() {
		t.Errorf("%+v", q)
	}
	if q := get(tools.Wish{Tool: "neighbours"}); len(q.Ports) != len(c.Ports) {
		t.Errorf("%+v", q)
	}
	if q := get(tools.Wish{Tool: "blocked", Via: "wan:" + w.ID()}); q.Dev != w.Dev() {
		t.Errorf("%+v", q)
	}
	get(tools.Wish{Tool: "speed", Target: n.Address.Addr().Next().String()})
	for _, x := range []tools.Wish{{Tool: "ping", Target: "a", Via: "network:" + n.Name}, {Tool: "ping", Target: "a", Via: "wan:none"}, {Tool: "scan"}, {Tool: "scan", Via: "wan:" + w.ID()}, {Tool: "speed", Target: "192.0.2.1"},
		{Tool: "speed", Target: n.Address.Addr().String()}, {Tool: "blocked"}, {Tool: "blocked", Via: "port:" + c.Ports[0].Name}} {
		if q, err := toolRequest(c, x, time.Now()); err == nil {
			t.Errorf("%+v gave %+v", x, q)
		}
	}
}
