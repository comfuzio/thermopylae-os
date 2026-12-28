package netd

// Blocking by DNS: the zones unbound applies, the lists they come from, a
// pause, and counters of what devices asked. SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"errors"
	"fmt"
	"log"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/blocklists"
	"github.com/comfuzio/thermopylae-os/internal/compile"
	"github.com/comfuzio/thermopylae-os/internal/config"
)

const pauseFile = runDir + "/dns-pause"

// BlockListStatus is one list a network uses.
type BlockListStatus struct {
	Name    string    `json:"name"`
	Title   string    `json:"title"` // the preset's, or the address
	URL     string    `json:"url"`
	Entries int       `json:"entries"` // in use now; 0 until the first download
	Updated time.Time `json:"updated,omitzero"`
	Tried   time.Time `json:"tried,omitzero"`
	Error   string    `json:"error,omitempty"` // why the last download failed; the list in use stays
	// Problem is why the DNS server does not use the list, although it is here.
	Problem string `json:"problem,omitempty"`
}

type DNSStatus struct {
	On          bool                `json:"on"` // some network blocks
	PausedUntil time.Time           `json:"paused_until,omitzero"`
	Counting    bool                `json:"counting"` // the DNS server reports its answers
	Counts      Counts              `json:"counts"`   // the last 24 hours
	Lists       []BlockListStatus   `json:"lists"`
	Presets     []blocklists.Preset `json:"presets"`
}

// wantedLists maps each list to download to its address.
func wantedLists(c *config.Config) map[string]string {
	out := map[string]string{}
	for _, l := range c.BlockLists() {
		out[l.Name] = l.Source()
	}
	if c.Bypass() {
		out[blocklists.BypassNames.Name] = blocklists.BypassNames.URL
		out[blocklists.BypassAddresses.Name] = blocklists.BypassAddresses.URL
	}
	for _, s := range c.GameServices() {
		out[s.List()] = s.URL()
	}
	return out
}

// blockLists tells thermo-blocklists what to download.
func blockLists(c *config.Config) error {
	wanted := wantedLists(c)
	var lines []string
	for name, url := range wanted {
		lines = append(lines, name+" "+url)
	}
	slices.Sort(lines)
	more, err := writeFile(blocklists.Wanted, []byte(strings.Join(lines, "\n")))
	if more {
		os.Remove(overFile) // other lists may fit
	}
	if err == nil && more && len(lines) > 0 {
		service("start", "thermo-blocklists.service")
	}
	return err
}

// listUse is what the DNS server has of a list.
type listUse struct {
	entries int
	problem string
}

// overFile is there after the DNS server was killed because its memory was
// full. Until other lists are chosen, or the router restarts, it does without.
const overFile = runDir + "/dns-over"

// room is how many records all lists together may have. The DNS server needs up
// to 700 bytes for each, and twice that while it takes in a new list, and the
// unit allows it half of the memory.
func room() int {
	if _, err := os.Stat(overFile); err == nil {
		return 0
	}
	return memoryMB("MemTotal") << 20 / 2800
}

