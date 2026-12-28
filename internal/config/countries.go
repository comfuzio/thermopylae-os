package config

import (
	"fmt"
	"slices"

	"github.com/comfuzio/thermopylae-os/internal/countries"
)

// CountryRule says from which countries something can be reached. One of the
// two lists has entries, or none for everyone.
type CountryRule struct {
	Only   []string `json:"only,omitempty"`   // codes such as GR
	Except []string `json:"except,omitempty"` // everyone but these
}

// Any tells whether there is something to check.
func (r CountryRule) Any() bool { return len(r.Only)+len(r.Except) > 0 }

// Countries are those that your networks cannot reach. From where your own
// services can be reached is part of each port forward and WireGuard server.
type Countries struct {
	Networks []NetworkCountries `json:"networks,omitempty"`
	Allow    []string           `json:"allow,omitempty"` // addresses and networks that are never refused
}

type NetworkCountries struct {
	Network string   `json:"network"`
	Block   []string `json:"block"`
}

// UsesCountries tells whether the router needs to know where addresses are.
func (c *Config) UsesCountries() bool { return len(c.CountryCodes()) > 0 }

// CountryCodes are all countries in use.
func (c *Config) CountryCodes() []string {
	var all []string
	for _, f := range c.Forwards {
		all = append(append(all, f.Countries.Only...), f.Countries.Except...)
	}
	for _, w := range c.WireGuard {
		all = append(append(all, w.Countries.Only...), w.Countries.Except...)
	}
	if c.Countries != nil {
		for _, n := range c.Countries.Networks {
			all = append(all, n.Block...)
		}
	}
	return countries.Sorted(all)
}

func (c *Config) validateCountries(nets map[string]bool) (errs []error) {
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf(f, a...)) }
	codes := func(what string, l []string) {
		for i, x := range l {
			if !countries.Known(x) {
				bad("%s: %q is not the code of a country, such as GR", what, x)
			} else if slices.Contains(l[:i], x) {
				bad("%s: country %s is there twice", what, x)
			}
		}
	}
	rule := func(what string, r CountryRule) {
		if len(r.Only) > 0 && len(r.Except) > 0 {
			bad("%s: choose either only some countries, or all except some", what)
		}
		codes(what, r.Only)
		codes(what, r.Except)
	}
	for i, f := range c.Forwards {
		rule(fmt.Sprintf("port forward %d", i+1), f.Countries)
	}
	for _, w := range c.WireGuard {
		rule("wireguard server "+w.Name, w.Countries)
	}
	if c.Countries == nil {
		return errs
	}
	seen := map[string]bool{}
	for _, n := range c.Countries.Networks {
		what := "countries for network " + n.Network
		if !nets[n.Network] || seen[n.Network] {
			bad("countries: network %q does not exist or is there twice", n.Network)
		}
		seen[n.Network] = true
		if len(n.Block) == 0 {
			bad("%s: no country is chosen", what)
		}
		codes(what, n.Block)
	}
	if len(c.Countries.Allow) > 200 {
		bad("countries: at most 200 addresses to never refuse")
	}
	for _, a := range c.Countries.Allow {
		if _, err := AllowEntry(a); err != nil {
			bad("countries: %v", err)
		}
	}
	return errs
}
