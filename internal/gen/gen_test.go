package gen

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteVerify(t *testing.T) {
	root := t.TempDir()
	files := map[string][]byte{"ruleset.nft": []byte("table inet t {}\n"), "services/kea.json": []byte("{}")}
	if err := Write(root, 7, files); err != nil {
		t.Fatal(err)
	}
	if err := Verify(Dir(root, 7), 7); err != nil {
		t.Fatalf("fresh generation: %v", err)
	}
	if err := Verify(Dir(root, 7), 8); err == nil {
		t.Fatal("wrong revision accepted")
	}
	if err := Write(root, 7, files); err == nil {
		t.Fatal("overwrote an existing generation")
	}
}

func TestVerifyRejectsTampering(t *testing.T) {
	cases := map[string]func(dir string){
		"changed file": func(dir string) { os.WriteFile(filepath.Join(dir, "ruleset.nft"), []byte("x"), 0o644) },
		"extra file":   func(dir string) { os.WriteFile(filepath.Join(dir, "evil.sh"), []byte("x"), 0o644) },
		"missing file": func(dir string) { os.Remove(filepath.Join(dir, "ruleset.nft")) },
		"symlink": func(dir string) {
			os.Remove(filepath.Join(dir, "ruleset.nft"))
			os.Symlink("/etc/passwd", filepath.Join(dir, "ruleset.nft"))
		},
		"path traversal in manifest": func(dir string) {
			os.WriteFile(filepath.Join(dir, ManifestName),
				[]byte(`{"revision":1,"files":{"../x":"00"}}`), 0o644)
		},
	}
	for name, damage := range cases {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			if err := Write(root, 1, map[string][]byte{"ruleset.nft": []byte("ok")}); err != nil {
				t.Fatal(err)
			}
			damage(Dir(root, 1))
			if err := Verify(Dir(root, 1), 1); err == nil {
				t.Fatal("damaged generation passed")
			}
		})
	}
}

func TestWriteRejectsBadNames(t *testing.T) {
	for _, name := range []string{"../x", "/abs", "a//b", "a/./b", ManifestName, ""} {
		if err := Write(t.TempDir(), 1, map[string][]byte{name: nil}); err == nil {
			t.Errorf("accepted file name %q", name)
		}
	}
}

func TestConfirmedLink(t *testing.T) {
	root := t.TempDir()
	if _, err := Confirmed(root); !errors.Is(err, ErrNoConfirmed) {
		t.Fatalf("empty root: %v", err)
	}
	for _, rev := range []int64{3, 4} {
		if err := SetConfirmed(root, rev); err != nil {
			t.Fatal(err)
		}
		if got, err := Confirmed(root); err != nil || got != rev {
			t.Fatalf("Confirmed = %d, %v; want %d", got, err, rev)
		}
	}
	os.Remove(filepath.Join(root, "confirmed"))
	os.Symlink("/etc", filepath.Join(root, "confirmed"))
	if _, err := Confirmed(root); err == nil || !strings.Contains(err.Error(), "unexpected") {
		t.Fatalf("foreign link target accepted: %v", err)
	}
}
