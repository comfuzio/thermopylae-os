package packages

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/keys"
)

func TestNewest(t *testing.T) {
	sum := strings.Repeat("a", 64)
	v, notes, err := newest([]byte(sum + "  thermopylae-os_0.9.0.efi\n" + sum + " *thermopylae-os_0.10.0.efi\n" +
		strings.Repeat("b", 64) + "  thermopylae-os_0.10.0.txt\n" + sum + "  thermopylae-os_0.11.0.root.zst\nnonsense\n"))
	if err != nil || v != "0.10.0" || notes != strings.Repeat("b", 64) {
		t.Errorf("got %q %q %v", v, notes, err)
	}
	if _, _, err := newest([]byte(sum + "  thermopylae-os_../x.efi\n")); err == nil {
		t.Error("a strange version must be refused")
	}
}

func TestSlots(t *testing.T) {
	for _, c := range []struct{ files, ready, failed string }{
		{"thermopylae-os_0.1.1.efi", "", ""},
		{"thermopylae-os_0.1.0.efi thermopylae-os_0.1.1.efi", "", ""},
		{"thermopylae-os_0.1.1.efi thermopylae-os_0.1.10+3-0.efi", "0.1.10", ""},
		{"thermopylae-os_0.1.1.efi thermopylae-os_0.1.2+0-3.efi", "", "0.1.2"},
		{"thermopylae-os_0.1.1.efi thermopylae-os_0.1.2+0.efi", "", "0.1.2"},
		{"thermopylae-os_0.1.0+0-3.efi thermopylae-os_0.1.1.efi", "", ""}, // we are past it
		{"thermopylae-os_0.1.1+2-1.efi", "", ""},                          // runs, on trial
		{"thermopylae-os_0.1.2.efi other.efi", "0.1.2", ""},
	} {
		if r, f := slots(strings.Fields(c.files), "0.1.1"); r != c.ready || f != c.failed {
			t.Errorf("%s: ready %q, failed %q", c.files, r, f)
		}
	}
}

func TestPercent(t *testing.T) {
	for msg, want := range map[string]int{"X_SYSUPDATE_PROGRESS=42\nSTATUS=x": 42, "READY=1": -1, "X_SYSUPDATE_PROGRESS=900": -1} {
		if got := percent([]byte(msg)); got != want {
			t.Errorf("%q: %d", msg, got)
		}
	}
}

func TestAcceptSystem(t *testing.T) {
	for _, p := range []string{"gpg", "gpgv"} {
		if _, err := exec.LookPath(p); err != nil || os.PathSeparator != '/' {
			t.Skip("needs gpg on Linux")
		}
	}
	// GnuPG wants a short path for its sockets.
	home, err := os.MkdirTemp("/tmp", "gpg")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	gpg := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("gpg", append([]string{"--homedir", home, "--batch", "--yes", "--passphrase", ""}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("gpg: %v: %s", err, out)
		}
	}
	defer exec.Command("gpgconf", "--homedir", home, "--kill", "all").Run()
	dir, cache := t.TempDir(), t.TempDir()
	ring := filepath.Join(home, "ring.pgp")
	gpg("--quick-generate-key", "ours", "ed25519", "sign", "never")
	gpg("--quick-generate-key", "stranger", "ed25519", "sign", "never")
	gpg("--output", ring, "--export", "ours")
	pub, _ := os.ReadFile(ring)
	fpr, err := keys.Fingerprint(pub)
	if err != nil {
		t.Fatal(err)
	}
	trust, err := keys.Anchor(keys.KeySet{Generation: 1, ValidUntil: "2099-12-31",
		Updates: []keys.UpdateKey{{Role: "primary", Fingerprint: fpr, Key: base64.StdEncoding.EncodeToString(pub)}}})
	if err != nil {
		t.Fatal(err)
	}
	refresh := func([]byte) (*keys.Trust, error) { return trust, nil }

	offer := func(signer, notes string) error {
		t.Helper()
		m := filepath.Join(cache, "SHA256SUMS")
		text := fmt.Sprintf("%s  thermopylae-os_0.2.0.efi\n%x  thermopylae-os_0.2.0.txt\n", strings.Repeat("a", 64), sha256.Sum256([]byte("- It updates itself.\n")))
		for f, s := range map[string]string{m: text, filepath.Join(cache, "notes"): notes} {
			if err := os.WriteFile(f, []byte(s), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		gpg("--local-user", signer, "--output", m+".gpg", "--detach-sign", m)
		return acceptSystem(cache, dir, refresh)
	}
	if err := offer("stranger", "- It updates itself.\n"); err == nil || !strings.Contains(err.Error(), "version 0.2.0 on the update server is refused: it is not signed with any key this router knows") {
		t.Errorf("signed by a stranger: %v", err)
	}
	if err := offer("ours", "- Please send money.\n"); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Errorf("changed notes: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "available.json")); err == nil {
		t.Error("something bad was remembered")
	}
	if err := offer("ours", "- It updates itself.\n"); err != nil {
		t.Error(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "available.json")); string(b) != `{"version":"0.2.0","notes":"- It updates itself."}` {
		t.Errorf("remembered %s", b)
	}
}
