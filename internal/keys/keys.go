// Package keys decides which signing keys a router trusts, and lets it follow
// the project from one generation of keys to the next without help.
//
// The image carries the generation of keys it was built with, its anchor. The
// update server and every image carry the chain: statements, each signed with
// an OpenPGP key of one generation, that introduce the next generation or
// revoke a key. A router walks the chain from what it trusts, however many
// generations it is behind, and remembers where it got to.
//
// The rules. The date in a signature is written by whoever signs, so it says
// nothing once a key may have been copied: no rule below trusts it to limit a
// revocation or a generation.
//
//  1. A revoked key counts for nothing: no rotation, no revocation, no update,
//     no list of packages, whatever date its signature carries. The date a
//     revocation names ("since") is only shown.
//  2. A generation stays trusted while at least one key that introduced it is
//     not revoked. So a rotation is signed with both keys, and survives the
//     loss of either.
//  3. The backup is above the primary. In each generation, the primary update
//     key is revoked by itself or by the backup; the backup only by itself. A
//     package key is revoked by an update key that is not revoked; the backup
//     package key only by the backup update key. A stolen primary can't take
//     the backup's place, and two keys that revoke each other leave the backup.
//  4. A generation keeps at least one update key and one package key: a
//     revocation that would take the last one does not count. A router is
//     never left without a key.
//  5. Two different next generations, both signed by keys that count, stop the
//     walk with a warning, unless the router trusts one of them already: then
//     it keeps that one.
//  6. Only the newest trusted generation signs what a router installs. Older
//     generations only introduce the next one, and keep their package
//     certificates for systemd, so packages installed before still start.
//  7. Expiry never stops a router. A signature made after its generation's
//     last day does not count for an update, but the keys of an expired
//     generation still introduce the next one, with a warning. The router's
//     clock is never used.
//
// See release/README.md, "Keys over the years".
// SPDX-License-Identifier: AGPL-3.0-or-later
package keys

