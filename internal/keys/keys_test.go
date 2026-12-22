package keys

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Throwaway keys only, made by gpg in a temporary directory.
type pgp struct {
	t    *testing.T
	home string
	n    int
}

func newPGP(t *testing.T) *pgp {
	for _, p := range []string{"gpg", "gpgv"} {
		if _, err := exec.LookPath(p); err != nil || os.PathSeparator != '/' {
			t.Skip("needs gpg on Linux")
		}
	}
	home, err := os.MkdirTemp("/tmp", "gpg") // GnuPG wants a short path for its sockets
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { exec.Command("gpgconf", "--homedir", home, "--kill", "all").Run(); os.RemoveAll(home) })
	return &pgp{t: t, home: home}
}

func (p *pgp) gpg(args ...string) []byte {
	p.t.Helper()
	out, err := exec.Command("gpg", append([]string{"--homedir", p.home, "--batch", "--yes", "--passphrase", "", "--pinentry-mode", "loopback"}, args...)...).Output()
	if err != nil {
		p.t.Fatalf("gpg %v: %v", args, err)
	}
	return out
}

// key makes a key and returns it as a KeySet entry.
func (p *pgp) key(name, role string) UpdateKey {
	p.n++
	name = fmt.Sprintf("%s %d", name, p.n)
	// Made in the past, so that signatures can be dated before today.
	p.gpg("--faked-system-time", "20190101T000000!", "--quick-generate-key", name, "ed25519", "sign", "never")
	b := p.gpg("--export", name)
	for _, l := range strings.Split(string(p.gpg("--with-colons", "--list-keys", name)), "\n") {
		if f := strings.Split(l, ":"); f[0] == "fpr" {
			return UpdateKey{Role: role, Fingerprint: f[9], Key: base64.StdEncoding.EncodeToString(b)}
		}
	}
	p.t.Fatal("no fingerprint")
	return UpdateKey{}
}

// sign makes a detached signature, as if made at when (zero: now).
func (p *pgp) sign(k UpdateKey, data []byte, when time.Time) string {
	p.t.Helper()
	f := filepath.Join(p.home, "data")
	os.WriteFile(f, data, 0o600)
	args := []string{"--local-user", k.Fingerprint, "--detach-sign", "-o", f + ".sig"}
	if !when.IsZero() {
		args = append([]string{"--faked-system-time", when.UTC().Format("20060102T150405") + "!"}, args...)
	}
	p.gpg(append(args, f)...)
	b, _ := os.ReadFile(f + ".sig")
	return base64.StdEncoding.EncodeToString(b)
}

func cert(t *testing.T, name string) PackageKey {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, NotBefore: time.Now(), NotAfter: time.Now().AddDate(100, 0, 0)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, priv)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(der)
	return PackageKey{Role: "primary", SHA256: hex.EncodeToString(sum[:]), Certificate: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))}
}

type gen struct {
	set             KeySet
	primary, backup UpdateKey
}

func (p *pgp) generation(n int, until string) gen {
	g := gen{primary: p.key(fmt.Sprintf("gen%d primary", n), "primary"), backup: p.key(fmt.Sprintf("gen%d backup", n), "backup")}
	backup := cert(p.t, "packages backup")
	backup.Role = "backup"
	g.set = KeySet{Generation: n, ValidUntil: until, Updates: []UpdateKey{g.primary, g.backup}, Packages: []PackageKey{cert(p.t, "packages"), backup}}
	return g
}

