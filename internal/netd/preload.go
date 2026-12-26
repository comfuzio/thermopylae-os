package netd

// Loading games ahead: thermo-netd says what to load and when, and
// thermo-preload@SERVICE.service does it, one after the other. The chosen games
// are not part of the configuration, so that asking for one from a phone works
// at once. SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/gamecache"
)

const (
	preloadRun = runDir + "/preload"
	// PreloadDir has a folder for each service, with the login of its program. It
	// counts towards the limit of containers.
	PreloadDir = "/var/lib/containers/thermo-preload"
)

// PreloadOrder is what a run of thermo-preload@SERVICE.service does.
type PreloadOrder struct {
	Service string           `json:"service"`
	What    string           `json:"what"`  // see gamecache.Preloader.What
	Cache   string           `json:"cache"` // the container with the cache
	Games   []gamecache.Game `json:"games"`
}

// PreloadResult is how the last run ended.
type PreloadResult struct {
	Time    time.Time             `json:"time"`
	Run     *gamecache.PreloadRun `json:"run,omitempty"`     // its summary, if it came to its end
	Stopped bool                  `json:"stopped,omitempty"` // by you
	Problem string                `json:"problem,omitempty"`
}

// PreloadStatus is one service whose games can be loaded ahead.
type PreloadStatus struct {
	Service  string           `json:"service"`
	Cache    string           `json:"cache"`     // the container with the cache
	Login    bool             `json:"login"`     // it needs one
	SignedIn bool             `json:"signed_in"` // there was one
	Games    []gamecache.Game `json:"games"`
	Choice   []gamecache.Game `json:"choice,omitempty"` // to choose from, if that is a fixed list
	What     []string         `json:"what"`
	State    string           `json:"state"` // idle, waiting, running
	Progress string           `json:"progress,omitempty"`
	Last     *PreloadResult   `json:"last,omitempty"`
}

// PreloadWish is what the web interface and `thermo preload` ask for.
type PreloadWish struct {
	Service string           `json:"service"`
	What    string           `json:"what,omitempty"`
	Games   []gamecache.Game `json:"games,omitempty"`
	// SignedIn only counts from `thermo preload`, which runs the login.
	SignedIn *bool `json:"signed_in,omitempty"`
}

// preloadKept is what stays over a restart.
type preloadKept struct {
	Games    []gamecache.Game `json:"games"`
	SignedIn bool             `json:"signed_in"`
}

type preloadState struct {
	kept    map[string]*preloadKept // nil: not read yet
	waiting []PreloadOrder
	running string // the service whose unit was started last
	since   time.Time
	daily   string // the day the daily run was started
	looked  bool
}

func preloadUnit(name string) string { return "thermo-preload@" + name + ".service" }
func preloadFile(name, what string) string {
	return filepath.Join(preloadRun, name+"."+what)
}

func (d *Daemon) preloadStore() string { return filepath.Join(d.Store.Dir, "preload.json") }

// preloadOf returns what is kept for a service. The caller holds the lock.
func (d *Daemon) preloadOf(name string) *preloadKept {
	p := &d.preload
	if p.kept == nil {
		p.kept = map[string]*preloadKept{}
		if b, err := os.ReadFile(d.preloadStore()); err == nil {
			if err := json.Unmarshal(b, &p.kept); err != nil {
				log.Printf("%s: %v", d.preloadStore(), err)
			}
		}
	}
	if p.kept[name] == nil {
		p.kept[name] = &preloadKept{}
	}
	return p.kept[name]
}

// preloader finds the program of a service that the configuration allows.
func preloader(c *config.Config, name string) (*gamecache.Preloader, error) {
	if c == nil || c.GameCache == nil || c.GameCache.Preload == nil || !slices.Contains(c.GameCache.Preload.From, name) {
		return nil, fmt.Errorf("loading games ahead is not turned on for %q", name)
	}
	return gamecache.FindPreloader(name), nil
}

