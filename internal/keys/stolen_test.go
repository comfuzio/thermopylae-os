package keys

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The cases of the security review of 2026-12-22: someone has a copy of one
// key, and writes whatever date suits them into its signatures.

func revokedKeys(t *Trust) []string {
	var out []string
	for _, r := range t.Revoked {
		out = append(out, r.Key)
	}
	slices.Sort(out)
	return out
}

func wantRevoked(t *testing.T, tr *Trust, keys ...string) {
	t.Helper()
	slices.Sort(keys)
	if got := revokedKeys(tr); !slices.Equal(got, keys) {
		t.Errorf("revoked %q, want %q", got, keys)
	}
}

// 1. A revoked key introduces nothing, whatever date it writes.
func TestRevokedKeyBackdatesRotation(t *testing.T) {
	p := newPGP(t)
	g1, g2, thief := p.generation(1, "2036-12-31"), p.generation(2, "2038-12-31"), p.generation(2, "2099-12-31")
	revoke := p.revoke(g1.backup, 1, g1.primary.Fingerprint, "2019-06-01T00:00:00Z")
	forged := p.rotate(g1.primary, thief.set, date("2019-03-01")) // before the revocation, by its own date
	tr := anchor(t, g1.set)
	tr.Apply(Chain{[]Signed{revoke, forged}})
	if tr.Current().Generation != 1 {
		t.Fatalf("the revoked key introduced generation %d", tr.Current().Generation)
	}
	// A router that took the thief's keys before it saw the revocation gives them up again ...
	early := anchor(t, g1.set)
	early.Apply(Chain{[]Signed{forged}})
	if early.Current().Generation != 2 {
		t.Fatal("the rotation was not taken at first")
	}
	honest := p.rotate(g1.backup, g2.set, date("2023-04-01"))
	early.Apply(Chain{[]Signed{revoke, forged, honest}})
	if c := early.Current(); c.Generation != 2 || c.Updates[0].Fingerprint != g2.primary.Fingerprint {
		t.Fatalf("not at the real generation 2: %+v", c.Updates)
	}
	// ... and the state it stores gives the same, also with only the image's chain.
	b, _ := json.Marshal(early)
	var stored Trust
	json.Unmarshal(b, &stored)
	again := anchor(t, g1.set)
	again.Merge(&stored)
	again.Apply(Chain{[]Signed{forged}})
	if c := again.Current(); c.Generation != 2 || c.Updates[0].Fingerprint != g2.primary.Fingerprint {
		t.Fatalf("stored state lost the real generation 2: %+v", c.Updates)
	}
	// A rotation the other key signed too stays.
	both := anchor(t, g1.set)
	both.Apply(Chain{[]Signed{p.rotate(g1.primary, g2.set, date("2023-04-01"), g1.backup), revoke}})
	if both.Current().Generation != 2 {
		t.Fatalf("a rotation signed by both keys was dropped: generation %d", both.Current().Generation)
	}
}

// 2. A revoked key revokes nothing, and the primary cannot revoke the backup.
func TestRevokedKeyCannotRevoke(t *testing.T) {
	p := newPGP(t)
	g1, g2, thief := p.generation(1, "2036-12-31"), p.generation(2, "2038-12-31"), p.generation(2, "2099-12-31")
	revoke := p.revoke(g1.backup, 1, g1.primary.Fingerprint, "2019-06-01T00:00:00Z")
	// Takeover: at the real generation 2, introduced by the backup.
	tr := anchor(t, g1.set)
	tr.Apply(Chain{[]Signed{revoke, p.rotate(g1.backup, g2.set, date("2023-04-01"))}})
	if tr.Current().Generation != 2 {
		t.Fatal("not at generation 2")
	}
	tr.Apply(Chain{[]Signed{
		revoke, p.rotate(g1.backup, g2.set, date("2023-04-01")),
		p.revokeAt(date("2019-03-01"), 1, g1.backup.Fingerprint, "1970-01-01T00:00:00Z", g1.primary),
		p.rotate(g1.primary, thief.set, date("2019-03-01")),
	}})
	if c := tr.Current(); c.Generation != 2 || c.Updates[0].Fingerprint != g2.primary.Fingerprint {
		t.Fatalf("taken over: %+v", c.Updates)
	}
	wantRevoked(t, tr, g1.primary.Fingerprint)
}