// DNSEnded looks at how the DNS server ended. If its memory was full, the lists
// go, so that it can start again: names without blocking are better than none.
func DNSEnded(result string) error {
	if result != "oom-kill" {
		return nil
	}
	if _, err := writeFile(overFile, []byte(result)); err != nil {
		return err
	}
	files, _ := filepath.Glob(compile.BlockDir + "/list_*.zone")
	var errs []error
	for _, f := range files {
		_, err := writeFile(f, blocklists.Zone(nil, false))
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// fitting reads the lists that fit, in the order of the configuration.
func fitting(zones []compile.Zone, room int, read func(compile.Zone) []string) (map[string][]string, map[string]listUse) {
	entries, use := map[string][]string{}, map[string]listUse{}
	left := room
	for _, z := range zones {
		if z.List == "" {
			continue
		}
		l := read(z)
		n := blocklists.Records(l)
		switch {
		case room == 0 && n > 0:
			use[z.List] = listUse{problem: "the DNS server ran out of memory, so it works without lists; choose smaller ones"}
		case n > left:
			use[z.List] = listUse{problem: fmt.Sprintf("too large for the memory of this router, which has room for %d more names", left/2)}
		default:
			left -= n
			entries[z.List], use[z.List] = l, listUse{entries: len(l)}
		}
	}
	// An exception in a list is for that list only.
	for i, z := range zones {
		if entries[z.List] == nil {
			continue
		}
		var later [][]string
		for _, o := range zones[i+1:] {
			if l := entries[o.List]; l != nil && slices.ContainsFunc(o.Tags, func(t string) bool { return slices.Contains(z.Tags, t) }) {
				later = append(later, l)
			}
		}
		entries[z.List] = blocklists.Settle(entries[z.List], later...)
	}
	return entries, use
}

// zoneEntries is what a zone is made of now.
func zoneEntries(c *config.Config, z compile.Zone) []string {
	b := c.DNS.Blocking
	wild := func(names []string) (out []string) {
		for _, n := range names {
			out = append(out, "*."+n)
		}
		return out
	}
	switch {
	case z.Name == "allow":
		return wild(b.Allow)
	case z.Name == "own":
		return wild(b.Block)
	case z.Name == "bypass":
		return append(blocklists.Read(blocklists.Dir, blocklists.BypassNames.Name, blocklists.BypassNames.URL), "*."+blocklists.Canary)
	}
	for _, l := range c.BlockLists() {
		if l.Name == z.List {
			return blocklists.Read(blocklists.Dir, l.Name, l.Source())
		}
	}
	return nil
}

// writeZones writes every zone and returns the names of those that changed.
// Zones nobody uses any more are removed. The caller holds the lock.
func (d *Daemon) writeZones(c *config.Config) ([]string, error) {
	var changed, keep []string
	zones := compile.Zones(c)
	lists, use := fitting(zones, room(), func(z compile.Zone) []string { return zoneEntries(c, z) })
	for _, z := range zones {
		entries := lists[z.List]
		if z.List == "" {
			entries = zoneEntries(c, z)
		}
		keep = append(keep, z.File())
		text := []byte(nil)
		if z.Name == compile.CacheZone {
			text = d.cacheZone(c)
		} else {
			text = blocklists.Zone(entries, z.Pass)
		}
		more, err := writeFile(z.File(), text)
		if err != nil {
			return nil, err
		}
		if more {
			changed = append(changed, z.Name)
		}
	}
	files, _ := filepath.Glob(compile.BlockDir + "/*.zone")
	for _, f := range files {
		if !slices.Contains(keep, f) {
			os.Remove(f)
		}
	}
	d.blockUse = use
	return changed, nil
}

func unboundControl(args ...string) error {
	_, err := run("", "unbound-control", append([]string{"-c", runDir + "/services/unbound.conf"}, args...)...)
	return err
}

// reloadZones gives the running DNS server the zones that changed.
// The caller holds the lock.
func (d *Daemon) reloadZones(names []string) {
	for _, n := range names {
		if err := unboundControl("auth_zone_reload", n+".rpz.thermopylae"); err != nil {
			log.Printf("DNS blocking: %s: %v", n, err) // it reads them when it starts
			if l := strings.TrimPrefix(n, "list_"); l != n && d.blockUse[l].problem == "" {
				d.blockUse[l] = listUse{problem: "the DNS server could not read it"}
			}
		}
	}
}

// bypassAddresses are the addresses of encrypted DNS services, as downloaded.
func bypassAddresses() (out []netip.Prefix) {
	p := blocklists.BypassAddresses
	for _, s := range blocklists.Read(blocklists.Dir, p.Name, p.URL) {
		if x, err := netip.ParsePrefix(s); err == nil {
			out = append(out, x)
		}
	}
	return out
}

// blockState changes whenever thermo-blocklists has tried again, and when the
// DNS server had to go on without lists.
func blockState() string {
	out := ""
	for _, f := range []string{filepath.Join(blocklists.Dir, "results.json"), overFile} {
		if i, err := os.Stat(f); err == nil {
			out += fmt.Sprint(i.ModTime().UnixNano(), " ")
		}
	}
	return out
}

// refreshBlocking takes in new lists. The caller holds the lock.
func (d *Daemon) refreshBlocking() {
	now := blockState()
	if now == d.blocked {
		return
	}
	d.blocked = now
	changed, err := d.writeZones(d.cfg)
	if err != nil {
		log.Printf("DNS blocking: %v", err)
		return
	}
	d.reloadZones(changed)
	if s := compile.BypassUpdate(d.cfg, bypassAddresses()); s != "" {
		if err := nft(s); err != nil {
			log.Printf("DNS blocking: %v", err)
		}
	}
}

// Pause turns blocking off for a while, or on again with 0.
func (d *Daemon) Pause(minutes int) error {
	if minutes < 0 || minutes > 24*60 {
		return fmt.Errorf("a pause lasts at most a day")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if minutes == 0 {
		os.Remove(pauseFile)
		d.news.add("info", "DNS blocking is on again")
	} else {
		until := time.Now().Add(time.Duration(minutes) * time.Minute).UTC().Truncate(time.Second)
		if _, err := writeFile(pauseFile, []byte(until.Format(time.RFC3339))); err != nil {
			return err
		}
		d.news.add("info", "DNS blocking is paused for %d minutes", minutes)
	}
	d.applyPause()
	return nil
}

func pausedUntil() time.Time {
	b, _ := os.ReadFile(pauseFile)
	t, _ := time.Parse(time.RFC3339, strings.TrimSpace(string(b)))
	return t
}

// applyPause tells the DNS server, also when it has restarted since. The
// caller holds the lock.
func (d *Daemon) applyPause() {
	until := pausedUntil()
	paused := time.Now().Before(until)
	if !until.IsZero() && !paused {
		os.Remove(pauseFile)
		d.news.add("info", "DNS blocking is on again")
	}
	if d.cfg == nil || (!paused && d.pausedPID == "") {
		return
	}
	out, _ := run("", "systemctl", "show", "-P", "MainPID", "thermo-dns.service")
	pid := strings.TrimSpace(string(out))
	switch {
	case pid == "" || pid == "0":
		return // it starts with every zone on
	case paused && pid == d.pausedPID:
		return
	case !paused && pid != d.pausedPID:
		d.pausedPID = "" // restarted since, so on again
		return
	}
	verb := map[bool]string{true: "rpz_disable", false: "rpz_enable"}[paused]
	for _, z := range compile.Paused(d.cfg) {
		if err := unboundControl(verb, z+".rpz.thermopylae"); err != nil {
			log.Printf("DNS blocking: %s: %v", verb, err)
			return // again in a few seconds
		}
	}
	d.pausedPID = map[bool]string{true: pid, false: ""}[paused]
}

// DNS reports blocking and its counters.
func (d *Daemon) DNS() *DNSStatus {
	d.mu.Lock()
	c, use := d.cfg, maps.Clone(d.blockUse)
	d.mu.Unlock()
	s := &DNSStatus{Presets: blocklists.Presets, Lists: []BlockListStatus{}, Counts: d.counts.report(), Counting: d.counts.connected()}
	if c == nil || !compile.HasBlocking(c) {
		return s
	}
	s.On = true
	if t := pausedUntil(); time.Now().Before(t) {
		s.PausedUntil = t
	}
	results := blocklists.Results(blocklists.Dir)
	add := func(name, title, url string) {
		r := results[name]
		x := BlockListStatus{Name: name, Title: title, URL: url, Tried: r.Tried, Error: r.Error}
		if r.URL == url {
			x.Updated, x.Entries = r.Updated, r.Entries
			if u, ok := use[name]; ok {
				x.Entries, x.Problem = u.entries, u.problem
			}
		}
		s.Lists = append(s.Lists, x)
	}
	for _, l := range c.BlockLists() {
		title := l.URL
		if p := blocklists.Find(l.Preset); p != nil {
			title = p.Title
		}
		add(l.Name, title, l.Source())
	}
	if c.Bypass() {
		for _, p := range []blocklists.Preset{blocklists.BypassNames, blocklists.BypassAddresses} {
			add(p.Name, p.Title, p.URL)
		}
	}
	return s
}

// UpdateLists downloads the lists again now.
func (d *Daemon) UpdateLists() error {
	if _, err := os.Stat(blocklists.Wanted); err != nil {
		return fmt.Errorf("no network uses a list")
	}
	return service("start", "thermo-blocklists.service")
}
