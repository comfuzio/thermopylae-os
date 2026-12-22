package packages

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/keys"
)

// trustOf makes the router trust the certificates in dir, as one generation.
func trustOf(dir string) *keys.Trust {
	g := keys.KeySet{Generation: 1, ValidUntil: "2099-12-31"}
	files, _ := filepath.Glob(filepath.Join(dir, "*.crt"))
	for _, f := range files {
		b, _ := os.ReadFile(f)
		p, _ := pem.Decode(b)
		sum := sha256.Sum256(p.Bytes)
		g.Packages = append(g.Packages, keys.PackageKey{Role: filepath.Base(f), SHA256: hex.EncodeToString(sum[:]), Certificate: string(b)})
	}
	return &keys.Trust{Generations: []keys.Generation{{KeySet: g}}}
}

func key(t *testing.T, dir, name string) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, c, c, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".crt"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		t.Fatal(err)
	}
	return k
}

func sign(t *testing.T, k *rsa.PrivateKey, data string) []byte {
	t.Helper()
	sum := sha256.Sum256([]byte(data))
	s, err := rsa.SignPKCS1v15(rand.Reader, k, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestIndexSignature(t *testing.T) {
	dir := t.TempDir()
	primary, backup, stranger := key(t, dir, "primary"), key(t, dir, "backup"), key(t, t.TempDir(), "stranger")
	entry := `{"name":"tailscale","version":"1.2.3","arch":"amd64","file":"a.raw","size":5,"sha256":"` + strings.Repeat("a", 64) + `"}`
	data := `{"date":"2026-12-18T00:00:00Z","packages":[` + entry + `],"unsafe":["tailscale 1.2.2"]}`
	for _, k := range []*rsa.PrivateKey{primary, backup} {
		i, err := Verify(trustOf(dir), []byte(data), sign(t, k, data))
		if err != nil {
			t.Fatal(err)
		}
		if !i.IsUnsafe("tailscale", "1.2.2") || i.IsUnsafe("tailscale", "1.2.3") {
			t.Error("unsafe versions")
		}
	}
	if _, err := Verify(trustOf(dir), []byte(data), sign(t, stranger, data)); err == nil {
		t.Error("a stranger's signature was accepted")
	}
	if _, err := Verify(trustOf(dir), []byte(data+" "), sign(t, primary, data)); err == nil {
		t.Error("a changed list was accepted")
	}
	if _, err := Verify(trustOf(t.TempDir()), []byte(data), sign(t, primary, data)); err == nil {
		t.Error("accepted without any certificate")
	}
	for _, bad := range []string{strings.Replace(data, "a.raw", "../../etc/a", 1), strings.Replace(data, "1.2.3", "../x", 1), strings.Replace(data, `"size":5`, `"size":0`, 1)} {
		if _, err := Verify(trustOf(dir), []byte(bad), sign(t, primary, bad)); err == nil {
			t.Errorf("accepted: %s", bad)
		}
	}
	// Signed after its generation of keys expired, by the index's own date.
	tr := trustOf(dir)
	tr.Generations[0].ValidUntil = "2026-12-17"
	if _, err := Verify(tr, []byte(data), sign(t, primary, data)); err == nil || !strings.Contains(err.Error(), "valid only until 2026-12-17") {
		t.Errorf("expired: %v", err)
	}
	tr.Generations[0].ValidUntil = "2026-12-18"
	if _, err := Verify(tr, []byte(data), sign(t, primary, data)); err != nil {
		t.Errorf("signed on the last day: %v", err)
	}
	// A revoked key counts for nothing, even if the list says it is older.
	revoked := trustOf(dir)
	for _, k := range revoked.Generations[0].Packages {
		revoked.Revoked = append(revoked.Revoked, keys.Revocation{Generation: 1, Key: k.SHA256, Since: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), Reason: "copied"})
	}
	if _, err := Verify(revoked, []byte(data), sign(t, primary, data)); err == nil || !strings.Contains(err.Error(), "which was revoked on 2027-01-01 (copied)") {
		t.Errorf("revoked: %v", err)
	}
	// Once newer keys are trusted, only they sign a list.
	replaced := trustOf(dir)
	replaced.Generations = append(replaced.Generations, keys.Generation{KeySet: keys.KeySet{Generation: 2, ValidUntil: "2099-12-31"}})
	if _, err := Verify(replaced, []byte(data), sign(t, primary, data)); err == nil || !strings.Contains(err.Error(), "which newer keys replaced") {
		t.Errorf("replaced: %v", err)
	}
}

func TestCompare(t *testing.T) {
	for _, p := range [][2]string{{"1.9", "1.10"}, {"1.9.9", "2.0"}, {"1.2", "1.2.1"}, {"1.106.6", "1.107.0"}} {
		if Compare(p[0], p[1]) >= 0 || Compare(p[1], p[0]) <= 0 || Compare(p[0], p[0]) != 0 {
			t.Errorf("%s should be older than %s", p[0], p[1])
		}
	}
}

func TestReleaseVersion(t *testing.T) {
	if v := releaseVersion([]byte("ID=_any\nPACKAGE_VERSION=1.2.3\n")); v != "1.2.3" {
		t.Error(v)
	}
}

func TestGet(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte("ok"))
	}))
	defer s.Close()
	if _, err := get(s.URL+"/missing", 10); !errors.Is(err, ErrNotPublished) {
		t.Errorf("nothing published yet: %v", err)
	}
	if b, err := get(s.URL+"/x", 10); err != nil || string(b) != "ok" {
		t.Errorf("%q %v", b, err)
	}
	// The network fails at first, as just after a start.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	defer func(r []time.Duration) { retries = r }(retries)
	retries = []time.Duration{10 * time.Millisecond, 300 * time.Millisecond}
	go func() {
		time.Sleep(100 * time.Millisecond)
		l, err := net.Listen("tcp", addr)
		if err != nil {
			return
		}
		http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("late")) }))
	}()
	if b, err := get("http://"+addr+"/x", 10); err != nil || string(b) != "late" {
		t.Errorf("asks again after a failure: %q %v", b, err)
	}
}
