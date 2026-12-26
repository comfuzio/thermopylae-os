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
		line("steam", "200", "-5", "HIT")+line("odd.example", "200", "7", "MISS")+"garbage\n[steam] short\n"), got)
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
