package crowdsec

import (
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestMerge(t *testing.T) {
	now := time.Now()
	b := Blocks{}
	one := func(id int, scope, value, duration, kind, origin string) string {
		return fmt.Sprintf(`{"id":%d,"scope":%q,"value":%q,"duration":%q,"type":%q,"origin":%q,"scenario":"x"}`, id, scope, value, duration, kind, origin)
	}
	changed, err := b.Merge([]byte(`{"deleted":null,"new":[`+strings.Join([]string{
		one(1, "Ip", "203.0.113.66", "3h59m", "ban", "crowdsec"),
		one(2, "Ip", "203.0.113.66", "100h", "ban", "CAPI"), // the same one, from the shared list
		one(3, "Range", "198.51.100.7/24", "1h", "ban", "lists"),
		one(4, "Ip", "2001:db8::66", "1h", "ban", "CAPI"),
		one(5, "Range", "0.0.0.0/0", "1h", "ban", "CAPI"),
		one(6, "Range", "::/0", "1h", "ban", "CAPI"),
		one(7, "Country", "GR", "1h", "ban", "CAPI"),
		one(8, "Ip", "192.0.2.1", "1h", "captcha", "CAPI"),
		one(9, "Ip", "192.0.2.2", "-1s", "ban", "CAPI"),
		one(10, "Ip", "192.0.2.3 }; flush ruleset", "1h", "ban", "CAPI"),
	}, ",")+`]}`), now)
	if err != nil || !changed {
		t.Fatal(changed, err)
	}
	want := func(nets ...string) {
		t.Helper()
		if got := fmt.Sprint(b.Nets()); got != fmt.Sprint(nets) {
			t.Errorf("got %v, want %v", got, nets)
		}
	}
	want("198.51.100.0/24", "203.0.113.66/32", "2001:db8::66/128")
	if !b[1].Local || b[2].Local {
		t.Error("who noticed it")
	}
	if changed, _ = b.Merge([]byte(`{"new":null,"deleted":null}`), now); changed {
		t.Error("nothing new")
	}
	// Unblocked here, but the shared list still has it.
	b.Merge([]byte(`{"deleted":[`+one(1, "Ip", "203.0.113.66", "-1s", "ban", "crowdsec")+`]}`), now)
	want("198.51.100.0/24", "203.0.113.66/32", "2001:db8::66/128")
	if changed, _ = b.Merge([]byte(`{}`), now.Add(2*time.Hour)); !changed {
		t.Error("two of them have ended")
	}
	want("203.0.113.66/32")
	if _, err := b.Merge([]byte(`<html>`), now); err == nil {
		t.Error("not an answer")
	}
}

func TestFiles(t *testing.T) {
	for mode, want := range map[string]string{"off": "", "receive": "sharing: false", "share": "sharing: true"} {
		f := files(Settings{Community: mode, Never: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}, "/c", "/d", false)
		if c := f["config.yaml"]; strings.Contains(c, "online_client") != (mode != "off") || !strings.Contains(c, want) || strings.Contains(c, "listen_uri") {
			t.Errorf("%s:\n%s", mode, c)
		}
		if !strings.Contains(f["parsers/s02-enrich/never.yaml"], `- "10.0.0.0/8"`) {
			t.Error("it could report a private address")
		}
	}
	if c := files(Settings{Community: "receive"}, "/c", "/d", true)["config.yaml"]; !strings.Contains(c, "blocklists: true") {
		t.Errorf("in the console, the lists chosen there come too:\n%s", c)
	}
	if c := files(Settings{Community: "receive"}, "/c", "/d", true)["console.yaml"]; !strings.Contains(c, "share_manual_decisions: false") {
		t.Errorf("blocks by hand are shared:\n%s", c)
	}
}