// ChooseGames stores the games to load ahead for one service.
func (d *Daemon) ChooseGames(w PreloadWish) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	p, err := preloader(d.cfg, w.Service)
	if err != nil {
		return err
	}
	if err := p.Check(w.Games); err != nil {
		return err
	}
	k := d.preloadOf(w.Service)
	names := map[string]string{}
	for _, g := range append(slices.Clone(k.Games), p.Games...) {
		names[g.ID] = g.Name
	}
	for i := range w.Games {
		if g := &w.Games[i]; g.Name == "" {
			g.Name = names[g.ID]
		}
	}
	was := *k
	k.Games = w.Games
	if w.SignedIn != nil {
		k.SignedIn = *w.SignedIn
	}
	b, _ := json.Marshal(d.preload.kept)
	if err := keep(d.preloadStore(), b); err != nil {
		*k = was
		return err
	}
	return nil
}

// Preload loads games ahead now, or as soon as the run before it ended.
func (d *Daemon) Preload(w PreloadWish) error {
	d.mu.Lock()
	err := d.preloadAsk(w)
	d.mu.Unlock()
	if err == nil {
		d.preloadTurn()
	}
	return err
}

// preloadAsk puts a run in the queue. The caller holds the lock.
func (d *Daemon) preloadAsk(w PreloadWish) error {
	p, err := preloader(d.cfg, w.Service)
	if err != nil {
		return err
	}
	k := d.preloadOf(w.Service)
	if w.What == "" {
		w.What = gamecache.Chosen
	}
	_, ok := p.What[w.What]
	switch {
	case !ok:
		return fmt.Errorf("%q cannot be loaded ahead", w.What)
	case p.Account != "" && !k.SignedIn:
		return fmt.Errorf("log in first, in a terminal of the router: sudo thermo preload choose %s", w.Service)
	case w.What == gamecache.Chosen && len(k.Games) == 0:
		return errors.New("no games are chosen")
	case !d.cache.at.IsValid():
		return errors.New("the game cache does not work now")
	case d.preload.running == w.Service || slices.ContainsFunc(d.preload.waiting, func(o PreloadOrder) bool { return o.Service == w.Service }):
		return errors.New("it is loading already")
	}
	d.preload.waiting = append(d.preload.waiting, PreloadOrder{Service: w.Service, What: w.What, Cache: d.cfg.GameCache.Container, Games: k.Games})
	return nil
}

// StopPreload ends a run, or takes it out of the queue.
func (d *Daemon) StopPreload(name string) error {
	d.mu.Lock()
	_, err := preloader(d.cfg, name)
	p := &d.preload
	p.waiting = slices.DeleteFunc(p.waiting, func(o PreloadOrder) bool { return o.Service == name })
	running := p.running == name
	d.mu.Unlock()
	if err != nil || !running {
		return err
	}
	if _, err := writeFile(preloadFile(name, "stop"), nil); err != nil {
		return err
	}
	if err := service("stop", preloadUnit(name)); err != nil {
		return err
	}
	return PreloadEnded(name, PreloadResult{}) // the run itself was ended before it could tell
}

// WatchPreload starts what waits, and the daily run.
func (d *Daemon) WatchPreload() {
	d.mu.Lock()
	c := d.cfg
	if c == nil || c.GameCache == nil || c.GameCache.Preload == nil {
		d.preload.waiting = nil
	} else if now := time.Now(); c.GameCache.Preload.At == now.Format("15:04") && d.preload.daily != now.Format(time.DateOnly) {
		d.preload.daily = now.Format(time.DateOnly)
		for _, s := range c.GameCache.Preload.From {
			if err := d.preloadAsk(PreloadWish{Service: s}); err != nil {
				log.Printf("loading games ahead, %s: %v", s, err)
			}
		}
	}
	d.mu.Unlock()
	d.preloadTurn()
}

