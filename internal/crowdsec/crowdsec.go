// Package crowdsec runs the optional package of the same name, and reads from
// it whom to block. CrowdSec itself has no rights: it reads the log and keeps
// a list. thermo-netd asks for that list and does the blocking.
// SPDX-License-Identifier: AGPL-3.0-or-later
package crowdsec

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	SettingsFile = "/run/thermopylae/crowdsec.json" // written by thermo-netd, read by Run
	RunDir       = "/run/crowdsec"                  // the socket, the key for it, and why it does not start
	// LogPrefix marks refused connections from the internet in the kernel's log.
	LogPrefix = "thermo-refused: "
)

// Settings is what CrowdSec has to know of the router's configuration.
type Settings struct {
	Community string         `json:"community"` // off, receive, share
	Never     []netip.Prefix `json:"never"`     // whom it must not report
}

// Block is one address that CrowdSec wants blocked.
type Block struct {
	Net    netip.Prefix
	Reason string
	Until  time.Time
	Local  bool // noticed by this router, or blocked on it by hand; not from a shared list
}

// Blocks is CrowdSec's list, by the number it gives to each decision.
type Blocks map[int64]Block

type decision struct {
	ID       int64  `json:"id"`
	Duration string `json:"duration"`
	Origin   string `json:"origin"`
	Scenario string `json:"scenario"`
	Scope    string `json:"scope"`
	Type     string `json:"type"`
	Value    string `json:"value"`
}

func (x decision) block(now time.Time) (Block, bool) {
	if !strings.EqualFold(x.Type, "ban") {
		return Block{}, false
	}
	var p netip.Prefix
	var err error
	switch strings.ToLower(x.Scope) {
	case "ip":
		var a netip.Addr
		if a, err = netip.ParseAddr(x.Value); err == nil {
			a = a.Unmap().WithZone("")
			p = netip.PrefixFrom(a, a.BitLen())
		}
	case "range":
		p, err = netip.ParsePrefix(x.Value)
		p = p.Masked()
	default: // countries and networks of providers: we do not know their addresses
		return Block{}, false
	}
	left, e := time.ParseDuration(x.Duration)
	// Nobody blocks a large part of the internet by intention.
	if err != nil || e != nil || left <= 0 || (p.Addr().Is4() && p.Bits() < 8) || (p.Addr().Is6() && p.Bits() < 16) {
		return Block{}, false
	}
	return Block{Net: p, Reason: x.Scenario, Until: now.Add(left), Local: x.Origin == "crowdsec" || x.Origin == "cscli" || x.Scenario == Manual}, true
}

// Merge takes an answer of CrowdSec into the list: everything, or what is new.
// It also drops what has ended, and tells whether anything changed.
func (b Blocks) Merge(answer []byte, now time.Time) (changed bool, err error) {
	var a struct{ New, Deleted []decision }
	if err := json.Unmarshal(answer, &a); err != nil {
		return false, err
	}
	for _, x := range a.Deleted {
		if _, ok := b[x.ID]; ok {
			delete(b, x.ID)
			changed = true
		}
	}
	for _, x := range a.New {
		if n, ok := x.block(now); ok {
			_, had := b[x.ID]
			b[x.ID] = n
			changed = changed || !had
		}
	}
	for id, x := range b {
		if !x.Until.After(now) {
			delete(b, id)
			changed = true
		}
	}
	return changed, nil
}

// Nets lists every address once, in order.
func (b Blocks) Nets() []netip.Prefix {
	out := make([]netip.Prefix, 0, len(b))
	for _, x := range b {
		out = append(out, x.Net)
	}
	slices.SortFunc(out, netip.Prefix.Compare)
	return slices.Compact(out)
}

// Key is what the router identifies itself with. There is a new one at every
// start of CrowdSec, so it also tells one start from another.
func Key(dir string) string {
	b, _ := os.ReadFile(filepath.Join(dir, "key"))
	return string(b)
}

// Problem is why CrowdSec does not start, or "".
func Problem(dir string) string {
	b, _ := os.ReadFile(filepath.Join(dir, "problem"))
	return strings.TrimSpace(string(b))
}

// Ask gets the decisions: all of them, or what changed since the last time.
func Ask(ctx context.Context, dir, key string, all bool) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	c := http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "unix", filepath.Join(dir, "lapi.sock"))
	}}}
	q, err := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("http://localhost/v1/decisions/stream?startup=%t", all), nil)
	if err != nil {
		return nil, err
	}
	q.Header.Set("X-Api-Key", key)
	q.Header.Set("User-Agent", "thermo-netd/1")
	r, err := c.Do(q)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("CrowdSec answered: %s", r.Status)
	}
	const most = 64 << 20
	b, err := io.ReadAll(io.LimitReader(r.Body, most))
	if err == nil && len(b) == most {
		err = errors.New("CrowdSec's list is too long")
	}
	return b, err
}
