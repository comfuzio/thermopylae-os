package suricata

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Import is where "thermo suricata-rules FILE" leaves an archive for the next
// update, instead of a download: for routers without the internet.
const Import = StateDir + "/import.tar.gz"

// Current is the set of rules in use, or nil.
func Current(state string) (*RuleSet, string) {
	dir := filepath.Join(state, "rules", "current")
	s := new(RuleSet)
	if !Read(filepath.Join(dir, "set.json"), s) {
		return nil, ""
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, ""
	}
	return s, real
}

// RunRules gets the latest rules, checks that Suricata can read them, and only
// then puts them in place of the last good ones. thermo-netd then restarts
// Suricata. Run by systemd, daily and when asked, as Suricata's own user.
// Problems end up in update.json and not in the exit code: a failed update is
// no failure of the router, which goes on with the rules it has.
func RunRules() error {
	state := os.Getenv("STATE_DIRECTORY")
	if state == "" {
		return fmt.Errorf("only systemd runs this")
	}
	u := Update{}
	Read(filepath.Join(state, "update.json"), &u)
	u.Current, _ = Current(state)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Minute)
	defer cancel()
	err := update(ctx, state, &u)
	// Not in whole seconds: "thermo suricata-rules" tells by it that this one ran.
	u.Checked, u.Problem = time.Now().UTC(), ""
	if err != nil {
		u.Problem = err.Error()
		log.Print(err)
	}
	return write(filepath.Join(state, "update.json"), u)
}

func update(ctx context.Context, state string, u *Update) error {
	rules := filepath.Join(state, "rules")
	if err := os.MkdirAll(rules, 0o750); err != nil {
		return err
	}
	left, _ := filepath.Glob(filepath.Join(rules, "new-*"))
	for _, d := range left {
		os.RemoveAll(d)
	}
	version, archive := "file", []byte(nil)
	if b, err := os.ReadFile(filepath.Join(state, filepath.Base(Import))); err == nil {
		os.Remove(filepath.Join(state, filepath.Base(Import)))
		archive = b
	} else {
		var err error
		if version, archive, err = download(ctx, u.Current); err != nil {
			return err
		}
		if archive == nil {
			return nil // nothing new
		}
	}
	dir, err := os.MkdirTemp(rules, "new-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir) // after the rename, nothing is there any more
	if _, err := Unpack(bytes.NewReader(archive), dir); err != nil {
		return err
	}
	loaded, failed, err := Test(ctx, dir)
	if err != nil {
		return err
	}
	if err := good(loaded, failed, u.Current); err != nil {
		return err
	}
	set := RuleSet{Version: version, Date: time.Now().UTC().Truncate(time.Second), Rules: loaded, Failed: failed, Kinds: true}
	if err := write(filepath.Join(dir, "set.json"), set); err != nil {
		return err
	}
	name := fmt.Sprintf("%s-%d", version, time.Now().Unix())
	if err := os.Rename(dir, filepath.Join(rules, name)); err != nil {
		return err
	}
	os.Remove(filepath.Join(rules, "current.new"))
	if err := os.Symlink(name, filepath.Join(rules, "current.new")); err != nil {
		return err
	}
	if err := os.Rename(filepath.Join(rules, "current.new"), filepath.Join(rules, "current")); err != nil {
		return err
	}
	u.Current = &set
	log.Printf("new rules in use: %s, %d rules, %d could not be read", version, loaded, failed)
	// Only the set in use and the one before stay.
	sets, _ := os.ReadDir(rules)
	var old []os.DirEntry
	for _, e := range sets {
		if e.IsDir() && e.Name() != name && !strings.HasPrefix(e.Name(), "new-") {
			old = append(old, e)
		}
	}
	slices.SortFunc(old, func(a, b os.DirEntry) int {
		x, _ := a.Info()
		y, _ := b.Info()
		return y.ModTime().Compare(x.ModTime())
	})
	for _, e := range old[min(len(old), 1):] {
		os.RemoveAll(filepath.Join(rules, e.Name()))
	}
	return nil
}

// errNoRules is what Run says while there are none.
var errNoRules = errors.New("waiting for the rules")
