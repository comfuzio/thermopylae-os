package netd

// The game cache: whether it answers, so that names lead to it only then, and
// what it saved. SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"maps"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/blocklists"
	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/foreign"
	"github.com/comfuzio/thermopylae-os/internal/gamecache"
)

const (
	// CacheLogs names the folder with LanCache's logs, for thermo-cache-trim.service.
	CacheLogs = runDir + "/cache-logs"
	// trimAt is how large its log may grow. It has every download of every device.
	trimAt = 32 << 20
	// logBite is how much of the log is read at once, every few seconds.
	logBite = 8 << 20
)

type GameCacheStatus struct {
	// Working: games come from the cache. Otherwise they come from the internet.
	Working bool `json:"working"`
	// Problem says why not: container, disk, names (none downloaded yet).
	Problem string                       `json:"problem,omitempty"`
	Traffic map[string]gamecache.Traffic `json:"traffic"`
	Since   time.Time                    `json:"since,omitzero"`
}

// cacheCount is kept over a restart, with the place in the log it belongs to.
type cacheCount struct {
	Since   time.Time                    `json:"since"`
	Folder  string                       `json:"folder"`
	Offset  int64                        `json:"offset"`
	Traffic map[string]gamecache.Traffic `json:"traffic"`
}

type cacheState struct {
	at      netip.Addr // where it answers; not valid: names have their real answers
	problem string
	fails   int
	count   cacheCount
	read    bool
	saved   time.Time
	dirty   bool
}

// cacheZone is what the DNS server gets. The caller holds the lock.
func (d *Daemon) cacheZone(c *config.Config) []byte {
	x := c.Container(c.GameCache.Container)
	if x == nil || !d.cache.at.IsValid() || d.cache.at != x.Address {
		return gamecache.Zone(nil, netip.Addr{})
	}
	return gamecache.Zone(cacheNames(c), x.Address)
}

func cacheNames(c *config.Config) (out []string) {
	for _, s := range c.GameServices() {
		out = append(out, blocklists.Read(blocklists.Dir, s.List(), s.URL())...)
	}
	return out
}

// cacheClient follows nothing and keeps nothing: it only wants a sign of life.
var cacheClient = http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, Proxy: nil},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func cacheAnswers(a netip.Addr) bool {
	r, err := cacheClient.Get("http://" + a.String() + "/lancache-heartbeat")
	if err != nil {
		return false
	}
	r.Body.Close()
	return r.StatusCode == http.StatusNoContent && r.Header.Get("X-LanCache-Processed-By") != ""
}

// WatchCache looks after the game cache, every few seconds.
func (d *Daemon) WatchCache() {
	d.mu.Lock()
	c := d.cfg
	if c == nil || c.GameCache == nil {
		d.cache.at, d.cache.problem, d.cache.fails = netip.Addr{}, "", 0
		d.mu.Unlock()
		return
	}
	d.mu.Unlock()
	x := c.Container(c.GameCache.Container)
	problem := ""
	for _, k := range x.DisksOf() {
		if !DiskThere(c.Disk(k)) {
			problem = "disk"
		}
	}
	if problem == "" && (x.Stopped || !cacheAnswers(x.Address)) {
		problem = "container"
	}
	d.mu.Lock()
	if d.cfg == c {
		d.cacheTurn(c, x, problem)
	}
	d.mu.Unlock()
	d.countCache(x)
}

// cacheTurn sends names to the cache when it works, and back to the internet
// after two failures in a row. The caller holds the lock.
func (d *Daemon) cacheTurn(c *config.Config, x *config.Container, problem string) {
	was := d.cache.at
	if problem == "" {
		d.cache.at, d.cache.fails = x.Address, 0
	} else if d.cache.fails++; d.cache.fails >= 2 || problem == "disk" || was != x.Address {
		d.cache.at = netip.Addr{}
	}
	d.cache.problem = problem
	if problem == "" && len(cacheNames(c)) == 0 {
		d.cache.problem = "names"
	}
	if was == d.cache.at {
		return
	}
	changed, err := d.writeZones(c)
	if err != nil {
		log.Printf("game cache: %v", err)
		return
	}
	d.reloadZones(changed)
	if d.cache.at.IsValid() {
		d.news.add("info", "The game cache works")
	} else {
		d.news.add("warning", "The game cache does not answer: games come from the internet")
	}
}