// 2. No key left: a key that is not revoked revokes both keys of its
// generation. One always stays, and what it introduced stays too.
func TestNeverWithoutKey(t *testing.T) {
	p := newPGP(t)
	g1, g2 := p.generation(1, "2036-12-31"), p.generation(2, "2038-12-31")
	rotation := p.rotate(g1.primary, g2.set, date("2023-04-01"), g1.backup)
	for _, by := range []gen{g1} {
		for _, signer := range []UpdateKey{by.primary, by.backup} {
			tr := anchor(t, g1.set)
			tr.Apply(Chain{[]Signed{rotation,
				p.revokeAt(time.Time{}, 1, g1.primary.Fingerprint, "1970-01-01T00:00:00Z", signer),
				p.revokeAt(time.Time{}, 1, g1.backup.Fingerprint, "1970-01-01T00:00:00Z", signer),
			}})
			if tr.Current().Generation != 2 {
				t.Errorf("signed by the %s: fell back to generation %d", signer.Role, tr.Current().Generation)
			}
			wantRevoked(t, tr, g1.primary.Fingerprint)
		}
	}
	// The same for the current generation: the backup stays, and still rotates.
	g3 := p.generation(3, "2040-12-31")
	tr := anchor(t, g2.set)
	tr.Apply(Chain{[]Signed{
		p.revokeAt(time.Time{}, 2, g2.backup.Fingerprint, "1970-01-01T00:00:00Z", g2.backup),
		p.revokeAt(time.Time{}, 2, g2.primary.Fingerprint, "1970-01-01T00:00:00Z", g2.backup),
	}})
	wantRevoked(t, tr, g2.primary.Fingerprint)
	if len(tr.Keyring()) == 0 {
		t.Fatal("no key left for systemd")
	}
	tr.Apply(Chain{[]Signed{p.rotate(g2.backup, g3.set, time.Time{})}})
	if tr.Current().Generation != 3 {
		t.Errorf("the backup can no longer rotate: generation %d", tr.Current().Generation)
	}
	// Only the backup revokes itself, while the primary still counts.
	tr = anchor(t, g2.set)
	tr.Apply(Chain{[]Signed{p.revokeAt(time.Time{}, 2, g2.backup.Fingerprint, "2020-01-01T00:00:00Z", g2.backup)}})
	wantRevoked(t, tr, g2.backup.Fingerprint)
}

// 2. Two keys that revoke each other: the backup wins, in any order.
func TestMutualRevocation(t *testing.T) {
	p := newPGP(t)
	g1 := p.generation(1, "2036-12-31")
	a := p.revokeAt(time.Time{}, 1, g1.backup.Fingerprint, "1970-01-01T00:00:00Z", g1.primary)
	b := p.revokeAt(time.Time{}, 1, g1.primary.Fingerprint, "2020-01-01T00:00:00Z", g1.backup)
	for _, order := range [][]Signed{{a, b}, {b, a}} {
		tr := anchor(t, g1.set)
		tr.Apply(Chain{order})
		wantRevoked(t, tr, g1.primary.Fingerprint)
	}
	// Seen one after the other, too.
	tr := anchor(t, g1.set)
	tr.Apply(Chain{[]Signed{a}})
	wantRevoked(t, tr)
	tr.Apply(Chain{[]Signed{b}})
	wantRevoked(t, tr, g1.primary.Fingerprint)
}

// 2. What a key revoked stops counting once it is revoked itself, unless the
// other key signed it too; and the primary cannot revoke the backup's
// package key.
func TestRevocationsOfARevokedKey(t *testing.T) {
	p := newPGP(t)
	g1 := p.generation(1, "2036-12-31")
	pkg, pkgBackup := g1.set.Packages[0].SHA256, g1.set.Packages[1].SHA256
	byPrimary := p.revokeAt(time.Time{}, 1, pkg, "2020-01-01T00:00:00Z", g1.primary)
	tr := anchor(t, g1.set)
	tr.Apply(Chain{[]Signed{byPrimary, p.revokeAt(time.Time{}, 1, pkgBackup, "2020-01-01T00:00:00Z", g1.primary)}})
	wantRevoked(t, tr, pkg)
	tr.Apply(Chain{[]Signed{byPrimary, p.revoke(g1.backup, 1, g1.primary.Fingerprint, "2020-01-01T00:00:00Z")}})
	wantRevoked(t, tr, g1.primary.Fingerprint)
	both := p.revokeAt(time.Time{}, 1, pkg, "2020-01-01T00:00:00Z", g1.primary, g1.backup)
	tr.Apply(Chain{[]Signed{both, p.revoke(g1.backup, 1, g1.primary.Fingerprint, "2020-01-01T00:00:00Z")}})
	wantRevoked(t, tr, g1.primary.Fingerprint, pkg)
}

