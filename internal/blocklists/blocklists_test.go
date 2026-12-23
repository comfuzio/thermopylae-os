package blocklists

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for _, x := range []struct{ in, want string }{
		{"# hosts\n127.0.0.1 localhost\n0.0.0.0 0.0.0.0\n0.0.0.0 Ads.Example.com # comment\n0.0.0.0 track.example.net\n", "ads.example.com track.example.net"},
		{"ads.example.com\n\nads.example.com.\nx_y.example.org\n", "ads.example.com x_y.example.org"},
		{"*.ads.example.com\nads.example.com\n", "*.ads.example.com ads.example.com"},
		{"! AdGuard\n||ads.example.com^\n||x.example.com^$important\n/regex/\n@@||cdn.ads.example.com^\nexample.org##.banner\n", "*.ads.example.com +*.cdn.ads.example.com"},
	} {
		got, err := Parse([]byte(x.in))
		if err != nil || strings.Join(got, " ") != x.want {
			t.Errorf("%q: %v %v, want %s", x.in, got, err, x.want)
		}
	}
	for _, bad := range []string{"<!DOCTYPE html><html>Not found</html>", "{\"error\": 1}", "", "# only comments\n", "not a list at all\nreally not\nexample.com\n"} {
		if got, err := Parse([]byte(bad)); err == nil {
			t.Errorf("%q gave %v", bad, got)
		}
	}
}

func TestParseAddresses(t *testing.T) {
	got, err := ParseAddresses([]byte("1.1.1.1\n2606:4700::1111\n# c\n10.0.0.1\n8.0.0.0/8\n9.9.9.0/24\n1.1.1.1\n"))
	want := []string{"1.1.1.1/32", "9.9.9.0/24", "2606:4700::1111/128"}
	var s []string
	for _, p := range got {
		s = append(s, p.String())
	}
	if err != nil || !slices.Equal(s, want) {
		t.Errorf("%v %v", s, err)
	}
	if _, err := ParseAddresses([]byte("<html>")); err == nil {
		t.Error("a page is no list")
	}
}

func TestZone(t *testing.T) {
	z := string(Zone([]string{"*.ads.example", "ads.example", "+*.ok.ads.example", "one.example"}, false))
	for _, want := range []string{"@ SOA ", "ok.ads.example CNAME rpz-passthru.\n*.ok.ads.example CNAME rpz-passthru.\n", "ads.example CNAME .\n*.ads.example CNAME .\n", "one.example CNAME .\n"} {
		if !strings.Contains(z, want) {
			t.Errorf("zone lacks %q:\n%s", want, z)
		}
	}
	if strings.Count(z, "\nads.example CNAME") != 1 {
		t.Error("a name only once:\n" + z)
	}
	if a := string(Zone([]string{"*.good.example"}, true)); !strings.Contains(a, "good.example CNAME rpz-passthru.\n*.good.example CNAME rpz-passthru.\n") {
		t.Error(a)
	}
}

// A list that fails, or shrinks too much, keeps the copy in use.
func TestUpdateKeepsTheLastGoodList(t *testing.T) {
	body, status := "a.example\nb.example\nc.example\nd.example\n", 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	defer srv.Close()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "old.txt"), []byte("# x\na.example\n"), 0o644)
	wanted := map[string]string{"mine": srv.URL + "/list"}
	if err := Update(dir, wanted); err != nil {
		t.Fatal(err)
	}
	if got := Read(dir, "mine", srv.URL+"/list"); len(got) != 4 {
		t.Fatal(got)
	}
	if _, err := os.Stat(filepath.Join(dir, "old.txt")); err == nil {
		t.Error("a list nobody wants stays")
	}
	first := Results(dir)["mine"]
	for _, x := range []struct {
		status int
		body   string
		why    string
	}{{500, "", "500"}, {200, "<html>Sorry</html>", "web page"}, {200, "a.example\n", "only 1 entries instead of 4"}} {
		status, body = x.status, x.body
		if err := Update(dir, wanted); err == nil || !strings.Contains(err.Error(), x.why) {
			t.Errorf("%d %q: %v", x.status, x.body, err)
		}
		r := Results(dir)["mine"]
		if got := Read(dir, "mine", srv.URL+"/list"); len(got) != 4 || r.Entries != 4 || r.Updated != first.Updated || !strings.Contains(r.Error, x.why) {
			t.Errorf("%d: the list is %v, %+v", x.status, got, r)
		}
	}
	// Another address for the same list: the old one does not count.
	if Read(dir, "mine", srv.URL+"/other") != nil {
		t.Error("a list from another address")
	}
	status, body = 200, "z.example\n"
	if err := Update(dir, map[string]string{"mine": srv.URL + "/other"}); err != nil {
		t.Error(err)
	}
	if r := Results(dir)["mine"]; r.Error != "" || r.Entries != 1 {
		t.Errorf("%+v", r)
	}
}

func TestPresets(t *testing.T) {
	for _, p := range append(slices.Clone(Presets), BypassNames, BypassAddresses) {
		if !strings.HasPrefix(p.URL, "https://") || p.License == "" || p.Title == "" {
			t.Errorf("%+v", p)
		}
	}
}

// The real lists still parse. Needs the internet: BLOCKLISTS_ONLINE=1 go test -run Online
func TestOnline(t *testing.T) {
	if os.Getenv("BLOCKLISTS_ONLINE") == "" {
		t.Skip("set BLOCKLISTS_ONLINE=1")
	}
	for _, p := range append(slices.Clone(Presets), BypassNames, BypassAddresses) {
		l, err := Get(p.URL, p.Name == BypassAddresses.Name)
		t.Logf("%-16s %7d entries %v", p.Name, len(l), err)
		if err != nil || len(l) < 100 {
			t.Errorf("%s: %v", p.Name, err)
		}
	}
}
