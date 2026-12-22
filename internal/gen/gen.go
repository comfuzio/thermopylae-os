// Package gen reads and writes generations: self-contained directories that a
// committed revision compiles into (architecture, section 7.2).
//
//	<root>/gen/<rev>/manifest.json   SHA-256 of every other file
//	<root>/gen/<rev>/ruleset.nft ...
//	<root>/confirmed -> gen/<rev>
//
// A generation is only trusted if its manifest lists exactly the files present
// and every hash matches.
package gen

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	ManifestName = "manifest.json"
	confirmed    = "confirmed"
)

// ErrNoConfirmed means no generation has been confirmed yet (factory state).
var ErrNoConfirmed = errors.New("no confirmed generation")

type Manifest struct {
	Revision int64             `json:"revision"`
	Files    map[string]string `json:"files"` // slash-separated relative path -> hex SHA-256
}

// Dir is where generation rev lives under root.
func Dir(root string, rev int64) string {
	return filepath.Join(root, "gen", strconv.FormatInt(rev, 10))
}

// Write creates generation rev from files and flushes it to disk. It fails if
// the generation already exists: generations are immutable.
func Write(root string, rev int64, files map[string][]byte) error {
	if rev <= 0 {
		return fmt.Errorf("bad revision %d", rev)
	}
	final := Dir(root, rev)
	if _, err := os.Lstat(final); err == nil {
		return fmt.Errorf("generation %d already exists", rev)
	}
	if err := os.MkdirAll(filepath.Dir(final), 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(final), ".tmp-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	m := Manifest{Revision: rev, Files: map[string]string{}}
	for name, data := range files {
		if err := checkName(name); err != nil || name == ManifestName {
			return fmt.Errorf("bad file name %q", name)
		}
		p := filepath.Join(tmp, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := writeSync(p, data, 0o644); err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		m.Files[name] = hex.EncodeToString(sum[:])
	}
	mj, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := writeSync(filepath.Join(tmp, ManifestName), append(mj, '\n'), 0o644); err != nil {
		return err
	}
	if err := syncTree(tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, final); err != nil {
		return err
	}
	return syncDir(filepath.Dir(final))
}

// Verify checks that dir holds exactly the files its manifest lists, with
// matching hashes, and that the manifest names revision rev.
func Verify(dir string, rev int64) error {
	raw, err := os.ReadFile(filepath.Join(dir, ManifestName))
	if err != nil {
		return err
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return fmt.Errorf("%s: %w", ManifestName, err)
	}
	if m.Revision != rev {
		return fmt.Errorf("manifest is for revision %d, not %d", m.Revision, rev)
	}
	seen := map[string]bool{}
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s: not a regular file", p)
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		if rel == ManifestName {
			return nil
		}
		want, ok := m.Files[rel]
		if !ok {
			return fmt.Errorf("%s: not in manifest", rel)
		}
		got, err := hashFile(p)
		if err != nil {
			return err
		}
		if got != want {
			return fmt.Errorf("%s: hash mismatch", rel)
		}
		seen[rel] = true
		return nil
	})
	if err != nil {
		return err
	}
	var missing []string
	for name := range m.Files {
		if err := checkName(name); err != nil {
			return err
		}
		if !seen[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return fmt.Errorf("missing files: %s", strings.Join(missing, ", "))
	}
	return nil
}

// Confirmed returns the revision the confirmed link points at.
func Confirmed(root string) (int64, error) {
	target, err := os.Readlink(filepath.Join(root, confirmed))
	if errors.Is(err, fs.ErrNotExist) {
		return 0, ErrNoConfirmed
	}
	if err != nil {
		return 0, err
	}
	dir, base := filepath.Split(filepath.ToSlash(target))
	rev, err := strconv.ParseInt(base, 10, 64)
	if dir != "gen/" || err != nil || rev <= 0 {
		return 0, fmt.Errorf("confirmed link has unexpected target %q", target)
	}
	return rev, nil
}

// SetConfirmed atomically points the confirmed link at generation rev.
func SetConfirmed(root string, rev int64) error {
	link := filepath.Join(root, confirmed)
	tmp := link + ".tmp"
	_ = os.Remove(tmp)
	if err := os.Symlink("gen/"+strconv.FormatInt(rev, 10), tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, link); err != nil {
		return err
	}
	return syncDir(root)
}

func checkName(name string) error {
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") {
		return fmt.Errorf("bad file name %q", name)
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || part == "." || part == ".." {
			return fmt.Errorf("bad file name %q", name)
		}
	}
	return nil
}

func hashFile(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// WriteFileSync writes a file through a temporary name, flushes it and the
// directory, so a crash leaves either the old or the new content.
func WriteFileSync(p string, data []byte, mode os.FileMode) error {
	tmp := p + ".tmp"
	if err := writeSync(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		return err
	}
	return syncDir(filepath.Dir(p))
}

// RemoveSync deletes a file and flushes its directory. A missing file is fine.
func RemoveSync(p string) error {
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return syncDir(filepath.Dir(p))
}

func writeSync(p string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func syncDir(p string) error {
	d, err := os.Open(p)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func syncTree(root string) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		return syncDir(p)
	})
}
