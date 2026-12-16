package lists

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSnapshots(t *testing.T) {
	for _, p := range Presets {
		if n := len(Snapshot(p.Name)); n < 10 {
			t.Errorf("%s has only %d entries", p.Name, n)
		}
	}
}

func TestParse(t *testing.T) {
	for _, x := range []struct {
		in   string
		want int // 0 means refused
	}{
		{"8.8.8.0/24\n8.8.4.4\n\n2001:db8::/32\n", 2},
		{`{"addresses":["8.8.8.0/24"],"more":[{"ip":"8.8.4.4/32"}],"token":"17"}`, 2},
		{"<html>Blocked. Your address is 8.8.8.8</html>", 0},
		{"8.8.8.8\nsorry, 8.8.4.4 is busy", 0},
		{"0.0.0.0/0", 0},
		{"8.8.8.8\n10.0.0.0/8", 0},
		{`{"error":"try later"}`, 0},
		{"", 0},
	} {
		got, err := Parse([]byte(x.in))
		if len(got) != x.want || (err != nil) != (x.want == 0) {
			t.Errorf("%q: %v, %v", x.in, got, err)
		}
	}
}

func TestUpdate(t *testing.T) {
	body := strings.Repeat("8.8.8.8\n", 1)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(body)) }))
	defer s.Close()
	dir, p := t.TempDir(), Preset{Name: "cloudflare", URL: s.URL}
	if err := Update(dir, p); err == nil {
		t.Error("a list that lost most of its entries was accepted")
	}
	body = "8.8.0.0/16\n8.9.0.0/16\n8.10.0.0/16\n8.11.0.0/16\n8.12.0.0/16\n8.13.0.0/16\n8.14.0.0/16\n8.15.0.0/16\n"
	if err := Update(dir, p); err != nil || len(Current(dir, "cloudflare")) != 8 {
		t.Error(err, Current(dir, "cloudflare"))
	}
	os.WriteFile(filepath.Join(dir, "cloudflare.txt"), []byte("8.8.0"), 0o644)
	if len(Current(dir, "cloudflare")) != len(Snapshot("cloudflare")) {
		t.Error("a damaged file must fall back to the snapshot")
	}
}
