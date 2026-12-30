package config

// Beszel, an optional package: an agent that tells a Beszel hub how busy the
// router is. SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
)

type Beszel struct {
	Hub string `json:"hub"` // https://name, or http://address:8090 inside your networks
	// Key is the hub's public key: only the hub that has its other half gets
	// an answer.
	Key string `json:"key"`
	// Token tells the hub which system this is. It goes to the hub.
	Token string `json:"token"`
}

var (
	beszelKey   = regexp.MustCompile(`^ssh-ed25519 [A-Za-z0-9+/]{68}$`)
	beszelToken = regexp.MustCompile(`^[0-9A-Za-z._-]{8,128}$`)
	beszelPath  = regexp.MustCompile(`^(/[0-9A-Za-z._~-]+)*/?$`)
	cgnat       = netip.MustParsePrefix("100.64.0.0/10") // also Tailscale and NetBird
)

// takeToken restores a hidden token, for the same hub only: with another one,
// it would be handed to a stranger.
func (b *Beszel) takeToken(old []*Config) {
	if b == nil || b.Token != Hidden {
		return
	}
	for _, o := range old {
		if o != nil && o.Beszel != nil && o.Beszel.Hub == b.Hub && o.Beszel.Token != "" && o.Beszel.Token != Hidden {
			b.Token = o.Beszel.Token
			return
		}
	}
}

func (c *Config) validateBeszel(installed bool) (errs []error) {
	b := c.Beszel
	if b == nil {
		return nil
	}
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf("beszel: "+f, a...)) }
	if !installed {
		bad("the package is not installed")
	}
	if why := beszelHub(b.Hub); why != "" {
		bad("%s", why)
	}
	if !beszelKey.MatchString(b.Key) {
		bad("key must be the public key that the hub shows: ssh-ed25519 and 68 characters")
	}
	switch {
	case b.Token == Hidden:
		bad("the token is hidden, and the router has none for this hub: enter it again")
	case !beszelToken.MatchString(b.Token):
		bad("token must be the one that the hub shows, 8 to 128 letters, digits and . _ -")
	}
	return errs
}

// beszelHub tells what is wrong with the address of the hub.
func beszelHub(s string) string {
	const form = "hub must be an address such as https://beszel.example.org or http://10.0.10.5:8090"
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || !beszelPath.MatchString(u.Path) {
		return form
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return form
		}
	}
	a, err := netip.ParseAddr(u.Hostname())
	switch {
	case err != nil && !dnsName.MatchString(u.Hostname()):
		return form
	case err == nil && (!a.Is4() || !a.IsGlobalUnicast()):
		return form
	case err == nil && u.Scheme == "http" && !a.IsPrivate() && !cgnat.Contains(a):
		return "across the internet, the hub needs https: with http, anybody on the way could read the token"
	}
	return ""
}