// 3. A revoked package key counts for no list of packages, whatever its date.
func TestRevokedPackageKey(t *testing.T) {
	p := newPGP(t)
	g1 := p.generation(1, "2036-12-31")
	pkg := g1.set.Packages[0].SHA256
	tr := anchor(t, g1.set)
	tr.Apply(Chain{[]Signed{p.revoke(g1.backup, 1, pkg, "2026-01-01T00:00:00Z")}})
	for _, d := range []string{"2026-06-01", "2025-12-31", "2001-01-01"} {
		wantErr(t, tr.Check(pkg, date(d)), "which was revoked on 2026-01-01")
	}
	if err := tr.Check(g1.set.Packages[1].SHA256, date("2025-12-31")); err != nil {
		t.Error(err)
	}
	for name := range tr.PackageCerts() {
		if name != "thermopylae-1-backup.crt" {
			t.Errorf("revoked certificate for systemd: %s", name)
		}
	}
}

// 4. Once a newer generation is trusted, only it signs what is installed.
func TestReplacedKeys(t *testing.T) {
	p := newPGP(t)
	g1, g2 := p.generation(1, "2036-12-31"), p.generation(2, "2038-12-31")
	tr := anchor(t, g1.set)
	tr.Apply(Chain{[]Signed{p.rotate(g1.primary, g2.set, date("2023-04-01"), g1.backup)}})
	for _, d := range []string{"2023-03-01", "2023-05-01"} {
		wantErr(t, tr.VerifyManifest(p.manifest(g1.primary, date(d))), "newer keys replaced on 2023-04-01")
	}
	wantErr(t, tr.Check(g1.set.Packages[0].SHA256, date("2023-03-01")), "newer keys replaced on 2023-04-01")
	if err := tr.VerifyManifest(p.manifest(g2.backup, time.Time{})); err != nil {
		t.Error(err)
	}
	if ring := string(tr.Keyring()); strings.Contains(ring, string(must64(g1.primary.Key))) || !strings.Contains(ring, string(must64(g2.primary.Key))) {
		t.Error("systemd-sysupdate must only get the newest generation")
	}
	// Packages already installed keep starting: the older certificates stay for systemd.
	if _, ok := tr.PackageCerts()["thermopylae-1-primary.crt"]; !ok {
		t.Error("the package certificates of generation 1 are gone")
	}
}

// 6. A damaged copy of a statement does not hide the good one.
func TestDamagedCopy(t *testing.T) {
	p := newPGP(t)
	g1, g2 := p.generation(1, "2036-12-31"), p.generation(2, "2038-12-31")
	good := p.rotate(g1.primary, g2.set, time.Time{})
	bad := Signed{Statement: good.Statement, Signatures: []string{"AA=="}}
	tr := anchor(t, g1.set)
	tr.Apply(Chain{[]Signed{bad}}, Chain{[]Signed{good}})
	if tr.Current().Generation != 2 {
		t.Error("the damaged copy hid the rotation")
	}
	rev := p.revoke(g1.backup, 1, g1.set.Packages[0].SHA256, "2020-01-01T00:00:00Z")
	tr.Apply(Chain{[]Signed{good, {Statement: rev.Statement, Signatures: []string{"AA=="}}, rev}})
	wantRevoked(t, tr, g1.set.Packages[0].SHA256)
}

// 7. A revocation that comes with the image counts before the first look for updates.
func TestImageChainOnLoad(t *testing.T) {
	p := newPGP(t)
	g1 := p.generation(1, "2036-12-31")
	image := t.TempDir()
	b, _ := json.Marshal(g1.set)
	os.WriteFile(filepath.Join(image, "generation.json"), b, 0o644)
	b, _ = json.Marshal(Chain{[]Signed{p.revoke(g1.backup, 1, g1.set.Packages[0].SHA256, "2020-01-01T00:00:00Z")}})
	os.WriteFile(filepath.Join(image, "chain.json"), b, 0o644)
	tr, err := load(image, filepath.Join(t.TempDir(), "trust.json"))
	if err != nil {
		t.Fatal(err)
	}
	wantErr(t, tr.Check(g1.set.Packages[0].SHA256, date("2019-06-01")), "revoked")
}