import (
	"bytes"
	"cmp"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Where a router keeps them.
const (
	ImageDir  = "/usr/share/thermopylae/keys" // generation.json (the anchor), chain.json
	StateFile = "/var/lib/thermopylae/keys/trust.json"
	// systemd-sysupdate reads this keyring instead of the image's, if it exists.
	SysupdateKeyring = "/etc/systemd/import-pubring.pgp"
	// systemd also takes package certificates from here, besides /usr/lib/verity.d.
	VerityDir = "/etc/verity.d"
)

// KeySet is one generation: a primary and a backup key for updates (OpenPGP)
// and for packages (X.509), valid until the same day.
type KeySet struct {
	Generation int          `json:"generation"`
	ValidUntil string       `json:"valid_until"` // 2036-12-31: signatures made after that day do not count
	Updates    []UpdateKey  `json:"updates"`
	Packages   []PackageKey `json:"packages"`
}

type UpdateKey struct {
	Role        string `json:"role"`        // primary or backup
	Fingerprint string `json:"fingerprint"` // 40 hex digits, upper case, as gpg shows it
	Key         string `json:"key"`         // the public key as gpg --export writes it, in base64
}

type PackageKey struct {
	Role        string `json:"role"`
	SHA256      string `json:"sha256"`      // of the certificate (DER), lower case
	Certificate string `json:"certificate"` // PEM
}

// Signed is a statement and its detached OpenPGP signatures, each in base64.
type Signed struct {
	Statement  string   `json:"statement"`
	Signatures []string `json:"signatures"`
}

// Chain is what chain.json holds, on the update server and in the image.
type Chain struct {
	Statements []Signed `json:"statements"`
}

// Statement is one of two kinds.
type Statement struct {
	Type string `json:"type"` // always "thermopylae-keys", so nothing else signed with the key can pass for one
	Kind string `json:"kind"` // "rotate" or "revoke"
	// rotate: the next generation, signed with a key of the one before.
	Next *KeySet `json:"next,omitempty"`
	// revoke: a key of Generation, signed with a key of the same generation.
	Generation int    `json:"generation,omitempty"`
	Key        string `json:"key,omitempty"`   // fingerprint, or SHA-256 of a package certificate
	Since      string `json:"since,omitempty"` // RFC 3339: its signatures from then on do not count
	Reason     string `json:"reason,omitempty"`
}

// Generation is a KeySet the router trusts, and how it came to.
type Generation struct {
	KeySet
	// The keys of the generation before that signed it, none for an image's anchor.
	SignedBy []string   `json:"signed_by,omitempty"`
	SignedAt *time.Time `json:"signed_at,omitempty"` // the earliest of their signatures, as they say
	Retired  *time.Time `json:"retired,omitempty"`   // when the next generation was signed, for messages
}

type Revocation struct {
	Generation int       `json:"generation"`
	Key        string    `json:"key"`
	Since      time.Time `json:"since"` // shown to the owner; it does not limit the revocation
	Reason     string    `json:"reason"`
	By         []string  `json:"by"` // the update keys of Generation that signed it
}

// Trust is what a router trusts: generations in order, from its anchor on, and
// the keys revoked in them. Apply judges both again each time.
type Trust struct {
	Generations []Generation `json:"generations"`
	Revoked     []Revocation `json:"revoked,omitempty"`
	Warnings    []string     `json:"warnings,omitempty"`
}

// ---- checking a key set

// Fingerprint is the OpenPGP v4 fingerprint of the first packet in a public
// key, as gpg --export writes it.
func Fingerprint(key []byte) (string, error) {
	if len(key) < 2 || key[0]&0x80 == 0 {
		return "", errors.New("not an OpenPGP key")
	}
	var tag, n, off int
	if key[0]&0x40 != 0 { // new format
		tag = int(key[0] & 0x3f)
		switch l := key[1]; {
		case l < 192:
			n, off = int(l), 2
		case l < 224 && len(key) > 2:
			n, off = (int(l)-192)<<8+int(key[2])+192, 3
		case l == 255 && len(key) > 5:
			n, off = int(key[2])<<24|int(key[3])<<16|int(key[4])<<8|int(key[5]), 6
		default:
			return "", errors.New("an OpenPGP packet of unknown length")
		}
	} else {
		tag = int(key[0]>>2) & 0x0f
		switch key[0] & 3 {
		case 0:
			n, off = int(key[1]), 2
		case 1:
			if len(key) < 3 {
				return "", errors.New("a short OpenPGP packet")
			}
			n, off = int(key[1])<<8|int(key[2]), 3
		default:
			return "", errors.New("an OpenPGP packet of unknown length")
		}
	}
	if tag != 6 || n < 1 || off+n > len(key) || key[off] != 4 || n > 0xffff {
		return "", errors.New("not an OpenPGP v4 public key")
	}
	h := sha1.New()
	h.Write([]byte{0x99, byte(n >> 8), byte(n)})
	h.Write(key[off : off+n])
	return strings.ToUpper(hex.EncodeToString(h.Sum(nil))), nil
}

func (s *KeySet) until() (time.Time, error) {
	d, err := time.Parse(time.DateOnly, s.ValidUntil)
	return d.AddDate(0, 0, 1), err // to the end of that day, in UTC
}

// check refuses a key set that is incomplete, or whose fingerprints are not
// those of its keys.
func (s *KeySet) check() error {
	if s.Generation < 1 {
		return errors.New("keys without a generation")
	}
	if _, err := s.until(); err != nil {
		return fmt.Errorf("generation %d has no valid end date", s.Generation)
	}
	if len(s.Updates) == 0 {
		return fmt.Errorf("generation %d has no keys for updates", s.Generation)
	}
	for _, k := range s.Updates {
		b, err := base64.StdEncoding.DecodeString(k.Key)
		if err != nil {
			return err
		}
		if f, err := Fingerprint(b); err != nil || f != k.Fingerprint {
			return fmt.Errorf("generation %d: the key %s does not have that fingerprint", s.Generation, short(k.Fingerprint))
		}
	}
	for _, k := range s.Packages {
		b, _ := pem.Decode([]byte(k.Certificate))
		if b == nil {
			return fmt.Errorf("generation %d: a package certificate is damaged", s.Generation)
		}
		if _, err := x509.ParseCertificate(b.Bytes); err != nil {
			return err
		}
		if sum := sha256.Sum256(b.Bytes); hex.EncodeToString(sum[:]) != k.SHA256 {
			return fmt.Errorf("generation %d: a package certificate does not have that SHA-256", s.Generation)
		}
	}
	return nil
}

func (s *KeySet) keyring() []byte {
	var b []byte
	for _, k := range s.Updates {
		d, _ := base64.StdEncoding.DecodeString(k.Key)
		b = append(b, d...)
	}
	return b
}

func short(fpr string) string {
	if len(fpr) > 16 {
		return fpr[len(fpr)-16:]
	}
	return fpr
}

func day(t time.Time) string { return t.UTC().Format(time.DateOnly) }

// ---- OpenPGP signatures, checked by gpgv

// Signature is a valid signature: whose, and when it was made.
type Signature struct {
	Fingerprint string
	Made        time.Time
}

// ErrChanged: the signature is by a known key, but not of this data.
var ErrChanged = errors.New("changed after it was signed")

// VerifyFunc checks a detached signature against a keyring. Tests may replace it.
var VerifyFunc = gpgv

func gpgv(keyring, data, sig []byte) (Signature, error) {
	t, err := os.MkdirTemp("", "keys")
	if err != nil {
		return Signature{}, err
	}
	defer os.RemoveAll(t)
	files := map[string][]byte{"ring.pgp": keyring, "data": data, "data.sig": sig}
	for f, b := range files {
		if err := os.WriteFile(filepath.Join(t, f), b, 0o600); err != nil {
			return Signature{}, err
		}
	}
	// The router's clock does not matter: a signature is judged by its own date.
	out, err := exec.Command("gpgv", "--homedir", t, "--status-fd", "1", "--ignore-time-conflict", "--keyring", filepath.Join(t, "ring.pgp"),
		filepath.Join(t, "data.sig"), filepath.Join(t, "data")).Output()
	// [GNUPG:] VALIDSIG <fpr> <date> <timestamp> ... <primary key fpr>
	for _, l := range strings.Split(string(out), "\n") {
		f := strings.Fields(l)
		if len(f) >= 2 && f[0] == "[GNUPG:]" && f[1] == "BADSIG" {
			return Signature{}, ErrChanged
		}
		if len(f) >= 5 && f[0] == "[GNUPG:]" && f[1] == "VALIDSIG" && err == nil {
			ts, e := strconv.ParseInt(f[4], 10, 64)
			if e != nil {
				break
			}
			return Signature{Fingerprint: strings.ToUpper(f[len(f)-1]), Made: time.Unix(ts, 0).UTC()}, nil
		}
	}
	return Signature{}, errors.New("not signed with any of these keys")
}

// ---- the trust a router has

// Anchor starts trust from an image's own generation.
func Anchor(s KeySet) (*Trust, error) {
	if err := s.check(); err != nil {
		return nil, err
	}
	return &Trust{Generations: []Generation{{KeySet: s}}}, nil
}

// Merge continues what a router trusted before (stored) from the image's
// anchor: it keeps the generations it walked to, and the revocations, which
// Apply judges again. The image wins if the two disagree.
func (t *Trust) Merge(stored *Trust) {
	if stored == nil {
		return
	}
	t.Revoked = append(t.Revoked, stored.Revoked...)
	a := t.Generations[0]
	i := slices.IndexFunc(stored.Generations, func(g Generation) bool { return g.Generation == a.Generation })
	if i < 0 || !sameKeys(stored.Generations[i].KeySet, a.KeySet) {
		return
	}
	t.Generations = append([]Generation{a}, stored.Generations[i+1:]...)
	if i+1 < len(stored.Generations) {
		t.Generations[0].Retired = stored.Generations[i].Retired
	}
}

func sameKeys(a, b KeySet) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

// revoked is the revocation of key, if it is revoked. The date does not matter.
func (t *Trust) revoked(key string) *Revocation {
	for i, r := range t.Revoked {
		if r.Key == key {
			return &t.Revoked[i]
		}
	}
	return nil
}

func (t *Trust) Current() *Generation { return &t.Generations[len(t.Generations)-1] }

type parsed struct {
	Statement
	raw  []byte
	sigs [][]byte
}

// parse reads the statements of all chains. Copies of one statement are one
// statement with the signatures of all copies, so a damaged copy hides nothing.
func parse(chains []Chain) []*parsed {
	var all []*parsed
	byRaw := map[string]*parsed{}
	for _, c := range chains {
		for _, s := range c.Statements {
			raw, err := base64.StdEncoding.DecodeString(s.Statement)
			if err != nil {
				continue
			}
			p := byRaw[string(raw)]
			if p == nil {
				p = &parsed{raw: raw}
				if json.Unmarshal(raw, &p.Statement) != nil || p.Type != "thermopylae-keys" {
					continue
				}
				byRaw[string(raw)] = p
				all = append(all, p)
			}
			for _, sig := range s.Signatures {
				if b, err := base64.StdEncoding.DecodeString(sig); err == nil && !slices.ContainsFunc(p.sigs, func(o []byte) bool { return bytes.Equal(o, b) }) {
					p.sigs = append(p.sigs, b)
				}
			}
		}
	}
	return all
}

// signatures are the valid signatures on p by the update keys of g.
func (g *Generation) signatures(p *parsed) []Signature {
	var out []Signature
	for _, sig := range p.sigs {
		s, err := VerifyFunc(g.keyring(), p.raw, sig)
		if err == nil && g.updateKey(s.Fingerprint) != nil && !slices.ContainsFunc(out, func(o Signature) bool { return o.Fingerprint == s.Fingerprint }) {
			out = append(out, s)
		}
	}
	return out
}

// Apply walks the chain from the anchor as far as it goes, judging every
// generation and revocation again, and says what the owner should know.
// Statements that are damaged, or not signed by a key that may sign them, are
// skipped: nobody but us can move a router to other keys. The rules are at the
// top of this file.
func (t *Trust) Apply(chains ...Chain) {
	t.Warnings = nil
	all := parse(chains)
	claims := t.Revoked // as judged before: Apply judges them again
	before := t.Generations
	out := []Generation{before[0]}
	var revoked []Revocation
	forged := false
	for i := 0; ; i++ {
		g := &out[i]
		// 1. Revocations of keys of g, signed by update keys of g.
		var mine []Revocation
		for _, c := range claims {
			if c.Generation == g.Generation && g.holds(c.Key) {
				mine = append(mine, c)
			}
		}
		for _, p := range all {
			since, err := time.Parse(time.RFC3339, p.Since)
			if p.Kind != "revoke" || p.Generation != g.Generation || err != nil || !g.holds(p.Key) {
				continue
			}
			r := Revocation{Generation: g.Generation, Key: p.Key, Since: since.UTC(), Reason: p.Reason}
			for _, s := range g.signatures(p) {
				r.By = append(r.By, s.Fingerprint)
			}
			if len(r.By) > 0 {
				mine = append(mine, r)
			}
		}
		settled := g.settle(mine)
		revoked = append(revoked, settled...)
		live := func(fpr string) bool {
			return !slices.ContainsFunc(settled, func(r Revocation) bool { return r.Key == fpr })
		}
		// 2. The next generation: signed by a key of g that is not revoked.
		type candidate struct {
			Generation
			isNew bool
		}
		var next []candidate
		add := func(c Generation, isNew bool) {
			for j := range next {
				if sameKeys(next[j].KeySet, c.KeySet) {
					for _, s := range c.SignedBy {
						if !slices.Contains(next[j].SignedBy, s) {
							next[j].SignedBy = append(next[j].SignedBy, s)
						}
					}
					if c.SignedAt.Before(*next[j].SignedAt) {
						next[j].SignedAt = c.SignedAt
					}
					next[j].isNew = next[j].isNew && isNew
					return
				}
			}
			next = append(next, candidate{c, isNew})
		}
		if i+1 < len(before) && before[i+1].Generation == g.Generation+1 && before[i+1].SignedAt != nil {
			s := before[i+1]
			s.SignedBy = slices.DeleteFunc(slices.Clone(s.SignedBy), func(f string) bool { return !live(f) })
			if len(s.SignedBy) > 0 {
				add(s, false)
			} else {
				t.warn("The keys of generation %d were introduced with a key that was revoked since, so they are no longer trusted.", s.Generation)
			}
		}
		for _, p := range all {
			if p.Kind != "rotate" || p.Next == nil || p.Next.Generation != g.Generation+1 {
				continue
			}
			c := Generation{KeySet: *p.Next}
			for _, s := range g.signatures(p) {
				if live(s.Fingerprint) {
					c.SignedBy = append(c.SignedBy, s.Fingerprint)
					if c.SignedAt == nil || s.Made.Before(*c.SignedAt) {
						made := s.Made
						c.SignedAt = &made
					}
				}
			}
			if len(c.SignedBy) == 0 || p.Next.check() != nil {
				forged = true
				continue
			}
			add(c, true)
		}
		// A generation this router already trusts stays, if a key that is not
		// revoked introduced it. Otherwise two different ones stop the walk.
		kept := slices.IndexFunc(next, func(c candidate) bool { return !c.isNew })
		switch {
		case len(next) == 0:
		case len(next) > 1 && kept < 0:
			t.warn("The update server offers two different sets of keys for generation %d, both signed by us. Neither is trusted: updates stop until this is cleared up. Please look at thermopylae-os.eu.", g.Generation+1)
			next = nil
		case len(next) > 1:
			t.warn("The update server offers other keys for generation %d than this router trusts. They were ignored. Please look at thermopylae-os.eu.", g.Generation+1)
			next = next[kept : kept+1]
		}
		if len(next) == 0 {
			g.Retired = nil
			break
		}
		n := next[0]
		if until, _ := g.until(); n.isNew && !n.SignedAt.Before(until) {
			t.warn("The keys of generation %d expired on %s, but they still introduced generation %d on %s. That is accepted, so that updates never stop.", g.Generation, g.ValidUntil, n.Generation.Generation, day(*n.SignedAt))
		}
		g.Retired = n.SignedAt
		out = append(out, n.Generation)
	}
	t.Generations, t.Revoked = out, revoked
	if forged {
		t.warn("The update server offered new keys that are not signed with keys this router trusts. They were ignored.")
	}
	cur := t.Current()
	if until, _ := cur.until(); !time.Now().Before(until) {
		t.warn("The newest keys this router knows, generation %d, expired on %s. What was signed before that still installs. Newer keys come with the next look for updates, once the project has made them.", cur.Generation, cur.ValidUntil)
	}
}

func (g *Generation) updateKey(fpr string) *UpdateKey {
	for i := range g.Updates {
		if g.Updates[i].Fingerprint == fpr {
			return &g.Updates[i]
		}
	}
	return nil
}

func (g *Generation) holds(key string) bool {
	return g.updateKey(key) != nil || slices.ContainsFunc(g.Packages, func(k PackageKey) bool { return k.SHA256 == key })
}

// settle decides which keys of g the claims revoke, by the rules at the top of
// this file. The result does not depend on the order of the claims.
func (g *Generation) settle(claims []Revocation) []Revocation {
	var out []Revocation
	isRevoked := func(key string) bool {
		return slices.ContainsFunc(out, func(r Revocation) bool { return r.Key == key })
	}
	backup := func(fpr string) bool { k := g.updateKey(fpr); return k != nil && k.Role == "backup" }
	// revoke key if a claim on it has a signer that may sign it, unless that
	// leaves none of its kind.
	revoke := func(key string, left int, may func(signer string) bool) {
		r := Revocation{Generation: g.Generation, Key: key}
		for _, c := range claims {
			if c.Key != key {
				continue
			}
			counted := false
			for _, s := range c.By {
				if may(s) && !slices.Contains(r.By, s) {
					r.By, counted = append(r.By, s), true
				}
			}
			if counted && (r.Since.IsZero() || c.Since.Before(r.Since)) {
				r.Since, r.Reason = c.Since, c.Reason
			}
		}
		if len(r.By) > 0 && left > 1 {
			out = append(out, r)
		}
	}
	liveUpdates := func() int {
		n := 0
		for _, k := range g.Updates {
			if !isRevoked(k.Fingerprint) {
				n++
			}
		}
		return n
	}
	livePackages := func() int {
		n := 0
		for _, k := range g.Packages {
			if !isRevoked(k.SHA256) {
				n++
			}
		}
		return n
	}
	// Update keys: the primary by itself or by the backup; then the backup by
	// itself only, and only while another key is left.
	for _, k := range g.Updates {
		if k.Role != "backup" {
			revoke(k.Fingerprint, liveUpdates(), func(s string) bool { return s == k.Fingerprint || backup(s) })
		}
	}
	for _, k := range g.Updates {
		if k.Role == "backup" {
			revoke(k.Fingerprint, liveUpdates(), func(s string) bool { return s == k.Fingerprint })
		}
	}
	// Package keys: by an update key that is not revoked; the backup package
	// key only by the backup update key.
	for _, backupKind := range []bool{false, true} {
		for _, k := range g.Packages {
			if (k.Role == "backup") == backupKind {
				revoke(k.SHA256, livePackages(), func(s string) bool {
					return g.updateKey(s) != nil && !isRevoked(s) && (!backupKind || backup(s))
				})
			}
		}
	}
	return out
}

func (t *Trust) warn(format string, a ...any) {
	if w := fmt.Sprintf(format, a...); !slices.Contains(t.Warnings, w) {
		t.Warnings = append(t.Warnings, w)
	}
}

// ---- what counts

// Check tells whether a signature by key (an OpenPGP fingerprint or the
// SHA-256 of a package certificate), made at, counts: the key must be of the
// newest generation, not revoked, and at must be on or before its last day.
// The errors say why not, in words for the owner of the router.
func (t *Trust) Check(key string, at time.Time) error {
	for i := len(t.Generations) - 1; i >= 0; i-- {
		g := &t.Generations[i]
		if !g.holds(key) {
			continue
		}
		if r := t.revoked(key); r != nil {
			return fmt.Errorf("it is signed with key %s, which was revoked on %s (%s). Nothing was installed", short(key), day(r.Since), cmp.Or(r.Reason, "no reason given"))
		}
		if i < len(t.Generations)-1 {
			when := "since"
			if g.Retired != nil {
				when = "on " + day(*g.Retired)
			}
			return fmt.Errorf("it is signed with key %s of generation %d, which newer keys replaced %s. Nothing was installed. The project has to sign it again with the newest keys", short(key), g.Generation, when)
		}
		if until, _ := g.until(); !at.Before(until) {
			return fmt.Errorf("it was signed on %s with key %s, which was valid only until %s. Nothing was installed. The project has to sign it again with newer keys", day(at), short(key), g.ValidUntil)
		}
		return nil
	}
	return fmt.Errorf("it is signed with key %s, which this router does not know. Either newer keys have not reached it yet, or it is not from us. Nothing was installed", short(key))
}

// Keyring is what systemd-sysupdate may check a signature with: the keys of
// the newest generation that are not revoked.
func (t *Trust) Keyring() []byte {
	var b []byte
	for _, k := range t.Current().Updates {
		if t.revoked(k.Fingerprint) == nil {
			d, _ := base64.StdEncoding.DecodeString(k.Key)
			b = append(b, d...)
		}
	}
	return b
}

// PackageKeys are the package certificates of every trusted generation,
// revoked and replaced ones too: Check says whether a signature counts.
func (t *Trust) PackageKeys() []PackageKey {
	var out []PackageKey
	for i := len(t.Generations) - 1; i >= 0; i-- {
		out = append(out, t.Generations[i].Packages...)
	}
	return out
}

// PackageCerts are the package certificates of every trusted generation, by
// file name, without revoked ones: packages installed before a rotation must
// still start. Which packages come at all, the signed list decides.
func (t *Trust) PackageCerts() map[string]string {
	out := map[string]string{}
	for _, g := range t.Generations {
		for _, k := range g.Packages {
			if t.revoked(k.SHA256) == nil {
				out[fmt.Sprintf("thermopylae-%d-%s.crt", g.Generation, k.Role)] = k.Certificate
			}
		}
	}
	return out
}

// VerifyManifest checks a detached OpenPGP signature on data against the keys
// of every trusted generation, and then whether it counts.
func (t *Trust) VerifyManifest(data, sig []byte) error {
	s, err := VerifyFunc(t.allKeys(), data, sig)
	if errors.Is(err, ErrChanged) {
		return errors.New("it was changed after it was signed, or damaged on the way. Nothing was installed")
	}
	if err != nil {
		return errors.New("it is not signed with any key this router knows. Either newer keys have not reached it yet, or it is not from us. Nothing was installed")
	}
	return t.Check(s.Fingerprint, s.Made)
}

// allKeys includes revoked ones, so that Check can say that one was revoked.
func (t *Trust) allKeys() []byte {
	var b []byte
	for _, g := range t.Generations {
		b = append(b, g.keyring()...)
	}
	return b
}

// ---- on the router

func readJSON(file string, v any) error {
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func writeFile(file string, b []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(file), "."+filepath.Base(file))
	if err := os.WriteFile(tmp, b, mode); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// Load is what the router trusts now, as last stored, without walking.
// Anybody may read it: the download runs without rights.
func Load() (*Trust, error) { return load(ImageDir, StateFile) }

// load also applies the image's own chain, so a revocation that came with the
// image counts before the first look for updates.
func load(image, state string) (*Trust, error) {
	t, err := stored(image, state)
	if err != nil {
		return nil, err
	}
	w := t.Warnings
	var ours Chain
	readJSON(filepath.Join(image, "chain.json"), &ours)
	t.Apply(ours)
	t.Warnings = w // as found at the last look for updates
	return t, nil
}

// stored is the image's anchor and what the router stored, not yet judged.
func stored(image, state string) (*Trust, error) {
	var anchor KeySet
	if err := readJSON(filepath.Join(image, "generation.json"), &anchor); err != nil {
		return nil, fmt.Errorf("the image has no keys: %w", err)
	}
	t, err := Anchor(anchor)
	if err != nil {
		return nil, err
	}
	var last Trust
	if readJSON(state, &last) == nil {
		t.Merge(&last)
		t.Warnings = last.Warnings
	}
	return t, nil
}

// Refresh walks the chain of the image and the one downloaded (which may be
// empty), stores what the router trusts now, and hands systemd the keys. Root only.
func Refresh(downloaded []byte) (*Trust, error) {
	return refresh(ImageDir, StateFile, SysupdateKeyring, VerityDir, downloaded)
}

func refresh(image, state, keyring, verity string, downloaded []byte) (*Trust, error) {
	t, err := stored(image, state)
	if err != nil {
		return nil, err
	}
	var ours, theirs Chain
	readJSON(filepath.Join(image, "chain.json"), &ours)
	damaged := len(bytes.TrimSpace(downloaded)) > 0 && json.Unmarshal(downloaded, &theirs) != nil
	t.Apply(ours, theirs)
	if damaged {
		t.warn("The keys on the update server are damaged. They were ignored.")
	}
	b, err := json.MarshalIndent(t, "", " ")
	if err != nil {
		return nil, err
	}
	if err := writeFile(state, b, 0o644); err != nil {
		return nil, err
	}
	if err := writeFile(keyring, t.Keyring(), 0o644); err != nil {
		return nil, err
	}
	certs := t.PackageCerts()
	old, _ := filepath.Glob(filepath.Join(verity, "thermopylae-*.crt"))
	for _, f := range old {
		if _, keep := certs[filepath.Base(f)]; !keep {
			os.Remove(f)
		}
	}
	for name, pem := range certs {
		if err := writeFile(filepath.Join(verity, name), []byte(pem), 0o644); err != nil {
			return nil, err
		}
	}
	return t, nil
}

// Warnings is what the owner should know about the keys, as last found.
func Warnings() []string {
	var t Trust
	readJSON(StateFile, &t)
	return t.Warnings
}