func statement(t *testing.T, s Statement) []byte {
	s.Type = "thermopylae-keys"
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (p *pgp) rotate(by UpdateKey, next KeySet, when time.Time, more ...UpdateKey) Signed {
	return p.signed(statement(p.t, Statement{Kind: "rotate", Next: &next}), when, append([]UpdateKey{by}, more...)...)
}

func (p *pgp) revoke(by UpdateKey, generation int, key, since string) Signed {
	return p.revokeAt(time.Time{}, generation, key, since, by)
}

// revokeAt is a revocation signed by each of by, as if at when.
func (p *pgp) revokeAt(when time.Time, generation int, key, since string, by ...UpdateKey) Signed {
	return p.signed(statement(p.t, Statement{Kind: "revoke", Generation: generation, Key: key, Since: since, Reason: "copied"}), when, by...)
}

func (p *pgp) signed(b []byte, when time.Time, by ...UpdateKey) Signed {
	s := Signed{Statement: base64.StdEncoding.EncodeToString(b)}
	for _, k := range by {
		s.Signatures = append(s.Signatures, p.sign(k, b, when))
	}
	return s
}

func (p *pgp) manifest(by UpdateKey, when time.Time) ([]byte, []byte) {
	data := []byte(strings.Repeat("a", 64) + "  thermopylae-os_0.2.0.efi\n")
	sig, _ := base64.StdEncoding.DecodeString(p.sign(by, data, when))
	return data, sig
}

func date(s string) time.Time { d, _ := time.Parse(time.DateOnly, s); return d }

func anchor(t *testing.T, s KeySet) *Trust {
	tr, err := Anchor(s)
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func wantErr(t *testing.T, err error, part string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), part) {
		t.Errorf("want an error with %q, got %v", part, err)
	}
}

func TestFingerprint(t *testing.T) {
	p := newPGP(t)
	k := p.key("test", "primary")
	b, _ := base64.StdEncoding.DecodeString(k.Key)
	if f, err := Fingerprint(b); err != nil || f != k.Fingerprint {
		t.Errorf("got %s %v, gpg says %s", f, err, k.Fingerprint)
	}
	if _, err := Fingerprint([]byte("nonsense")); err == nil {
		t.Error("nonsense has no fingerprint")
	}
	s := KeySet{Generation: 1, ValidUntil: "2036-12-31", Updates: []UpdateKey{k}}
	s.Updates[0].Fingerprint = strings.Repeat("A", 40)
	if s.check() == nil {
		t.Error("a key under a wrong fingerprint must be refused")
	}
}

// A router two generations behind walks to the newest keys and installs what
// they signed; what the oldest keys sign after they were replaced does not count.
func TestTwoGenerationsBehind(t *testing.T) {
	p := newPGP(t)
	g1, g2, g3 := p.generation(1, "2036-12-31"), p.generation(2, "2038-12-31"), p.generation(3, "2040-12-31")
	tr := anchor(t, g1.set)
	tr.Apply(Chain{[]Signed{p.rotate(g2.backup, g3.set, date("2024-01-01")), p.rotate(g1.primary, g2.set, date("2023-01-01"))}})
	if c := tr.Current(); c.Generation != 3 || len(tr.Warnings) != 0 {
		t.Fatalf("at generation %d, warnings %q", c.Generation, tr.Warnings)
	}
	if err := tr.VerifyManifest(p.manifest(g3.primary, time.Time{})); err != nil {
		t.Error(err)
	}
	// Older generations sign nothing any more, whatever date they write.
	wantErr(t, tr.VerifyManifest(p.manifest(g2.primary, date("2023-06-01"))), "of generation 2, which newer keys replaced on 2024-01-01")
	wantErr(t, tr.VerifyManifest(p.manifest(g1.primary, date("2022-06-01"))), "which newer keys replaced on 2023-01-01")
	// The router remembers: the image's anchor and the stored state give the same.
	b, _ := json.Marshal(tr)
	var stored Trust
	json.Unmarshal(b, &stored)
	again := anchor(t, g1.set)
	again.Merge(&stored)
	again.Apply()
	if again.Current().Generation != 3 {
		t.Errorf("forgot generation 3: %d", again.Current().Generation)
	}
	// An image with generation 2 as anchor continues from there, too.
	newer := anchor(t, g2.set)
	newer.Merge(&stored)
	if newer.Current().Generation != 3 {
		t.Errorf("an image of generation 2 forgot generation 3: %d", newer.Current().Generation)
	}
}

