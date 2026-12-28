package netd

// New disks: one that never held anything is made ready by itself. For every
// other one, the web interface asks what to do. SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
	"github.com/comfuzio/thermopylae-os/internal/store"
)

// diskSeen is what the router remembers of a disk.
type diskSeen struct {
	Asked bool `json:"asked,omitempty"` // it is up to the user what happens to it
	Done  bool `json:"done,omitempty"`  // it was used, or is to be left alone: never ask again
	// Data: it looks empty, but something is written on it.
	Data bool `json:"data,omitempty"`
}

type adoption struct {
	seen map[string]*diskSeen // nil: not read yet
	last string               // the disks at the last look
	busy bool                 // something is left to do for them
}

func diskKey(x *DiskInfo) string { return fmt.Sprintf("%s|%s|%d", x.Model, x.Serial, x.Size) }

func (d *Daemon) seenFile() string { return filepath.Join(d.Store.Dir, "disks-seen.json") }

// seenDisk returns what is known of a disk. The caller holds the lock.
func (d *Daemon) seenDisk(x *DiskInfo) *diskSeen {
	a := &d.adopting
	if a.seen == nil {
		a.seen = map[string]*diskSeen{}
		if b, err := os.ReadFile(d.seenFile()); err == nil {
			if err := json.Unmarshal(b, &a.seen); err != nil {
				log.Printf("%s: %v", d.seenFile(), err)
			}
		}
	}
	k := diskKey(x)
	if a.seen[k] == nil {
		a.seen[k] = &diskSeen{}
	}
	return a.seen[k]
}

func (d *Daemon) keepSeen() error {
	b, _ := json.Marshal(d.adopting.seen)
	return keep(d.seenFile(), b)
}

// LeaveDisk stops asking about a disk. Nothing on it is touched.
func (d *Daemon) LeaveDisk(w DiskWish) error {
	all, err := d.Disks()
	if err != nil {
		return err
	}
	x, err := findDisk(all, w)
	if err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.seenDisk(x).Done = true
	return d.keepSeen()
}

// inside tells whether a disk is built in, and not plugged in for a moment or
// on another computer. A virtual machine may not say what it has.
func inside(x *DiskInfo) bool {
	return slices.Contains([]string{"", "sata", "ata", "nvme", "sas", "virtio"}, x.Bus)
}

// WatchNewDisks looks for disks that nobody decided about yet.
func (d *Daemon) WatchNewDisks() {
	names, _ := filepath.Glob("/sys/block/*")
	now := strings.Join(names, " ")
	d.mu.Lock()
	c, mode, a := d.cfg, d.state.Mode, &d.adopting
	now += fmt.Sprint(" ", d.state.Gen) // its disks count as decided
	fresh := now != a.last
	// One look later, so that its partitions are found.
	if a.last = now; fresh {
		a.busy = true
	}
	skip := fresh || !a.busy || c == nil || mode != "normal"
	d.mu.Unlock()
	if skip {
		return
	}
	all, err := d.Disks()
	if err != nil {
		log.Print(err)
		return
	}
	again := false
	for i := range all {
		if err := d.meet(c, &all[i]); err != nil {
			again = true // for example while a change waits for confirmation
		}
	}
	d.mu.Lock()
	a.busy = again
	d.mu.Unlock()
}

// meet decides about one disk. An error means: try again later.
func (d *Daemon) meet(c *config.Config, x *DiskInfo) error {
	if x.System {
		return nil
	}
	d.mu.Lock()
	s := *d.seenDisk(x)
	d.mu.Unlock()
	if s.Done || s.Asked && x.Name == "" {
		return nil
	}
	if x.Name != "" {
		s.Done = true // taken out of the settings later, it is not new
	} else {
		if x.Empty {
			new, err := blank(x.Path)
			if err != nil {
				log.Printf("%s: %v", x.Path, err)
			}
			if s.Data = !new; new && inside(x) {
				if p, err := d.Store.Pending(); err != nil || p != nil {
					return errors.New("a change is waiting")
				}
				if err := d.adopt(c, x); err != nil {
					log.Printf("%s was not taken into use: %v", x.Path, err)
				} else {
					s.Done = true
				}
			}
		}
	}
	if !s.Done {
		s.Asked = true
		d.news.add("warning", "A disk was found: %s, %.0f GB. Decide on the page Game cache, under Disks, what to do with it", x.about(), float64(x.Size)/1e9)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	*d.seenDisk(x) = s
	return d.keepSeen()
}

func (x *DiskInfo) about() string {
	if x.Model != "" {
		return x.Model
	}
	return x.Path
}

// adopt makes a blank disk ready, and adds it to the configuration.
func (d *Daemon) adopt(c *config.Config, x *DiskInfo) error {
	name := "data"
	for i := 2; c.Disk(name) != nil; i++ {
		name = fmt.Sprintf("data%d", i)
	}
	k, err := d.PrepareDisk(DiskWish{Path: x.Path, Serial: x.Serial, Size: x.Size, Name: name, Blank: true})
	if err != nil {
		return err
	}
	d.mu.Lock()
	n, base := *d.cfg, d.state.Gen
	d.mu.Unlock()
	if n.Disk(name) != nil {
		return errors.New("its name is used by now")
	}
	n.Disks = append(slices.Clone(n.Disks), *k)
	gen, err := d.Store.Write(&n)
	if err != nil {
		return err
	}
	// The same way as every change: if it does not work, the old one is back.
	var p store.Pending
	if err := rpc.Call(rpc.Guard, "commit", map[string]any{"gen": gen, "seconds": 60, "base": base}, &p, time.Minute); err != nil {
		return err
	}
	if err := rpc.Call(rpc.Guard, "confirm", p.Nonce, nil, time.Minute); err != nil {
		return err
	}
	d.news.add("info", "A new, empty disk was taken into use as %s: %s, %.0f GB", name, x.about(), float64(x.Size)/1e9)
	return nil
}

const blankPiece = 1 << 20

// blank tells whether a disk looks as it left the factory: only zeros, or only
// ones, at its start, at its end, and in 256 places between. What has no file
// system that we know, but holds something, is not blank.
func blank(path string) (bool, error) {
	// Refused if the disk is mounted, or something else has it.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_EXCL, 0)
	if err != nil {
		return false, err
	}
	defer f.Close()
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return false, err
	}
	return blankAt(f, size)
}

func blankAt(r io.ReaderAt, size int64) (bool, error) {
	const ends = 16 * blankPiece
	var at []int64
	for o := int64(0); o < min(ends, size); o += blankPiece {
		at = append(at, o, max(0, size-ends)+o)
	}
	if step := (size - 2*ends) / 256; step > blankPiece {
		for i := range int64(256) {
			at = append(at, ends+i*step+rand.Int64N(step-blankPiece))
		}
	}
	slices.Sort(at)
	b := make([]byte, blankPiece)
	var first byte
	for i, o := range at {
		n, err := r.ReadAt(b, o)
		if err != nil && !(errors.Is(err, io.EOF) && n > 0) {
			return false, err
		}
		if i == 0 {
			if first = b[0]; first != 0 && first != 0xff {
				return false, nil
			}
		}
		for _, x := range b[:n] {
			if x != first {
				return false, nil
			}
		}
	}
	return len(at) > 0, nil
}
