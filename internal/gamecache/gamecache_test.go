package gamecache

import (
	"fmt"
	"net/netip"
	"os"
	"strings"
	"testing"
)

func TestZone(t *testing.T) {
	z := string(Zone([]string{"lancache.steamcontent.com", "*.windowsupdate.com", "lancache.steamcontent.com", "evil", "rpz-client-ip.x.y", "a.b CNAME .", "+x.example.com"}, netip.MustParseAddr("10.89.0.5")))
	if !strings.HasSuffix(z, "@ NS localhost.\nlancache.steamcontent.com A 10.89.0.5\n*.windowsupdate.com A 10.89.0.5\n") {
		t.Error(z)
	}
	if z := string(Zone(nil, netip.Addr{})); strings.Contains(z, " A ") {
		t.Error(z)
	}
}

func TestCount(t *testing.T) {
	line := func(service, status, bytes, hit string) string {
		return "[" + service + "] 10.0.0.2 / - - - [26/Dec/2026:01:00:00 +0000] \"GET /depot/1 HTTP/1.1\" " + status + " " + bytes + " \"-\" \"Valve/Steam \\x22x\\x22\" \"" + hit + "\" \"lancache.steamcontent.com\" \"-\"\n"
	}
	got := map[string]Traffic{"steam": {Hit: 1}}
	Count([]byte(line("steam", "200", "1000", "HIT")+line("steam", "206", "500", "MISS")+line("steam", "404", "9", "MISS")+
		line("steam", "200", "-5", "HIT")+strings.Replace(line("steam", "200", "99", "HIT"), "10.0.0.2", "127.0.0.1", 1)+line("odd.example", "200", "7", "MISS")+"garbage\n[steam] short\n"), got)
	if len(got) != 2 || got["steam"] != (Traffic{1001, 500}) || got["other"] != (Traffic{0, 7}) {
		t.Error(got)
	}
}

func TestServices(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range Services {
		if s.Name == "" || s.Title == "" || seen[s.Name] || !strings.HasSuffix(s.URL(), ".txt") {
			t.Error(s)
		}
		seen[s.Name] = true
	}
}

// The web interface shows the same services.
func TestServicesInTheWebInterface(t *testing.T) {
	src, err := os.ReadFile("../../web/src/lib/games.ts")
	if err != nil {
		t.Fatal(err)
	}
	var want strings.Builder
	for _, s := range Services {
		fmt.Fprintf(&want, "  ['%s', '%s'],\n", s.Name, s.Title)
	}
	if !strings.Contains(strings.ReplaceAll(string(src), "\r\n", "\n"), "= [\n"+want.String()+"]\n") {
		t.Errorf("web/src/lib/games.ts lacks\n%s", want.String())
	}
}

func TestPreloaders(t *testing.T) {
	for _, p := range Preloaders {
		if Find(p.Name) == nil || p.Check(p.Games) != nil {
			t.Error(p.Name, p.Check(p.Games))
		}
	}
	s, b := FindPreloader("steam"), FindPreloader("blizzard")
	if got := string(s.Selected([]Game{{ID: "892970", Name: "Valheim"}, {ID: "440"}})); got != "[892970,440]" {
		t.Error(got)
	}
	if got := string(b.Selected([]Game{{ID: "s1"}})) + string(b.Selected(nil)); got != `["s1"][]` {
		t.Error(got)
	}
	if got := s.ReadSelected([]byte(`[440, "x", 0, 440, {"a":1}, 730]`)); len(got) != 2 || got[1].ID != "730" {
		t.Error(got)
	}
	for _, bad := range [][]Game{{{ID: "--all"}}, {{ID: ""}}, {{ID: "440"}, {ID: "440"}}} {
		if s.Check(bad) == nil {
			t.Error(bad)
		}
	}
	if b.Check([]Game{{ID: "nothing"}}) == nil {
		t.Error("a game that Battle.net does not have")
	}
}

func TestSummary(t *testing.T) {
	// As version 2.4.0 for Battle.net wrote it.
	out := "[10:13:14 AM] Prefill complete! Prefilled 1 apps                 20.1560\n────\n  Prefilled 3 apps totaling 7.85 GB in 20.1803 \n\n" +
		"   Updated │ Up To Date │ Failed           \n  ━━━━━━━━━┿━━━━━━━━━━━━┿━━━━━━━━          \n      2    │     0      │   1              \n"
	if r := Summary(out); r == nil || *r != (PreloadRun{3, 1, "7.85 GB"}) {
		t.Error(r)
	}
	if r := Summary("Prefilled 1 apps totaling 0 b in 01.2\n Updated │ Up To Date \n 0 │ 1 \n"); r == nil || *r != (PreloadRun{1, 0, "0 b"}) {
		t.Error(r)
	}
	if Summary("Downloading..: 27%") != nil {
		t.Error("not at its end yet")
	}
}

func TestTrouble(t *testing.T) {
	for in, want := range map[string]string{
		"[1:02 AM] Prefilling 1 products\n\x1b[38;5;7mSystem.\x1b[0mUnauthorizedAccessException: Access to '/app.log' is denied.\n   at Program.Main()\nthermo: exit status 139\n": "System.UnauthorizedAccessException: Access to '/app.log' is denied.",
		"Starting\nStopped here\n": "Stopped here",
		"":                         "",
	} {
		if got := Trouble(in); got != want {
			t.Errorf("%q", got)
		}
	}
}
