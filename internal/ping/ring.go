// Package ping keeps the history of the health check's pings: latency, jitter
// and loss over time, per path and target, in small files of fixed size.
// SPDX-License-Identifier: AGPL-3.0-or-later
package ping

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Each file holds three rings, one after the other. A ping lands in the current
// bucket of all three, so nothing has to be added up later.
var tiers = [3]struct {
	Res   int64 // seconds per bucket
	Count int64 // buckets
}{
	{2, 1800},    // the health check's interval, for an hour
	{60, 10080},  // a minute, for 7 days
	{900, 35040}, // 15 minutes, for a year
}

const (
	magic   = "TPRING01"
	head    = 16
	recSize = 24
	// MaxSeries is the hard limit on files: about 27 MB on disk.
	MaxSeries = 24
	// FileSize is what one path and target take on disk.
	FileSize = head + (1800+10080+35040)*recSize
)

// bucket is what one time slot saw. Slot is the time divided by the tier's
// resolution; 0 means empty.
type bucket struct {
	Slot   uint32
	Sent   uint16
	Recv   uint16
	JitN   uint16 // pairs of answers in a row, for jitter
	RTTSum float32
	JitSum float32
	RTTMax float32
}

func (b *bucket) put(p []byte) {
	le := binary.LittleEndian
	le.PutUint32(p[0:], b.Slot)
	le.PutUint16(p[4:], b.Sent)
	le.PutUint16(p[6:], b.Recv)
	le.PutUint16(p[8:], b.JitN)
	le.PutUint16(p[10:], 0)
	le.PutUint32(p[12:], math.Float32bits(b.RTTSum))
	le.PutUint32(p[16:], math.Float32bits(b.JitSum))
	le.PutUint32(p[20:], math.Float32bits(b.RTTMax))
}

func (b *bucket) get(p []byte) {
	le := binary.LittleEndian
	b.Slot, b.Sent, b.Recv, b.JitN = le.Uint32(p[0:]), le.Uint16(p[4:]), le.Uint16(p[6:]), le.Uint16(p[8:])
	b.RTTSum = math.Float32frombits(le.Uint32(p[12:]))
	b.JitSum = math.Float32frombits(le.Uint32(p[16:]))
	b.RTTMax = math.Float32frombits(le.Uint32(p[20:]))
}

func (b *bucket) add(o bucket) {
	b.Sent += o.Sent
	b.Recv += o.Recv
	b.JitN += o.JitN
	b.RTTSum += o.RTTSum
	b.JitSum += o.JitSum
	b.RTTMax = max(b.RTTMax, o.RTTMax)
}

func offset(tier int, slot uint32) int64 {
	o := int64(head)
	for i := range tier {
		o += tiers[i].Count * recSize
	}
	return o + int64(slot)%tiers[tier].Count*recSize
}

// Key names a series: a WAN or VPN, and what it pings ("gateway" or an address).
type Key struct {
	Path   string `json:"path"`
	Target string `json:"target"`
}

var safe = regexp.MustCompile(`^[a-z0-9_.:-]{1,64}$`)

func (k Key) file() string { return k.Path + "~" + strings.ReplaceAll(k.Target, ":", "_") + ".ring" }

type series struct {
	f       *os.File
	cur     [3]bucket // being filled
	pending map[int64]bucket
	last    float32 // the last answer's time, for jitter; -1: lost or none
}

// Store keeps the files of one directory. All methods are safe for concurrent use.
type Store struct {
	dir string
	// disk is held while files are written and read, and taken before mu. mu is
	// never held for that: the health check waits for it in Add, and must not
	// notice a dead connection later because the disk is slow.
	disk sync.Mutex
	mu   sync.Mutex
	all  map[Key]*series
	now  func() time.Time
}

// Open uses dir, made if missing. Files that are damaged or of another version
// are started again.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	return &Store{dir: dir, all: map[Key]*series{}, now: time.Now}, nil
}

// Sample is one ping: RTT in milliseconds, or Lost.
type Sample struct {
	Key  Key
	RTT  float64
	Lost bool
}

