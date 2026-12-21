package netd

// Blocking by DNS: the zones unbound applies, the lists they come from, a
// pause, and counters of what devices asked. SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"fmt"
	"log"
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
	if err == nil && more && len(lines) > 0 {
		service("start", "thermo-blocklists.service")
	}
	return err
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
// Zones nobody uses any more are removed.
func writeZones(c *config.Config) ([]string, error) {
	var changed, keep []string
	for _, z := range compile.Zones(c) {
		keep = append(keep, z.File())
		more, err := writeFile(z.File(), blocklists.Zone(zoneEntries(c, z), z.Pass))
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
	return changed, nil
}

func unboundControl(args ...string) error {
	_, err := run("", "unbound-control", append([]string{"-c", runDir + "/services/unbound.conf"}, args...)...)
	return err
}

// reloadZones gives the running DNS server the zones that changed.
func reloadZones(names []string) {
	for _, n := range names {
		if err := unboundControl("auth_zone_reload", n+".rpz.thermopylae"); err != nil {
			log.Printf("DNS blocking: %s: %v", n, err) // it reads them when it starts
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

// blockState changes whenever thermo-blocklists has tried again.
func blockState() string {
	if i, err := os.Stat(filepath.Join(blocklists.Dir, "results.json")); err == nil {
		return fmt.Sprint(i.ModTime().UnixNano())
	}
	return ""
}

// refreshBlocking takes in new lists. The caller holds the lock.
func (d *Daemon) refreshBlocking() {
	now := blockState()
	if now == d.blocked {
		return
	}
	d.blocked = now
	changed, err := writeZones(d.cfg)
	if err != nil {
		log.Printf("DNS blocking: %v", err)
		return
	}
	reloadZones(changed)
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
	c := d.cfg
	d.mu.Unlock()
	s := &DNSStatus{Presets: blocklists.Presets, Lists: []BlockListStatus{}, Counts: d.counts.report(), Counting: d.counts.connected()}
	if c == nil || len(compile.Zones(c)) == 0 {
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
			x.Updated = r.Updated
			x.Entries = len(blocklists.Read(blocklists.Dir, name, url))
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
