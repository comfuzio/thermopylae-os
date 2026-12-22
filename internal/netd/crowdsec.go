package netd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/compile"
	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/crowdsec"
	"github.com/comfuzio/thermopylae-os/internal/packages"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

// CrowdSec decides whom to block, and this file does it: CrowdSec has no right
// to touch the firewall. What it can block is limited in compile.Blocks.

const crowdsecUnit = "thermo-crowdsec.service"

// CrowdSecStatus is whom the router keeps out at the moment.
type CrowdSecStatus struct {
	State     string         `json:"state"` // starting, on
	Problem   string         `json:"problem,omitempty"`
	Noticed   []BlockedEntry `json:"noticed"`           // by this router, latest first, at most 100
	Community int            `json:"community"`         // addresses and networks from shared lists
	Refused   int64          `json:"refused"`           // packets since the last change of the configuration
	Console   string         `json:"console,omitempty"` // when the router joined the CrowdSec console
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
			d.take([]byte("{}"), false) // what ends meanwhile, ends
		} else if !d.take(answer, all) {
			key = "" // ask for everything again
		} else if all {
			key, full = k, time.Now()
		}
		s.fill(d.blocks, never)
		s.Refused = refused()
		s.Console = crowdsec.Console(crowdsec.RunDir)
		d.guards = s
		d.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-d.csWake:
		case <-time.After(5 * time.Second):
		}
	}
}

// take merges an answer into the list, and tells nftables if it changed.
func (d *Daemon) take(answer []byte, all bool) (ok bool) {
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
	if is := now.Nets(); !slices.Equal(old.Nets(), is) {
		if err := nft(compile.BlocksUpdate(is)); err != nil {
			log.Printf("crowdsec: %v", err)
			return false
		}
	}
	d.blocks = now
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

// crowdsecReady is the configuration, if CrowdSec runs.
func (d *Daemon) crowdsecReady() (*config.Config, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cfg == nil || d.cfg.Package("crowdsec") == "" || d.missing["crowdsec"] != "" {
		return nil, &rpc.Error{Text: "CrowdSec is not installed", Code: 409}
	}
	return d.cfg, nil
}

// wakeCrowdSec asks CrowdSec for its list now, not in a few seconds.
func (d *Daemon) wakeCrowdSec() {
	select {
	case d.csWake <- struct{}{}:
	default:
	}
}

// CrowdSecUnblock ends the block of an address or a network now. Who tries
// again is blocked again: to never block someone, there is the list in the
// configuration.
func (d *Daemon) CrowdSecUnblock(address string) error {
	if _, err := d.crowdsecReady(); err != nil {
		return err
	}
	p, err := config.AllowEntry(strings.TrimSpace(address))
	if err != nil {
		return &rpc.Error{Text: err.Error(), Code: 422}
	}
	if err := crowdsec.Lift(context.Background(), crowdsec.RunDir, p); err != nil {
		return &rpc.Error{Text: err.Error(), Code: 409}
	}
	d.news.add("info", "CrowdSec: %s is no longer blocked", show(p))
	d.wakeCrowdSec()
	return nil
}

// CrowdSecBlock blocks an address or a network for some hours, by hand. It is
// never reported to CrowdSec.
func (d *Daemon) CrowdSecBlock(address string, hours int) error {
	c, err := d.crowdsecReady()
	if err != nil {
		return err
	}
	if err := blockable(address, hours, compile.Never(c)); err != nil {
		return &rpc.Error{Text: err.Error(), Code: 422}
	}
	p, _ := config.AllowEntry(strings.TrimSpace(address))
	if err := crowdsec.Ban(context.Background(), crowdsec.RunDir, p, time.Duration(hours)*time.Hour, time.Now()); err != nil {
		return &rpc.Error{Text: err.Error(), Code: 409}
	}
	d.news.add("info", "CrowdSec: %s is blocked by hand for %d hours", show(p), hours)
	d.wakeCrowdSec()
	return nil
}

// blockable tells why this cannot be blocked by hand, or nil.
func blockable(address string, hours int, never []netip.Prefix) error {
	p, err := config.AllowEntry(strings.TrimSpace(address))
	if err != nil {
		return err
	}
	if hours < 1 || hours > 24*365 {
		return errors.New("a block lasts from 1 hour to 1 year")
	}
	if (p.Addr().Is4() && p.Bits() < 16) || (p.Addr().Is6() && p.Bits() < 32) {
		return fmt.Errorf("%s is too large: at most a /16, or a /32 for IPv6", p)
	}
	for _, n := range never {
		if n.Overlaps(p) {
			return fmt.Errorf("%s is never blocked: it is or holds one of your own networks, a gateway of a provider, a VPN server, or an address on your list of exceptions", show(p))
		}
	}
	return nil
}

var enrollKey = regexp.MustCompile(`^[A-Za-z0-9_-]{8,128}$`)

// CrowdSecEnroll joins the CrowdSec console with a key from there. CrowdSec
// restarts for it, and the console's lists come too from then on.
func (d *Daemon) CrowdSecEnroll(key string) error {
	c, err := d.crowdsecReady()
	if err != nil {
		return err
	}
	key = strings.TrimSpace(key)
	if !enrollKey.MatchString(key) {
		return &rpc.Error{Text: "this is not a key of the CrowdSec console", Code: 422}
	}
	if c.CommunityMode() == "off" {
		return &rpc.Error{Text: "turn on the shared list first: the console works through it", Code: 409}
	}
	// The answer to an earlier key stays: only one written from now on counts.
	since := time.Now()
	// Only for CrowdSec, and only until it has used it.
	defer os.Remove(crowdsec.EnrollFile)
	if err := os.WriteFile(crowdsec.EnrollFile, []byte(key), 0o640); err != nil {
		return err
	}
	if err := os.Chown(crowdsec.EnrollFile, 0, crowdsecGID); err != nil {
		return err
	}
	d.mu.Lock()
	d.guards = nil
	d.mu.Unlock()
	if err := service("restart", crowdsecUnit); err != nil {
		return err
	}
	for end := time.Now().Add(150 * time.Second); time.Now().Before(end); time.Sleep(time.Second) {
		switch a := crowdsec.EnrollAnswer(crowdsec.RunDir, since); a {
		case "":
		case "ok":
			d.news.add("info", "CrowdSec: the router joined the CrowdSec console")
			d.wakeCrowdSec()
			return nil
		default:
			return &rpc.Error{Text: a, Code: 409}
		}
	}
	return &rpc.Error{Text: "CrowdSec did not answer in time, please try again", Code: 504}
}

const crowdsecGID = 903 // see sysusers.d/thermopylae.conf