func TestForgedRotation(t *testing.T) {
	p := newPGP(t)
	g1, g2 := p.generation(1, "2036-12-31"), p.generation(2, "2038-12-31")
	stranger := p.generation(2, "2099-12-31")
	tr := anchor(t, g1.set)
	// Signed by a stranger, and keys whose fingerprint is not theirs, signed by us.
	bad := g2.set
	bad.Updates = []UpdateKey{g2.primary}
	bad.Updates[0].Fingerprint = stranger.primary.Fingerprint
	tr.Apply(Chain{[]Signed{p.rotate(stranger.primary, stranger.set, time.Time{}), p.rotate(g1.primary, bad, time.Time{}),
		{Statement: "%%%", Signatures: []string{"x"}}}})
	if tr.Current().Generation != 1 {
		t.Fatalf("moved to forged keys: generation %d", tr.Current().Generation)
	}
	if len(tr.Warnings) != 1 || !strings.Contains(tr.Warnings[0], "not signed with keys this router trusts") {
		t.Errorf("warnings: %q", tr.Warnings)
	}
	wantErr(t, tr.VerifyManifest(p.manifest(stranger.primary, time.Time{})), "not signed with any key this router knows")
	// A statement of the right kind cannot be made from something else we signed.
	data, sig := p.manifest(g1.primary, time.Time{})
	tr.Apply(Chain{[]Signed{{Statement: base64.StdEncoding.EncodeToString(data), Signatures: []string{base64.StdEncoding.EncodeToString(sig)}}}})
	if tr.Current().Generation != 1 {
		t.Error("moved on something that is not a statement")
	}
}

// Expired keys: what they sign afterwards does not count, but they can still
// introduce the next generation, so that a router never gets stuck.
func TestExpired(t *testing.T) {
	p := newPGP(t)
	g1, g2 := p.generation(1, "2020-12-31"), p.generation(2, "2099-12-31")
	tr := anchor(t, g1.set)
	tr.Apply()
	if len(tr.Warnings) != 1 || !strings.Contains(tr.Warnings[0], "expired on 2020-12-31") {
		t.Errorf("warnings: %q", tr.Warnings)
	}
	wantErr(t, tr.VerifyManifest(p.manifest(g1.primary, time.Time{})), "which was valid only until 2020-12-31")
	if err := tr.VerifyManifest(p.manifest(g1.primary, date("2020-12-31").Add(23*time.Hour))); err != nil {
		t.Errorf("signed on the last valid day: %v", err)
	}
	tr.Apply(Chain{[]Signed{p.rotate(g1.backup, g2.set, time.Time{})}})
	if tr.Current().Generation != 2 || len(tr.Warnings) != 1 || !strings.Contains(tr.Warnings[0], "That is accepted, so that updates never stop") {
		t.Fatalf("generation %d, warnings %q", tr.Current().Generation, tr.Warnings)
	}
	if err := tr.VerifyManifest(p.manifest(g2.primary, time.Time{})); err != nil {
		t.Error(err)
	}
}

func TestRevocation(t *testing.T) {
	p := newPGP(t)
	g1, g2 := p.generation(1, "2036-12-31"), p.generation(2, "2038-12-31")
	thief := p.generation(2, "2099-12-31")
	tr := anchor(t, g1.set)
	// Someone copied the primary key, and introduced keys of their own with it ...
	tr.Apply(Chain{[]Signed{p.rotate(g1.primary, thief.set, date("2023-03-01"))}})
	if tr.Current().Generation != 2 {
		t.Fatal("the rotation was not accepted")
	}
	// ... until we revoke it with the backup and introduce the real ones.
	chain := Chain{[]Signed{p.revoke(g1.backup, 1, g1.primary.Fingerprint, "2023-02-01T00:00:00Z"), p.rotate(g1.backup, g2.set, date("2023-04-01"))}}
	tr.Apply(chain)
	if c := tr.Current(); c.Generation != 2 || c.Updates[0].Fingerprint != g2.primary.Fingerprint {
		t.Fatalf("not at the real generation 2: %+v", c.Updates)
	}
	wantErr(t, tr.VerifyManifest(p.manifest(thief.primary, time.Time{})), "not signed with any key this router knows")
	// Whatever date it writes.
	wantErr(t, tr.VerifyManifest(p.manifest(g1.primary, date("2023-03-15"))), "which was revoked on 2023-02-01")
	wantErr(t, tr.VerifyManifest(p.manifest(g1.primary, date("2023-01-15"))), "which was revoked on 2023-02-01")
	// A key of another generation cannot revoke.
	tr.Apply(chain, Chain{[]Signed{p.revoke(g1.backup, 2, g2.primary.Fingerprint, "2027-01-01T00:00:00Z")}})
	if len(tr.Revoked) != 1 {
		t.Errorf("revoked: %+v", tr.Revoked)
	}
	if strings.Contains(string(tr.Keyring()), string(must64(g1.primary.Key))) {
		t.Error("the revoked key is still in the keyring for systemd")
	}
}

