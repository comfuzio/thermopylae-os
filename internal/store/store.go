// Package store keeps compiled configurations ("generations") on disk. It must
// survive power loss at any point. SPDX-License-Identifier: AGPL-3.0-or-later
package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/compile"
	"github.com/comfuzio/thermopylae-os/internal/config"
)

const keep = 50 // generations kept for rollback

// Store is rooted at /var/lib/thermopylae:
//
//	gen/N/        one compiled generation, never changed once written
//	confirmed     link to the generation that boots
//	pending.json  a commit that nobody has confirmed yet
//	history.jsonl what happened to each commit
type Store struct{ Dir string }

type Pending struct {
	From     int     `json:"from"` // 0 if nothing was confirmed before
	To       int     `json:"to"`
	Armed    float64 `json:"armed"`    // seconds since boot
	Deadline float64 `json:"deadline"` // seconds since boot: immune to clock changes
	BootID   string  `json:"boot_id"`
	Nonce    string  `json:"nonce"`
}

type Event struct {
	Time   time.Time `json:"time"`
	From   int       `json:"from"`
	To     int       `json:"to"`
	Result string    `json:"result"` // confirmed, reverted, failed
	Reason string    `json:"reason,omitempty"`
}

func (s Store) path(p ...string) string { return filepath.Join(append([]string{s.Dir}, p...)...) }

func (s Store) generations() []int {
	entries, _ := os.ReadDir(s.path("gen"))
	var n []int
	for _, e := range entries {
		if i, err := strconv.Atoi(e.Name()); err == nil && i > 0 {
			n = append(n, i)
		}
	}
	slices.Sort(n)
	return n
}

// Generations are the numbers of all that are stored, oldest first.
func (s Store) Generations() []int { return s.generations() }

var writing sync.Mutex

// Write compiles c into a new generation and returns its number.
func (s Store) Write(c *config.Config) (int, error) {
	writing.Lock()
	defer writing.Unlock()
	if err := os.MkdirAll(s.path("gen"), 0o700); err != nil {
		return 0, err
	}
	n := 1
	if g := s.generations(); len(g) > 0 {
		n = g[len(g)-1] + 1
	}
	tmp := s.path("gen", fmt.Sprintf(".new-%d", n))
	if err := os.RemoveAll(tmp); err != nil {
		return 0, err
	}
	if err := os.Mkdir(tmp, 0o700); err != nil {
		return 0, err
	}
	files, sums := compile.Files(c), map[string]string{}
	for name, data := range files {
		sum := sha256.Sum256(data)
		sums[name] = hex.EncodeToString(sum[:])
	}
	files["manifest.json"], _ = json.MarshalIndent(sums, "", "  ")
	for name, data := range files {
		if err := writeSync(filepath.Join(tmp, name), data); err != nil {
			return 0, err
		}
	}
	if err := errors.Join(syncDir(tmp), os.Rename(tmp, s.path("gen", strconv.Itoa(n))), syncDir(s.path("gen"))); err != nil {
		return 0, err
	}
	return n, nil
}

// Load reads a generation and refuses one that was damaged. What the services get
// is compiled anew: after an update of the system, the stored files are those of
// the version before, which may name things differently than this one does.
func (s Store) Load(n int) (*config.Config, map[string][]byte, error) {
	dir := s.path("gen", strconv.Itoa(n))
	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return nil, nil, err
	}
	var sums map[string]string
	if err := json.Unmarshal(raw, &sums); err != nil {
		return nil, nil, fmt.Errorf("generation %d: %w", n, err)
	}
	files := map[string][]byte{}
	for name, want := range sums {
		data, err := os.ReadFile(filepath.Join(dir, filepath.Base(name)))
		if err != nil {
			return nil, nil, err
		}
		if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != want {
			return nil, nil, fmt.Errorf("generation %d: %s is damaged", n, name)
		}
		files[name] = data
	}
	c, err := config.ParseStored(files["config.json"])
	if err != nil {
		return c, files, err
	}
	for name, data := range compile.Files(c) {
		if name != "config.json" {
			files[name] = data
		}
	}
	return c, files, nil
}

// Confirmed returns the generation that boots, or 0 on a new router.
func (s Store) Confirmed() int {
	t, err := os.Readlink(s.path("confirmed"))
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(filepath.Base(t))
	return n
}

func (s Store) SetConfirmed(n int) error {
	tmp := s.path(".confirmed")
	if err := os.Remove(tmp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return errors.Join(os.Symlink(filepath.Join("gen", strconv.Itoa(n)), tmp), os.Rename(tmp, s.path("confirmed")), syncDir(s.Dir))
}

// Older returns generations that were confirmed before n, newest first.
func (s Store) Older(n int) []int {
	var out []int
	ev := s.History()
	for _, e := range slices.Backward(ev) {
		if e.Result == "confirmed" && e.To != n && !slices.Contains(out, e.To) {
			out = append(out, e.To)
		}
	}
	return out
}

func (s Store) Pending() (*Pending, error) {
	b, err := os.ReadFile(s.path("pending.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p := new(Pending)
	return p, json.Unmarshal(b, p)
}

func (s Store) SetPending(p *Pending) error {
	b, _ := json.Marshal(p)
	tmp := s.path(".pending")
	return errors.Join(writeSync(tmp, b), os.Rename(tmp, s.path("pending.json")), syncDir(s.Dir))
}

func (s Store) ClearPending() error {
	if err := os.Remove(s.path("pending.json")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return syncDir(s.Dir)
}

func (s Store) Log(e Event) error {
	e.Time = time.Now().UTC()
	b, _ := json.Marshal(e)
	f, err := os.OpenFile(s.path("history.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	return errors.Join(err, f.Sync(), f.Close())
}

func (s Store) History() []Event {
	b, _ := os.ReadFile(s.path("history.jsonl"))
	var out []Event
	for line := range strings.Lines(string(b)) {
		var e Event
		if json.Unmarshal([]byte(line), &e) == nil { // a line cut short by power loss is skipped
			out = append(out, e)
		}
	}
	return out
}

// Prune removes old generations, but never one that is confirmed or pending.
func (s Store) Prune() {
	g := s.generations()
	p, err := s.Pending()
	if err != nil || len(g) <= keep {
		return
	}
	for _, n := range g[:len(g)-keep] {
		if n != s.Confirmed() && (p == nil || (n != p.From && n != p.To)) {
			os.RemoveAll(s.path("gen", strconv.Itoa(n)))
		}
	}
}

func writeSync(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Sync(), f.Close())
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}