// Add records pings sent at the same moment.
func (s *Store) Add(samples ...Sample) {
	if s == nil {
		return
	}
	now := s.now().Unix()
	if now < 1700000000 {
		return // the clock is not set yet
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range samples {
		r := s.open(x.Key)
		if r == nil {
			continue
		}
		var b bucket
		b.Sent = 1
		if !x.Lost {
			rtt := float32(x.RTT)
			b.Recv, b.RTTSum, b.RTTMax = 1, rtt, rtt
			if r.last >= 0 {
				b.JitN, b.JitSum = 1, float32(math.Abs(float64(rtt-r.last)))
			}
			r.last = rtt
		} else {
			r.last = -1
		}
		for t := range tiers {
			slot := uint32(now / tiers[t].Res)
			c := &r.cur[t]
			if c.Slot != slot {
				if c.Slot != 0 {
					r.pending[offset(t, c.Slot)] = *c
				}
				*c = bucket{Slot: slot}
			}
			c.add(b)
		}
	}
}

// open returns the series, opening or making its file. The caller holds the lock.
func (s *Store) open(k Key) *series {
	if r := s.all[k]; r != nil {
		return r
	}
	if !safe.MatchString(k.Path) || !safe.MatchString(k.Target) {
		return nil
	}
	name := filepath.Join(s.dir, k.file())
	if _, err := os.Stat(name); err != nil && !s.room() {
		return nil
	}
	f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE, 0o640)
	if err != nil {
		return nil
	}
	h := make([]byte, head)
	if n, _ := f.ReadAt(h, 0); n != head || string(h[:8]) != magic {
		// New, or not ours: start again with empty rings.
		copy(h, magic)
		if f.Truncate(0) != nil || f.Truncate(FileSize) != nil {
			f.Close()
			return nil
		}
		// On disk before anything else, the name too: after a power cut a file
		// without its header would be started again, and its history lost.
		if _, err := f.WriteAt(h, 0); err != nil || f.Sync() != nil {
			f.Close()
			return nil
		}
		syncDir(s.dir) // Linux can; elsewhere it is not needed for the tests

	}
	r := &series{f: f, pending: map[int64]bucket{}, last: -1}
	// Continue the buckets that are still current, after a restart.
	now := s.now().Unix()
	p := make([]byte, recSize)
	for t := range tiers {
		slot := uint32(now / tiers[t].Res)
		if _, err := f.ReadAt(p, offset(t, slot)); err == nil {
			r.cur[t].get(p)
		}
		if r.cur[t].Slot != slot {
			r.cur[t] = bucket{Slot: slot}
		}
	}
	s.all[k] = r
	return r
}

// room makes space for one more file, by removing the one written longest ago
// that is not in use. The caller holds the lock.
func (s *Store) room() bool {
	files, _ := filepath.Glob(filepath.Join(s.dir, "*.ring"))
	open := map[string]bool{}
	for k := range s.all {
		open[filepath.Join(s.dir, k.file())] = true
	}
	for len(files) >= MaxSeries {
		oldest := -1
		var at time.Time
		for i, f := range files {
			fi, err := os.Stat(f)
			if err != nil || open[f] {
				continue
			}
			if oldest < 0 || fi.ModTime().Before(at) {
				oldest, at = i, fi.ModTime()
			}
		}
		if oldest < 0 || os.Remove(files[oldest]) != nil {
			return false
		}
		files = slices.Delete(files, oldest, oldest+1)
	}
	return true
}

// Flush writes what changed. The health check calls it now and then, so that a
// crash loses a minute at most and the disk is not worn by many small writes.
func (s *Store) Flush() error {
	if s == nil {
		return nil
	}
	s.disk.Lock()
	defer s.disk.Unlock()
	return s.flush(true)
}

// toDisk makes sure that a file is on disk. A variable for the tests.
var toDisk = (*os.File).Sync

// flush writes what changed; with keep, it also survives a power cut. The
// caller holds disk, and not mu.
func (s *Store) flush(keep bool) error {
	type part struct {
		f    *os.File
		what map[int64]bucket
	}
	var parts []part
	s.mu.Lock()
	for _, r := range s.all {
		for t := range tiers {
			if r.cur[t].Slot != 0 {
				r.pending[offset(t, r.cur[t].Slot)] = r.cur[t]
			}
		}
		if len(r.pending) > 0 {
			parts = append(parts, part{r.f, r.pending})
			r.pending = map[int64]bucket{}
		}
	}
	s.mu.Unlock()
	var errs []error
	p := make([]byte, recSize)
	for _, x := range parts {
		for o, b := range x.what {
			b.put(p)
			if _, err := x.f.WriteAt(p, o); err != nil {
				errs = append(errs, err)
			}
		}
		if keep {
			errs = append(errs, toDisk(x.f))
		}
	}
	return errors.Join(errs...)
}

// Clear deletes the history of all series.
func (s *Store) Clear() error {
	if s == nil {
		return nil
	}
	s.disk.Lock()
	defer s.disk.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, r := range s.all {
		r.f.Close()
		delete(s.all, k)
	}
	files, err := filepath.Glob(filepath.Join(s.dir, "*.ring"))
	for _, f := range files {
		err = errors.Join(err, os.Remove(f))
	}
	return err
}