func must64(s string) []byte { b, _ := base64.StdEncoding.DecodeString(s); return b }

func TestConflict(t *testing.T) {
	p := newPGP(t)
	g1, a, b := p.generation(1, "2036-12-31"), p.generation(2, "2038-12-31"), p.generation(2, "2038-12-31")
	tr := anchor(t, g1.set)
	tr.Apply(Chain{[]Signed{p.rotate(g1.primary, a.set, time.Time{}), p.rotate(g1.backup, b.set, time.Time{})}})
	if tr.Current().Generation != 1 || len(tr.Warnings) != 1 || !strings.Contains(tr.Warnings[0], "two different sets of keys") {
		t.Errorf("generation %d, warnings %q", tr.Current().Generation, tr.Warnings)
	}
}

func TestRefresh(t *testing.T) {
	p := newPGP(t)
	g1, g2 := p.generation(1, "2036-12-31"), p.generation(2, "2038-12-31")
	d := t.TempDir()
	image, state, ring, verity := filepath.Join(d, "image"), filepath.Join(d, "trust.json"), filepath.Join(d, "etc/import-pubring.pgp"), filepath.Join(d, "verity.d")
	os.MkdirAll(image, 0o755)
	b, _ := json.Marshal(g1.set)
	os.WriteFile(filepath.Join(image, "generation.json"), b, 0o644)
	os.MkdirAll(verity, 0o755)
	os.WriteFile(filepath.Join(verity, "thermopylae-9-primary.crt"), []byte("old"), 0o644)
	os.WriteFile(filepath.Join(verity, "someone-else.crt"), []byte("theirs"), 0o644)
	chain, _ := json.Marshal(Chain{[]Signed{p.rotate(g1.primary, g2.set, time.Time{})}})
	tr, err := refresh(image, state, ring, verity, chain)
	if err != nil || tr.Current().Generation != 2 {
		t.Fatalf("%v", err)
	}
	if r, _ := os.ReadFile(ring); len(r) == 0 || string(r) != string(tr.Keyring()) {
		t.Error("no keyring for systemd")
	}
	files, _ := filepath.Glob(filepath.Join(verity, "*"))
	if len(files) != 5 { // two each of generations 1 and 2, and someone else's
		t.Errorf("certificates: %q", files)
	}
	// Later, with nothing downloaded, or something damaged: it stays.
	tr, err = refresh(image, state, ring, verity, []byte("{nonsense"))
	if err != nil || tr.Current().Generation != 2 || len(tr.Warnings) != 1 {
		t.Errorf("%v %+v", err, tr)
	}
	if l, _ := load(image, state); l.Current().Generation != 2 {
		t.Error("not stored")
	}
}

