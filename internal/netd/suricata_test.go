package netd

import (
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/suricata"
)

func TestSuricataAlerts(t *testing.T) {
	var n news
	a := func(id int64, sev int, blocked bool) suricata.Alert {
		return suricata.Alert{ID: id, SID: 2000000 + int(id), Rule: "ET MALWARE Test", Severity: sev, Blocked: blocked, From: "10.0.10.5", To: "192.0.2.1:80"}
	}
	told := 0
	// The newest first, as Suricata's status has them.
	seen := n.alerts([]suricata.Alert{a(4, 3, false), a(3, 2, true), a(2, 2, false), a(1, 1, false)}, 1, &told)
	if seen != 4 || len(n.list) != 2 {
		t.Fatal(seen, n.list)
	}
	if n.list[0].Level != "info" || n.list[1].Level != "warning" || !strings.Contains(n.list[1].Text, "Suricata blocked: ET MALWARE Test, from 10.0.10.5 to 192.0.2.1:80 (rule 2000003)") {
		t.Errorf("%+v", n.list)
	}
	if n.alerts([]suricata.Alert{a(4, 1, false)}, seen, &told); len(n.list) != 2 {
		t.Error("told twice")
	}
	var flood []suricata.Alert
	for i := int64(100); i > 10; i-- {
		flood = append(flood, a(i, 1, false))
	}
	if seen = n.alerts(flood, seen, &told); seen != 100 || len(n.list) != 10 {
		t.Error("a flood:", seen, len(n.list))
	}
}

// After a change from watching to blocking, the old Suricata's "on" must not
// be shown as blocking.
func TestSuricataState(t *testing.T) {
	for _, x := range []struct{ state, runs, wanted, want string }{
		{"on", "ids", "ids", "on"}, {"on", "ips", "ips", "on"},
		{"on", "ids", "ips", "starting"}, {"on", "ips", "ids", "starting"}, {"rules", "ids", "ips", "rules"},
	} {
		if got := suricataState(&suricata.Status{State: x.state, Mode: x.runs}, x.wanted); got != x.want {
			t.Errorf("%s in mode %s, %s configured: %s, want %s", x.state, x.runs, x.wanted, got, x.want)
		}
	}
}
