package blocklists

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Names that mean something else in a zone, or do not fit into one, are refused:
// one of them would cut off a whole network, or make the whole list unreadable.
func TestHostileNames(t *testing.T) {
	long := strings.Repeat("a23456789.", 20) // 200 characters with the last dot
	for name, ok := range map[string]bool{
		"24.0.10.0.10.rpz-client-ip": false, "8.0.0.0.192.rpz-ip": false, "a.rpz-nsdname.example": false, "rpz-x.example": false,
		"my-rpz-list.example": true, long + "example": false, long[:190] + "example": true,
	} {
		if ValidName(name) != ok {
			t.Errorf("%q: %v", name, !ok)
		}
	}
	z := string(Zone([]string{"+*.8.0.0.0.10.rpz-client-ip", "32.1.0.0.10.rpz-ip", "$INCLUDE", "a.example\tCNAME", "ok.example"}, false))
	if strings.Contains(z, "rpz-") || strings.Contains(z, "$INC") || strings.Count(z, "CNAME") != 1 {
		t.Error(z)
	}
}

func TestTooManyAddresses(t *testing.T) {
	var b strings.Builder
	for i := range maxAddresses + 1 {
		fmt.Fprintf(&b, "9.%d.%d.%d\n", i>>16, i>>8&255, i&255)
	}
	if _, err := ParseAddresses([]byte(b.String())); err == nil || !strings.Contains(err.Error(), "more than") {
		t.Error(err)
	}
}

// An exception in a list is for that list only.
func TestSettle(t *testing.T) {
	for _, x := range []struct{ name, list, later, want string }{
		{"nothing against it", "*.ads.example +*.ok.ads.example", "*.other.example", "*.ads.example +*.ok.ads.example"},
		{"the same name", "+good.example ads.example", "good.example", "ads.example"},
		{"below what the other blocks", "+*.cdn.shop.example ads.example", "*.shop.example", "ads.example"},
		{"above what the other blocks", "+*.shop.example ads.example", "*.track.shop.example x.shop.example", "!*.track.shop.example !x.shop.example +*.shop.example ads.example"},
		{"just the name itself", "+*.shop.example", "shop.example", "!shop.example +*.shop.example"},
		{"not wide, so nothing below", "+shop.example", "x.shop.example", "+shop.example"},
		{"the other has the exception, too", "*.a.example +ok.a.example", "*.a.example +ok.a.example", "*.a.example +ok.a.example"},
	} {
		if got := strings.Join(Settle(strings.Fields(x.list), strings.Fields(x.later)), " "); got != x.want {
			t.Errorf("%s: %s, want %s", x.name, got, x.want)
		}
	}
	z := string(Zone([]string{"!x.shop.example", "+*.shop.example"}, false))
	if !strings.Contains(z, "x.shop.example CNAME .\n") || !strings.Contains(z, "*.shop.example CNAME rpz-passthru.\n") {
		t.Error(z)
	}
	if n := Records([]string{"*.a.example", "b.example", "+*.c.example"}); n != 5 {
		t.Error(n)
	}
}

// The downloader was killed: the status names the list and the reason.
func TestEnded(t *testing.T) {
	dir := t.TempDir()
	if err := Ended(dir, "success"); err != nil || len(Results(dir)) != 0 {
		t.Error("it ended by itself:", err)
	}
	old := Wanted
	Wanted = filepath.Join(dir, "wanted")
	defer func() { Wanted = old }()
	os.WriteFile(Wanted, []byte("mine https://example.org/list\n"), 0o644)
	os.WriteFile(filepath.Join(dir, running), []byte("mine"), 0o644)
	if err := Ended(dir, "oom-kill"); err != nil {
		t.Fatal(err)
	}
	if r := Results(dir)["mine"]; !strings.Contains(r.Error, "oom-kill") || r.Tried.IsZero() || r.URL != "https://example.org/list" {
		t.Errorf("%+v", r)
	}
	if _, err := os.Stat(filepath.Join(dir, running)); err == nil {
		t.Error("it would be told again and again")
	}
}

func TestBelow(t *testing.T) {
	if !below(Presets[0].URL) || !below(BypassNames.URL) || below("https://example.org/list") {
		t.Error("the well-known lists that leave out the names below")
	}
}
