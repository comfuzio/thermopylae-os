package config

// Blocking by DNS: the router's DNS server gives no answer for the names in
// chosen lists, network by network. SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"fmt"
	"net/url"
	"slices"

	"github.com/comfuzio/thermopylae-os/internal/blocklists"
)

type Blocking struct {
	Lists []BlockList `json:"lists,omitempty"`
	// Allow always resolves, with every name below it, whatever the lists say.
	Allow []string `json:"allow,omitempty"`
	// Block is your own list: these names and every name below them.
	Block    []string          `json:"block,omitempty"`
	Networks []BlockingNetwork `json:"networks,omitempty"`
}

// BlockList is a well-known list, or one of your own from the internet.
type BlockList struct {
	Name   string `json:"name"`
	Preset string `json:"preset,omitempty"` // see package blocklists
	URL    string `json:"url,omitempty"`
}

// Source is where the list comes from.
func (l BlockList) Source() string {
	if p := blocklists.Find(l.Preset); p != nil {
		return p.URL
	}
	return l.URL
}

// BlockingNetwork turns blocking on for one network. Networks that are not
// named here get every answer.
type BlockingNetwork struct {
	Network string   `json:"network"`
	Lists   []string `json:"lists,omitempty"` // your own names in Block apply, too
	// Force sends every DNS question to the router, also those asked of other
	// servers, and stops DNS over TLS.
	Force bool `json:"force,omitempty"`
	// Bypass blocks the known services for encrypted DNS, by name and address,
	// so that browsers and apps cannot go around the router.
	Bypass bool `json:"block_bypass,omitempty"`
}

// BlockingFor returns the settings of a network, or nil.
func (c *Config) BlockingFor(network string) *BlockingNetwork {
	if b := c.DNS.Blocking; b != nil {
		for i := range b.Networks {
			if b.Networks[i].Network == network {
				return &b.Networks[i]
			}
		}
	}
	return nil
}

// BlockLists returns the lists that at least one network uses.
func (c *Config) BlockLists() []BlockList {
	var out []BlockList
	if b := c.DNS.Blocking; b != nil {
		for _, l := range b.Lists {
			if slices.ContainsFunc(b.Networks, func(n BlockingNetwork) bool { return slices.Contains(n.Lists, l.Name) }) {
				out = append(out, l)
			}
		}
	}
	return out
}

// Bypass tells whether a network blocks encrypted DNS.
func (c *Config) Bypass() bool {
	b := c.DNS.Blocking
	return b != nil && slices.ContainsFunc(b.Networks, func(n BlockingNetwork) bool { return n.Bypass })
}

func (c *Config) validateBlocking(nets map[string]bool) (errs []error) {
	b := c.DNS.Blocking
	if b == nil {
		return nil
	}
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf("DNS blocking: "+f, a...)) }
	known := map[string]bool{}
	for _, l := range b.Lists {
		if !labelRe.MatchString(l.Name) || known[l.Name] {
			bad("list name %q is not valid or already used", l.Name)
		}
		known[l.Name] = true
		switch {
		case l.Preset != "" && l.URL != "":
			bad("list %s: a list is either well known or comes from your own address, not both", l.Name)
		case l.Preset != "":
			if blocklists.Find(l.Preset) == nil {
				bad("list %s: there is no well-known list %q", l.Name, l.Preset)
			}
		default:
			u, err := url.Parse(l.URL)
			if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || len(l.URL) > 500 {
				bad("list %s: %q is not a web address (https://...)", l.Name, l.URL)
			}
		}
	}
	for what, names := range map[string][]string{"allowed": b.Allow, "blocked": b.Block} {
		if len(names) > 10000 {
			bad("more than 10000 %s names", what)
		}
		seen := map[string]bool{}
		for _, n := range names {
			if !blocklists.ValidName(n) || seen[n] {
				bad("%s name %q is not a domain in lower case, or there twice", what, n)
			}
			seen[n] = true
		}
	}
	on := map[string]bool{}
	for _, n := range b.Networks {
		if !nets[n.Network] || on[n.Network] {
			bad("network %q does not exist, or is there twice", n.Network)
		}
		on[n.Network] = true
		for i, l := range n.Lists {
			if !known[l] || slices.Contains(n.Lists[:i], l) {
				bad("network %s: list %q does not exist, or is there twice", n.Network, l)
			}
		}
	}
	return errs
}
