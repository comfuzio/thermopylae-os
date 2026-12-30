package packages

import (
	"bytes"
	"crypto/sha256"
	"debug/pe"
	"encoding/base64"
	"encoding/binary"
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

// program is an EFI program of 0x600 bytes: a section, and a signature behind it.
func program() []byte {
	var b bytes.Buffer
	b.Write(append([]byte("MZ"), make([]byte, 0x3a)...))
	le := func(v any) { _ = binary.Write(&b, binary.LittleEndian, v) }
	le(uint32(0x40))
	b.WriteString("PE\x00\x00")
	h := pe.OptionalHeader64{Magic: 0x20b, NumberOfRvaAndSizes: 16}
	h.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_SECURITY] = pe.DataDirectory{VirtualAddress: 0x400, Size: 0x200}
	le(pe.FileHeader{Machine: pe.IMAGE_FILE_MACHINE_AMD64, NumberOfSections: 1, SizeOfOptionalHeader: uint16(binary.Size(h))})
	le(h)
	le(pe.SectionHeader32{Name: [8]uint8{'.', 'l', 'i', 'n', 'u', 'x'}, SizeOfRawData: 0x200, PointerToRawData: 0x200})
	return append(b.Bytes(), make([]byte, 0x600-b.Len())...)
}

func TestDropCut(t *testing.T) {
	d, p := t.TempDir(), program()
	stays := map[string][]byte{
		"thermopylae-os_0.1.3+3-0.efi": p, "thermopylae-os_0.1.4.efi": p, "other.efi": nil,
		"thermopylae-os_0.1.1+2-1.efi": nil, "thermopylae-os_0.1.0.efi": nil, // never the one that runs, or the way back
	}
	goes := map[string][]byte{
		"thermopylae-os_0.1.2+3-0.efi": nil, "thermopylae-os_0.1.5+3-0.efi": p[:0x5ff], "thermopylae-os_0.1.6+3-0.efi": p[:0x300],
		"thermopylae-os_0.1.7+3-0.efi": p[:0x50], "thermopylae-os_0.1.8+3-0.efi": make([]byte, 0x600),
	}
	for _, m := range []map[string][]byte{stays, goes} {
		for n, b := range m {
			if err := os.WriteFile(filepath.Join(d, n), b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	dropCut(d, "0.1.1")
	es, _ := os.ReadDir(d)
	for _, e := range es {
		if _, ok := stays[e.Name()]; !ok {
			t.Errorf("%s is still there", e.Name())
		}
	}
	if len(es) != len(stays) {
		t.Errorf("%d files instead of %d", len(es), len(stays))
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