// The owner's scripts and the router agree: release/create-keys, rotate-keys
// and revoke-key, with throwaway keys.
func TestReleaseScripts(t *testing.T) {
	newPGP(t)
	for _, p := range []string{"bash", "jq", "openssl", "base64"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skip("needs " + p)
		}
	}
	d, err := os.MkdirTemp("/tmp", "k") // short, for GnuPG
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, g := range []string{"1", "2", "3"} {
			exec.Command("gpgconf", "--homedir", filepath.Join(d, g, "gnupg"), "--kill", "all").Run()
		}
		os.RemoveAll(d)
	})
	run := func(env string, args ...string) string {
		t.Helper()
		c := exec.Command("bash", args...)
		c.Dir = "../.."
		c.Env = append(os.Environ(), strings.Fields(env)...)
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	chain := filepath.Join(d, "chain.json")
	// Generation 2 takes over the Secure Boot keys of 1: routers have them enrolled.
	c := exec.Command("bash", "release/create-keys", "--test", filepath.Join(d, "2"))
	c.Dir, c.Env = "../..", append(os.Environ(), "GENERATION=2")
	if out, err := c.CombinedOutput(); err == nil || !strings.Contains(string(out), "needs PREVIOUS") {
		t.Errorf("generation 2 made without the generation before: %s", out)
	}
	os.RemoveAll(filepath.Join(d, "2"))
	run("GENERATION=1", "release/create-keys", "--test", filepath.Join(d, "1"))
	run("GENERATION=2 PREVIOUS="+filepath.Join(d, "1"), "release/create-keys", "--test", filepath.Join(d, "2"))
	run("GENERATION=3 PREVIOUS="+filepath.Join(d, "2"), "release/create-keys", "--test", filepath.Join(d, "3"))
	for _, f := range []string{"secureboot.crt", "secureboot-backup.key", "auto/db.auth", "auto/PK.auth"} {
		a, _ := os.ReadFile(filepath.Join(d, "1", f))
		b, _ := os.ReadFile(filepath.Join(d, "3", f))
		if len(a) == 0 || string(a) != string(b) {
			t.Errorf("generation 3 has another %s than generation 1", f)
		}
	}
	run("", "release/rotate-keys", filepath.Join(d, "1"), filepath.Join(d, "2"), chain)
	run("", "release/rotate-keys", filepath.Join(d, "2"), filepath.Join(d, "3"), chain, "backup")
	c = exec.Command("bash", "release/rotate-keys", filepath.Join(d, "1"), filepath.Join(d, "3"), chain)
	c.Dir = "../.."
	if out, err := c.CombinedOutput(); err == nil || !strings.Contains(string(out), "the next after 1 is 2") {
		t.Errorf("skipped a generation: %s", out)
	}
	var g1, g3 KeySet
	if err := readJSON(filepath.Join(d, "1", "generation.json"), &g1); err != nil {
		t.Fatal(err)
	}
	readJSON(filepath.Join(d, "3", "generation.json"), &g3)
	if until, _ := g1.until(); until.Before(time.Now().AddDate(9, 0, 0)) {
		t.Errorf("valid only until %s", g1.ValidUntil)
	}
	run("", "release/revoke-key", filepath.Join(d, "3"), chain, g3.Packages[0].SHA256, "2020-01-01T00:00:00Z", "a test")
	var ch Chain
	readJSON(chain, &ch)
	tr := anchor(t, g1)
	tr.Apply(ch)
	if tr.Current().Generation != 3 || len(tr.Revoked) != 1 || len(tr.Warnings) != 0 {
		t.Errorf("generation %d, revoked %+v, warnings %q", tr.Current().Generation, tr.Revoked, tr.Warnings)
	}
	if len(tr.PackageCerts()) != 5 { // 2 + 2 + 1 not revoked
		t.Errorf("certificates: %d", len(tr.PackageCerts()))
	}
	// An image of generation 3 leaves the revoked certificate out.
	verity := filepath.Join(d, "verity.d")
	run("", "build/package-certs", filepath.Join(d, "3", "generation.json"), chain, verity)
	if files, _ := filepath.Glob(filepath.Join(verity, "*")); len(files) != 1 || filepath.Base(files[0]) != "packages-backup.crt" {
		t.Errorf("certificates for the image: %q", files)
	}
	// Before the first statement there is no chain, and both go in.
	both := filepath.Join(d, "verity-both")
	run("", "build/package-certs", filepath.Join(d, "3", "generation.json"), "/dev/null", both)
	if files, _ := filepath.Glob(filepath.Join(both, "*")); len(files) != 2 {
		t.Errorf("certificates without a chain: %q", files)
	}
	// The server merges copies of a statement: a damaged one there hides nothing.
	server := filepath.Join(d, "server")
	os.MkdirAll(filepath.Join(server, "stable"), 0o755)
	damaged := Chain{Statements: []Signed{{Statement: ch.Statements[0].Statement, Signatures: []string{"AA=="}}}}
	b, _ := json.Marshal(damaged)
	os.WriteFile(filepath.Join(server, "stable", "keys.json"), b, 0o644)
	if _, err := exec.LookPath("rsync"); err == nil {
		run("", "server/updates/publish-keys", chain, server)
		var published Chain
		readJSON(filepath.Join(server, "stable", "keys.json"), &published)
		if len(published.Statements) != len(ch.Statements) {
			t.Errorf("published %d statements, want %d", len(published.Statements), len(ch.Statements))
		}
		tr = anchor(t, g1)
		tr.Apply(published)
		if tr.Current().Generation != 3 {
			t.Errorf("from the server: generation %d", tr.Current().Generation)
		}
	}
}
