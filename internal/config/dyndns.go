package config

// Names on the internet that follow the router's address, see internal/dyndns.
// SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"fmt"
	"slices"

	"github.com/comfuzio/thermopylae-os/internal/dyndns"
)

// MaxDynDNS is how many names the router keeps up to date.
const MaxDynDNS = 20

func (c *Config) validateDynDNS() (errs []error) {
	if len(c.DynDNS) > MaxDynDNS {
		errs = append(errs, fmt.Errorf("dynamic DNS: at most %d names", MaxDynDNS))
	}
	seen := map[string]bool{}
	for _, n := range c.DynDNS {
		bad := func(f string, x ...any) { errs = append(errs, fmt.Errorf("dynamic DNS "+n.Host+": "+f, x...)) }
		if seen[n.Host] {
			bad("the name is there twice")
		}
		seen[n.Host] = true
		if n.Password == Hidden || n.URL == Hidden {
			bad("the password, token or address of the service is not known: enter it again")
			continue
		}
		if err := n.Check(); err != nil {
			bad("%v", err)
		}
		if n.WAN != "" && !slices.ContainsFunc(c.WANs, func(w WAN) bool { return w.ID() == n.WAN && !w.Service() }) {
			bad("%q is not an internet connection", n.WAN)
		}
	}
	return errs
}

func (c *Config) hideDynDNSSecrets() {
	c.DynDNS = slices.Clone(c.DynDNS)
	for i := range c.DynDNS {
		for _, s := range []*string{&c.DynDNS[i].Password, &c.DynDNS[i].URL} {
			if *s != "" {
				*s = Hidden
			}
		}
	}
}

// takeDynDNSSecrets restores hidden secrets. A password goes back only to the
// service and user it was entered for; at a service of one's own, only to the
// same address. The same name counts most: two names may have a key each.
func (c *Config) takeDynDNSSecrets(old []*Config) {
	for i := range c.DynDNS {
		n := &c.DynDNS[i]
		if n.Password != Hidden && n.URL != Hidden {
			continue
		}
		var from *dyndns.Name
		for _, o := range old {
			if o == nil {
				continue
			}
			for j := range o.DynDNS {
				x := &o.DynDNS[j]
				if x.Provider != n.Provider || x.User != n.User || x.Password == Hidden || x.URL == Hidden || n.URL != Hidden && n.URL != x.URL {
					continue
				}
				if from == nil || x.Host == n.Host && from.Host != n.Host {
					from = x
				}
			}
		}
		if from == nil {
			continue
		}
		if n.Password == Hidden {
			n.Password = from.Password
		}
		if n.URL == Hidden {
			n.URL = from.URL
		}
	}
}

// DynDNSHost is a name that leads to one of these connections, or "". on says
// which connections count.
func (c *Config) DynDNSHost(on func(wan string) bool) string {
	for _, n := range c.DynDNS {
		if n.Host[0] == '*' {
			continue
		}
		if n.WAN != "" && on(n.WAN) || n.WAN == "" && !slices.ContainsFunc(c.WANs, func(w WAN) bool { return !w.Service() && !on(w.ID()) }) {
			return n.Host
		}
	}
	return ""
}