// Close writes what changed and closes the files.
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	s.disk.Lock()
	defer s.disk.Unlock()
	err := s.flush(true)
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, r := range s.all {
		r.f.Close()
		delete(s.all, k)
	}
	return err
}

// Ranges the history can be asked for, and how long each is.
var Ranges = map[string]time.Duration{
	"1h": time.Hour, "1d": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour, "1y": 365 * 24 * time.Hour,
}

// MaxPoints is about how many points one series of an answer has, at most.
const MaxPoints = 720

// Point is one step of a range. Times are in milliseconds.
type Point struct {
	Time   int64   `json:"t"` // Unix seconds, the start of the step
	Sent   int     `json:"sent"`
	Lost   int     `json:"lost"`
	RTT    float64 `json:"ms,omitempty"`     // average, of the answers
	Jitter float64 `json:"jitter,omitempty"` // average change between answers in a row
	Max    float64 `json:"max,omitempty"`
}

type Series struct {
	Key
	Kind   string  `json:"kind"` // wan or vpn
	Points []Point `json:"points"`
}

type History struct {
	Range  string   `json:"range"`
	Step   int64    `json:"step"` // seconds per point
	From   int64    `json:"from"`
	To     int64    `json:"to"`
	Series []Series `json:"series"`
}

// Want is one series to read, and what kind of path it belongs to.
type Want struct {
	Key
	Kind string
}

// Read returns the history of a range for these series, in steps of about
// MaxPoints. Steps without pings are left out.
func (s *Store) Read(span string, want []Want) (*History, error) {
	d, ok := Ranges[span]
	if !ok {
		return nil, fmt.Errorf("the range must be one of 1h, 1d, 7d, 30d, 1y")
	}
	tier := 2
	for t := range tiers {
		if d <= time.Duration(tiers[t].Res*tiers[t].Count)*time.Second {
			tier = t
			break
		}
	}
	res := tiers[tier].Res
	secs := int64(d / time.Second)
	step := max(res, (secs/MaxPoints+res-1)/res*res)
	now := time.Now().Unix()
	if s != nil {
		now = s.now().Unix()
	}
	to := (now/step + 1) * step
	h := &History{Range: span, Step: step, From: to - secs, To: to, Series: []Series{}}
	if s == nil {
		return h, nil
	}
	s.disk.Lock()
	defer s.disk.Unlock()
	if err := s.flush(false); err != nil {
		return nil, err
	}
	raw := make([]byte, tiers[tier].Count*recSize)
	for _, w := range want {
		x := Series{Key: w.Key, Kind: w.Kind, Points: []Point{}}
		f, err := os.Open(filepath.Join(s.dir, w.Key.file()))
		if !safe.MatchString(w.Path) || !safe.MatchString(w.Target) {
			err = os.ErrNotExist
		}
		if err == nil {
			n, _ := f.ReadAt(raw, offset(tier, 0))
			f.Close()
			x.Points = points(raw[:n/recSize*recSize], res, step, h.From, h.To)
		}
		h.Series = append(h.Series, x)
	}
	return h, nil
}

// sum adds up buckets without overflowing their small fields.
type sum struct {
	sent, recv, jitN int
	rtt, jit, rttMax float64
}

func points(raw []byte, res, step, from, to int64) []Point {
	steps := map[int64]*sum{}
	var b bucket
	for i := 0; i+recSize <= len(raw); i += recSize {
		b.get(raw[i:])
		t := int64(b.Slot) * res
		if b.Slot == 0 || b.Sent == 0 || t < from || t >= to {
			continue
		}
		k := t / step * step
		if steps[k] == nil {
			steps[k] = &sum{}
		}
		x := steps[k]
		x.sent, x.recv, x.jitN = x.sent+int(b.Sent), x.recv+int(b.Recv), x.jitN+int(b.JitN)
		x.rtt, x.jit, x.rttMax = x.rtt+float64(b.RTTSum), x.jit+float64(b.JitSum), max(x.rttMax, float64(b.RTTMax))
	}
	out := make([]Point, 0, len(steps))
	for t, x := range steps {
		p := Point{Time: t, Sent: x.sent, Lost: x.sent - x.recv, Max: round(x.rttMax)}
		if x.recv > 0 {
			p.RTT = round(x.rtt / float64(x.recv))
		}
		if x.jitN > 0 {
			p.Jitter = round(x.jit / float64(x.jitN))
		}
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b Point) int { return int(a.Time - b.Time) })
	return out
}

func round(v float64) float64 { return math.Round(v*1000) / 1000 }

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}
