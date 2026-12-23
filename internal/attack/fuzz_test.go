// Package attack holds tests that throw hostile input at everything that reads
// something from outside. Each FuzzX also runs its examples in a normal
// "go test"; to search for more: go test ./internal/attack -fuzz FuzzX -fuzztime 1m
package attack

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/api"
	"github.com/comfuzio/thermopylae-os/internal/backup"
	"github.com/comfuzio/thermopylae-os/internal/compile"
	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/keys"
	"github.com/comfuzio/thermopylae-os/internal/lists"
	"github.com/comfuzio/thermopylae-os/internal/loop"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

func full(t testing.TB) []byte {
	b, err := os.ReadFile("../config/testdata/full.json")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Whatever is accepted must compile, and read the same after it was stored.
func FuzzConfig(f *testing.F) {
	f.Add(full(f))
	f.Add([]byte(`{"version":1}`))
	f.Add([]byte(`{"version":1,"networks":[{"name":"lan","address":"10.0.0.1/24"}]}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		c, err := config.Parse(b)
		if err != nil {
			return
		}
		compile.Ruleset(c)
		compile.Files(c)
		compile.GroupUpdate(c, nil, nil)
		stored := c.JSON()
		again, err := config.ParseStored(stored)
		if err != nil {
			t.Fatalf("accepted, but not when read again: %v\n%s", err, stored)
		}
		if !bytes.Equal(stored, again.JSON()) {
			t.Errorf("changed by storing it:\n%s\n%s", stored, again.JSON())
		}
	})
}

func FuzzWireGuard(f *testing.F) {
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	f.Add("home", "[Interface]\nPrivateKey = "+key+"\nAddress = 10.64.0.2/32,fc00::2/128\nDNS = 10.64.0.1\nPostUp = reboot\n\n[Peer]\nPublicKey = "+key+"\nAllowedIPs = 0.0.0.0/0,::0/0\nEndpoint = 192.0.2.1:51820\n")
	f.Fuzz(func(t *testing.T, name, text string) {
		v, _, err := config.ImportWireGuard(name, text)
		if err != nil {
			return
		}
		// The web interface puts it into the configuration, which must refuse what is not clean.
		v.Path = 10
		c, err := config.Parse(full(t))
		if err != nil {
			t.Fatal(err)
		}
		c.VPNs, c.Groups, c.Rules, c.Forwards = []config.VPN{v}, nil, nil, nil
		if c, err = config.Parse(c.JSON()); err != nil {
			return
		}
		v = c.VPNs[0]
		for _, s := range []string{v.Name, v.PrivateKey, v.PublicKey, v.PresharedKey, v.Endpoint} {
			if strings.ContainsAny(s, "\n\r\x00 \"';") {
				t.Errorf("accepted: %q", s)
			}
		}
	})
}

// A list never blocks private addresses, or most of the internet.
func FuzzList(f *testing.F) {
	f.Add([]byte("192.0.2.1\n198.51.100.0/24\n"))
	f.Add([]byte(`{"a":["203.0.113.0/24","2001:db8::/32"],"b":{"c":"192.0.2.0/24"}}`))
	f.Add([]byte("<html>"))
	f.Fuzz(func(t *testing.T, b []byte) {
		l, err := lists.Parse(b)
		if err != nil {
			return
		}
		if len(l) == 0 {
			t.Error("an empty list was accepted")
		}
		for _, p := range l {
			if !p.IsValid() || p != p.Masked() || p.Bits() < 8 || p.Addr().IsPrivate() || p.Addr().IsLoopback() {
				t.Errorf("accepted: %s", p)
			}
		}
	})
}

func FuzzSettingsFile(f *testing.F) {
	f.Add([]byte(`{"kind":"thermopylae-settings","version":1,"kdf":"pbkdf2-sha256","cipher":"aes-256-gcm","iterations":100000,"salt":"AAAAAAAAAAAAAAAAAAAAAA==","nonce":"AAAAAAAAAAAAAAAA","data":"AAAA"}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		if h, err := backup.Read(b); err == nil && (h.Iterations > 10_000_000 || len(h.Nonce) != 12) {
			t.Errorf("accepted: %+v", h)
		}
	})
}

// These come from anybody on a network cable.
func FuzzLoopFrame(f *testing.F) {
	f.Add(make([]byte, 64))
	f.Fuzz(func(t *testing.T, b []byte) { loop.Parse(loop.ID{}, b) })
}

// Statements that nobody signed must change nothing, whatever they say.
func FuzzKeyStatement(f *testing.F) {
	f.Add([]byte(`{"type":"thermopylae-keys","kind":"revoke","generation":1,"key":"AA","since":"2026-01-01T00:00:00Z"}`), []byte("signature"))
	f.Add([]byte(`{"type":"thermopylae-keys","kind":"keys","generation":2}`), []byte{})
	old := keys.VerifyFunc
	f.Cleanup(func() { keys.VerifyFunc = old })
	keys.VerifyFunc = func(_, _, _ []byte) (keys.Signature, error) {
		return keys.Signature{}, errors.New("not signed by us")
	}
	f.Fuzz(func(t *testing.T, statement, sig []byte) {
		trust := &keys.Trust{Generations: []keys.Generation{{KeySet: keys.KeySet{Generation: 1}}}}
		var c keys.Chain
		raw, _ := json.Marshal(map[string]any{"statements": []any{map[string]any{
			"statement": base64.StdEncoding.EncodeToString(statement), "signatures": []string{base64.StdEncoding.EncodeToString(sig)}}}})
		if err := json.Unmarshal(raw, &c); err != nil {
			t.Fatal(err)
		}
		trust.Apply(c)
		if len(trust.Generations) != 1 || len(trust.Revoked) != 0 {
			t.Errorf("an unsigned statement was believed: %+v", trust)
		}
	})
}

// server is the web interface in front of daemons that accept everything.
func server(password func(string) bool) (http.Handler, *api.Server) {
	s := api.New(fstest.MapFS{"index.html": {Data: []byte("page")}, "assets/a.js": {Data: []byte("code")}})
	s.Call = func(socket, op string, args, out any, _ time.Duration) error {
		if op == "login" && !password(args.(api.Credentials).Password) {
			return &rpc.Error{Text: "wrong"}
		}
		return nil
	}
	return s.Handler(), s
}

func ask(h http.Handler, method, path, cookie, body string, head ...string) *http.Response {
	r := httptest.NewRequest(method, "https://router.test/", strings.NewReader(body))
	r.URL.Path = path
	for i := 0; i < len(head); i += 2 {
		if head[i] == "Host" {
			r.Host = head[i+1]
		} else {
			r.Header.Set(head[i], head[i+1])
		}
	}
	if cookie != "" {
		r.Header.Set("Cookie", cookie)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Result()
}

func login(t testing.TB, h http.Handler) string {
	a := ask(h, "POST", "/api/login", "", `{"user":"admin","password":"right"}`)
	if a.StatusCode != http.StatusNoContent {
		t.Fatal("no login: ", a.Status)
	}
	return strings.Split(a.Header.Get("Set-Cookie"), ";")[0]
}

func FuzzAPI(f *testing.F) {
	for _, p := range []string{"/api/config", "/api/config/check", "/api/config/confirm", "/api/vpn/parse", "/api/settings/open", "/api/alerts/subscribe",
		"/api/crowdsec/block", "/api/packages/fetch", "/api/capture", "/api/tools", "/api/cloud/link", "/api/login", "/assets/a.js", "/../../etc/passwd"} {
		f.Add("POST", p, `{"name":"x"}`)
		f.Add("GET", p, "")
	}
	h, _ := server(func(s string) bool { return s == "right" })
	cookie := login(f, h)
	f.Fuzz(func(t *testing.T, method, path, body string) {
		if strings.HasPrefix(path, "/api/events") || path == "/api/logout" || strings.Trim(method, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" || method == "" {
			return
		}
		a := ask(h, method, path, cookie, body)
		// 503 is an answer: no "ip" program, or no daemon behind this test.
		if a.StatusCode >= 500 && a.StatusCode != http.StatusServiceUnavailable {
			b, _ := io.ReadAll(a.Body)
			t.Errorf("%s %q: %s %s", method, path, a.Status, b)
		}
	})
}
