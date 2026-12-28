package netd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUniFiRelease(t *testing.T) {
	list := func(version, url string) []byte {
		return []byte(`{"_embedded":{"firmware":[{"version":"` + version + `","_links":{"data":{"href":"` + url + `"}}}]}}`)
	}
	const good = "https://fw-download.ubnt.com/data/unifi/f54e-uos-deb13-amd64-11.1.65-38186-1.deb"
	if r, err := parseUniFi(list("v11.1.65-38186-1", good)); err != nil || r.Version != "11.1.65" || r.URL != good {
		t.Errorf("%+v %v", r, err)
	}
	for _, b := range [][]byte{nil, []byte(`{}`), list("v11; reboot", good), list("v11.1.65-1", "http://fw-download.ubnt.com/a.deb"), list("v11.1.65-1", "https://fw-download.ubnt.com.example.net/a.deb"), list("v11.1.65-1", "https://fw-download.ubnt.com/a.sh")} {
		if r, err := parseUniFi(b); err == nil {
			t.Errorf("%s: taken as %+v", b, r)
		}
	}
	for _, x := range []struct {
		a, b string
		want bool
	}{{"11.1.65", "10.6.111", true}, {"10.6.111", "10.6.109", true}, {"10.6.9", "10.6.10", false}, {"11.1.65", "11.1.65", false}} {
		if NewerVersion(x.a, x.b) != x.want {
			t.Errorf("%s newer than %s: not %v", x.a, x.b, x.want)
		}
	}
}

// A container writes its own files: one must not lead the router out of its folder.
func TestReadInside(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in")
	os.Mkdir(in, 0o755)
	os.WriteFile(filepath.Join(dir, "secret"), []byte("1.2.3"), 0o600)
	os.WriteFile(filepath.Join(in, "version"), []byte("11.1.65\n"), 0o600)
	os.WriteFile(filepath.Join(in, "long"), []byte(strings.Repeat("1", 5000)), 0o600)
	os.Symlink("../secret", filepath.Join(in, "link"))
	if s := readInside(in, "version"); s != "11.1.65" {
		t.Errorf("%q", s)
	}
	if s := readInside(in, "link"); s != "" {
		t.Errorf("followed a link: %q", s)
	}
	if s := readInside(in, "long"); len(s) > 100 {
		t.Errorf("%d bytes", len(s))
	}
}