// cacheLogs is the volume with LanCache's logs, or "".
func cacheLogs(x *config.Container) string {
	for _, s := range x.Volumes {
		if v, err := config.ParseVolume(s); err == nil && v.Path == "/data/logs" && (v.Disk == "" || DiskMounted(v.Disk)) {
			return x.VolumeDir(v)
		}
	}
	return ""
}

func (d *Daemon) cacheFile() string { return filepath.Join(d.Store.Dir, "game-cache.json") }

// countCache reads what is new in the log. Only WatchCache calls it.
func (d *Daemon) countCache(x *config.Container) {
	d.mu.Lock()
	k := &d.cache
	if !k.read {
		if b, err := os.ReadFile(d.cacheFile()); err == nil {
			json.Unmarshal(b, &k.count)
		}
		k.read = true
	}
	n := k.count
	n.Traffic = maps.Clone(n.Traffic)
	d.mu.Unlock()
	if n.Traffic == nil {
		n.Traffic, n.Since = map[string]gamecache.Traffic{}, time.Now().UTC().Truncate(time.Second)
	}
	dir := cacheLogs(x)
	if dir == "" {
		return
	}
	if n.Folder != dir {
		n.Folder, n.Offset = dir, 0
	}
	size, err := readLog(dir, &n)
	if err != nil {
		return // it has written nothing yet
	}
	d.mu.Lock()
	k.dirty = k.dirty || n.Offset != k.count.Offset
	k.count = n
	save := k.dirty && time.Since(k.saved) > 5*time.Minute
	if save {
		k.saved, k.dirty = time.Now(), false
	}
	d.mu.Unlock()
	if save || size > trimAt {
		b, _ := json.Marshal(n)
		if err := keep(d.cacheFile(), b); err != nil {
			log.Printf("game cache: %v", err)
		}
	}
	// This process may not write to a container's files. Lines that come in
	// between are not counted.
	if size > trimAt && n.Offset == size {
		if _, err := writeFile(CacheLogs, []byte(dir)); err == nil {
			err = service("start", "thermo-cache-trim.service")
		}
		if err != nil {
			log.Printf("game cache: %v", err)
		}
	}
}

func keep(path string, b []byte) error {
	if err := os.WriteFile(path+".new", b, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}

// readLog counts whole lines from where the last time ended.
func readLog(dir string, n *cacheCount) (size int64, err error) {
	// The container writes this folder: no link, and nothing but a file.
	f, err := foreign.Open(filepath.Join(dir, "access.log"))
	if err != nil {
		return 0, err
	}
	defer f.Close()
	s, err := f.Stat()
	if err != nil {
		return 0, err
	}
	if s.Size() < n.Offset {
		n.Offset = 0 // emptied
	}
	b, err := io.ReadAll(io.NewSectionReader(f, n.Offset, logBite))
	if err != nil {
		return 0, err
	}
	end := bytes.LastIndexByte(b, '\n') + 1
	if end == 0 && len(b) == logBite {
		end = len(b) // no line is that long
	}
	gamecache.Count(b[:end], n.Traffic)
	n.Offset += int64(end)
	return s.Size(), nil
}

// TrimCacheLogs empties LanCache's logs, for thermo-cache-trim.service. It never
// follows a link that the container made.
func TrimCacheLogs() error {
	b, err := os.ReadFile(CacheLogs)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(string(b))
	if err != nil {
		return err
	}
	defer root.Close()
	var errs []error
	for _, name := range []string{"access.log", "error.log", "stream-access.log", "stream-error.log", "upstream-error.log"} {
		f, err := root.OpenFile(name, os.O_WRONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err == nil {
			if s, serr := f.Stat(); serr == nil && s.Mode().IsRegular() {
				err = f.Truncate(0)
			}
			f.Close()
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// gameCacheStatus is for the web interface. The caller holds the lock.
func (d *Daemon) gameCacheStatus() *GameCacheStatus {
	if d.cfg == nil || d.cfg.GameCache == nil {
		return nil
	}
	s := &GameCacheStatus{Working: d.cache.at.IsValid() && d.cache.problem != "names", Problem: d.cache.problem, Traffic: map[string]gamecache.Traffic{}, Since: d.cache.count.Since}
	maps.Copy(s.Traffic, d.cache.count.Traffic)
	return s
}
