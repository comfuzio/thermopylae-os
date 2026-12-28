package netd

import (
	"fmt"
	"testing"
	"time"
)

func TestRefusals(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	in := `{"nftables": [{"metainfo": {"version": "1.1.5"}}, {"set": {"family": "inet", "name": "refused_in_4", "timeout": 3600, "elem": [
		{"elem": {"val": {"concat": ["198.51.100.7", "tcp", 443]}, "expires": 3590}}]}}]}`
	out := `{"nftables": [{"set": {"timeout": 3600, "elem": [{"elem": {"val": {"concat": ["10.0.20.7", "203.0.113.9", "udp", 53]}, "expires": 3000}}]}}]}`
	if l := refusals([]byte(in), now); len(l) != 1 || l[0].Device.IsValid() || fmt.Sprint(l[0].Address, l[0].Port, l[0].Time.Second()) != "198.51.100.7 443 50" {
		t.Errorf("%+v", l)
	}
	got := refusals([]byte(out), now)
	if len(got) != 1 || got[0].Device.String() != "10.0.20.7" || got[0].Address.String() != "203.0.113.9" || got[0].Port != 53 || got[0].Protocol != "udp" || got[0].Time != now.Add(-10*time.Minute) {
		t.Errorf("%+v", got)
	}
	if n := counters([]byte(`{"nftables": [{"counter": {"name": "rule1", "packets": 7}}, {"counter": {"name": "rule2", "packets": 0}}]}`)); n["rule1"] != 7 || n["rule2"] != 0 {
		t.Errorf("%v", n)
	}
}
