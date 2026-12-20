package netd

import (
	"context"
	"encoding/json"
	"log"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/compile"
	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/crowdsec"
	"github.com/comfuzio/thermopylae-os/internal/packages"
)

// CrowdSec decides whom to block, and this file does it: CrowdSec has no right
// to touch the firewall. What it can block is limited in compile.Blocks.

const crowdsecUnit = "thermo-crowdsec.service"

// CrowdSecStatus is whom the router keeps out at the moment.
type CrowdSecStatus struct {
	State     string         `json:"state"` // starting, on
	Problem   string         `json:"problem,omitempty"`
	Noticed   []BlockedEntry `json:"noticed"`   // by this router, latest first, at most 100
	Community int            `json:"community"` // addresses and networks from shared lists
	Refused   int64          `json:"refused"`   // packets since the last change of the configuration
}

type BlockedEntry struct {
	Address string    `json:"address"`
	Reason  string    `json:"reason"`
	Until   time.Time `json:"until"`
}

// crowdsecSettings tells CrowdSec what it must know, before it starts. If it
// runs already, it has to be restarted to read them.
func (d *Daemon) crowdsecSettings(c *config.Config) (restart bool) {
	if c.Package("crowdsec") == "" {
		return false
	}
	b, _ := json.Marshal(crowdsec.Settings{Community: c.CommunityMode(), Never: compile.Never(c)})
	changed, err := writeFile(crowdsec.SettingsFile, b)
	if err != nil {
		log.Print(err)
	}
	_, err = os.Readlink(filepath.Join(packages.RunDir, "crowdsec"))
	return changed && err == nil
}

// blocking sets up or removes the table with the blocked addresses. The list
// itself stays over a change of the configuration. Never a reason to undo one.
func (d *Daemon) blocking(c *config.Config) {
	if c.Package("crowdsec") == "" {
		d.blocks = nil
	}
	if err := nft(compile.Blocks(c, d.blocks.Nets())); err != nil {
		log.Printf("crowdsec: %v", err)
	}
}

// crowdsec keeps the blocked addresses as CrowdSec wants them.
func (d *Daemon) crowdsec(ctx context.Context, c *config.Config) {
	never := compile.Never(c)
	// Those we were told of by another start of CrowdSec may not count any more.
	key, full, last := "", time.Time{}, ""
	for {
		s := &CrowdSecStatus{State: "on", Noticed: []BlockedEntry{}}
		k := crowdsec.Key(crowdsec.RunDir)
		// Now and then everything anew, in case we missed something.
		all := k != key || time.Since(full) > time.Hour
		answer, err := []byte(nil), error(nil)
		if k != "" {
			answer, err = crowdsec.Ask(ctx, crowdsec.RunDir, k, all)
		}
		if k == "" || err != nil {
			s.State, s.Problem = "starting", crowdsec.Problem(crowdsec.RunDir)
			key = ""
			if err != nil && err.Error() != last && ctx.Err() == nil {
				log.Printf("crowdsec: %v", err)
			}
		}
		last = ""
		if err != nil {
			last = err.Error()
		}
		d.mu.Lock()
		if ctx.Err() != nil {
			d.mu.Unlock()
			return
		}
		if s.State != "on" {
			d.take([]byte("{}"), false, true, never) // what ends meanwhile, ends
		} else if !d.take(answer, all, key == "" && len(d.blocks) == 0, never) {
			key = "" // ask for everything again
		} else if all {
			key, full = k, time.Now()
		}
		s.fill(d.blocks, never)
		s.Refused = refused()
		d.guards = s
		d.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

// take merges an answer into the list, and tells nftables if it changed.
func (d *Daemon) take(answer []byte, all, quiet bool, never []netip.Prefix) (ok bool) {
	old := d.blocks
	now := crowdsec.Blocks{}
	if !all {
		for id, b := range old {
			now[id] = b
		}
	}
	changed, err := now.Merge(answer, time.Now())
	if err != nil {
		log.Printf("crowdsec: %v", err)
		return false
	}
	if !changed && !all {
		return true
	}
	was, is := old.Nets(), now.Nets()
	if !slices.Equal(was, is) {
		if err := nft(compile.BlocksUpdate(is)); err != nil {
			log.Printf("crowdsec: %v", err)
			return false
		}
	}
	d.blocks = now
	if quiet { // a restart: these are not news
		return true
	}
	for id, b := range now {
		if _, had := old[id]; !had && b.Local && !covered(never, b.Net) && !slices.Contains(was, b.Net) {
			d.news.add("info", "%s tried many ports and is blocked until %s", show(b.Net), b.Until.Local().Format("15:04"))
		}
	}
	return true
}

func covered(never []netip.Prefix, p netip.Prefix) bool {
	return slices.ContainsFunc(never, func(n netip.Prefix) bool { return n.Bits() <= p.Bits() && n.Contains(p.Addr()) })
}

func show(p netip.Prefix) string {
	if p.IsSingleIP() {
		return p.Addr().String()
	}
	return p.String()
}

func (s *CrowdSecStatus) fill(b crowdsec.Blocks, never []netip.Prefix) {
	for _, x := range b {
		switch {
		case covered(never, x.Net):
		case x.Local:
			s.Noticed = append(s.Noticed, BlockedEntry{show(x.Net), x.Reason, x.Until.UTC().Truncate(time.Second)})
		default:
			s.Community++
		}
	}
	slices.SortFunc(s.Noticed, func(a, b BlockedEntry) int {
		if c := b.Until.Compare(a.Until); c != 0 {
			return c
		}
		return strings.Compare(a.Address, b.Address)
	})
	s.Noticed = s.Noticed[:min(len(s.Noticed), 100)]
}

// refused is the counter of the table.
func refused() int64 {
	out, err := run("", "nft", "-j", "list", "counter", "inet", "thermopylae_blocks", "refused")
	if err != nil {
		return 0
	}
	var a struct {
		Nftables []struct {
			Counter struct {
				Packets int64 `json:"packets"`
			} `json:"counter"`
		} `json:"nftables"`
	}
	json.Unmarshal(out, &a)
	n := int64(0)
	for _, x := range a.Nftables {
		n += x.Counter.Packets
	}
	return n
}
