package netd

import (
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/alerts"
)

func TestNewsKinds(t *testing.T) {
	var n news
	n.add("info", "Configuration %d is running", 3)
	n.alert("warning", alerts.WANDown, "wan1", "%s %s is down", "Internet connection", "wan1")
	if len(n.list) != 2 {
		t.Fatalf("got %d events", len(n.list))
	}
	if e := n.list[0]; e.Kind != "" || e.Subject != "" {
		t.Errorf("a plain event has no kind: %+v", e)
	}
	if e := n.list[1]; e.Kind != alerts.WANDown || e.Subject != "wan1" || e.Text != "Internet connection wan1 is down" || e.ID <= n.list[0].ID {
		t.Errorf("an alert event: %+v", e)
	}
}