// preloadTurn starts the next run if none is going on.
func (d *Daemon) preloadTurn() {
	d.preloading.Lock() // one at a time: it asks systemd in between
	defer d.preloading.Unlock()
	d.mu.Lock()
	p := &d.preload
	idle := p.looked && p.running == "" && len(p.waiting) == 0
	p.looked = true                               // after a start of this process, a run may still be going on
	recent := time.Since(p.since) < 3*time.Second // systemd may not have begun
	d.mu.Unlock()
	if idle || recent {
		return
	}
	running := ""
	var units []string
	for _, x := range gamecache.Preloaders {
		units = append(units, preloadUnit(x.Name))
	}
	props := unitProperties(units)
	for _, x := range gamecache.Preloaders {
		if s := props[preloadUnit(x.Name)]["ActiveState"]; s == "active" || s == "activating" || s == "deactivating" {
			running = x.Name
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if p.running = running; running != "" || len(p.waiting) == 0 {
		return
	}
	o := p.waiting[0]
	p.waiting = p.waiting[1:]
	b, _ := json.Marshal(o)
	os.Remove(preloadFile(o.Service, "stop"))
	_, err := writeFileMode(preloadFile(o.Service, "json"), b, 0o600)
	if err == nil {
		err = service("start", preloadUnit(o.Service))
	}
	if err != nil {
		log.Printf("loading games ahead, %s: %v", o.Service, err)
		return
	}
	p.running, p.since = o.Service, time.Now()
}

// Preloads is what the web interface shows.
func (d *Daemon) Preloads() []PreloadStatus {
	out := []PreloadStatus{}
	d.mu.Lock()
	since := d.preload.since
	if c := d.cfg; c != nil && c.GameCache != nil && c.GameCache.Preload != nil {
		for _, name := range c.GameCache.Preload.From {
			p, k := gamecache.FindPreloader(name), d.preloadOf(name)
			s := PreloadStatus{Service: name, Cache: c.GameCache.Container, Login: p.Account != "", SignedIn: k.SignedIn, Games: append([]gamecache.Game{}, k.Games...), Choice: p.Games, State: "idle"}
			for _, w := range []string{gamecache.Chosen, "recent", "bought", "all"} {
				if _, ok := p.What[w]; ok {
					s.What = append(s.What, w)
				}
			}
			if d.preload.running == name {
				s.State = "running"
			} else if slices.ContainsFunc(d.preload.waiting, func(o PreloadOrder) bool { return o.Service == name }) {
				s.State = "waiting"
			}
			out = append(out, s)
		}
	}
	d.mu.Unlock()
	for i := range out {
		s := &out[i]
		if b, err := os.ReadFile(preloadFile(s.Service, "result")); err == nil {
			var r PreloadResult
			if json.Unmarshal(b, &r) == nil {
				s.Last = &r
			}
		}
		if s.State == "running" && !since.IsZero() {
			b, _ := run("", "journalctl", "--unit="+preloadUnit(s.Service), "--identifier=preload-"+s.Service, fmt.Sprintf("--since=@%d", since.Unix()), "--lines=20", "--output=cat", "--no-pager", "--quiet")
			s.Progress = lastWords(string(b))
		}
	}
	return out
}

// lastWords is the last line that says something, without its time.
func lastWords(text string) string {
	last := ""
	for l := range strings.Lines(text) {
		l = strings.Map(func(r rune) rune {
			if r < ' ' || r >= 0x2500 && r < 0x2580 { // lines and tables
				return ' '
			}
			return r
		}, l)
		if strings.HasPrefix(l, "[") {
			_, l, _ = strings.Cut(l, "]")
		}
		if l = strings.Join(strings.Fields(l), " "); l != "" {
			last = l
		}
	}
	if r := []rune(last); len(r) > 200 {
		last = string(r[:200])
	}
	return last
}

// ReadPreloadOrder is for thermo-preload@SERVICE.service.
func ReadPreloadOrder(name string) (*PreloadOrder, error) {
	b, err := os.ReadFile(preloadFile(name, "json"))
	if err != nil {
		return nil, err
	}
	var o PreloadOrder
	return &o, json.Unmarshal(b, &o)
}

// PreloadEnded tells thermo-netd how a run ended.
func PreloadEnded(name string, r PreloadResult) error {
	r.Time = time.Now().UTC().Truncate(time.Second)
	if _, err := os.Stat(preloadFile(name, "stop")); err == nil {
		r.Stopped, r.Problem = true, ""
	}
	b, _ := json.Marshal(r)
	_, err := writeFile(preloadFile(name, "result"), b)
	return err
}
