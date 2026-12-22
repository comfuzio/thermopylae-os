package api

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/capture"
)

func TestCaptures(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "20261222-120000.pcap"), []byte("0123456789"), 0o600)
	captureFile = func(id string) (string, error) {
		if _, err := capture.File(id); err != nil {
			return "", err
		}
		return filepath.Join(dir, id+".pcap"), nil
	}
	defer func() { captureFile = capture.File }()

	f, _, b := start(t)
	for _, p := range []string{"/api/captures", "/api/captures/20261222-120000.pcap"} {
		b.want(401, "GET", p, "")
	}
	b.want(401, "POST", "/api/captures", "{}")
	b.want(204, "POST", "/api/login", right)
	if s := b.want(200, "GET", "/api/captures", ""); !strings.Contains(s, `"running":null`) || !strings.Contains(s, "20261222-120000") {
		t.Error(s)
	}
	b.want(204, "POST", "/api/captures", `{"on":"network:home","seconds":60,"mb":20,"own":true,"client":"1.2.3.4","router":"1.2.3.5"}`)
	if !strings.HasPrefix(f.asked, `capture {"on":"network:home"`) || strings.Contains(f.asked, "client") {
		t.Error("only the connection itself says who asks:", f.asked)
	}
	b.want(400, "POST", "/api/captures", `{"dev":"lo"}`)
	b.want(204, "POST", "/api/captures/stop", "")
	b.want(204, "DELETE", "/api/captures/20261222-120000", "")
	if f.asked != "capture-delete 20261222-120000" {
		t.Error(f.asked)
	}
	if s := b.want(200, "GET", "/api/captures/20261222-120000.pcap", ""); s != "0123456789" {
		t.Error(s)
	}
	for _, p := range []string{"20261222-120000", "20261222-120001.pcap", "..%2f..%2fetc%2fpasswd.pcap", "x.pcap"} {
		b.want(404, "GET", "/api/captures/"+p, "")
	}
}

func TestConnection(t *testing.T) {
	type ends struct{ client, router netip.Addr }
	got := make(chan ends, 1)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, l := connection(r)
		got <- ends{c, l}
	}))
	defer s.Close()
	r, err := http.Get(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	here := netip.MustParseAddr("127.0.0.1")
	if x := <-got; x.client != here || x.router != here {
		t.Error(x)
	}
}
