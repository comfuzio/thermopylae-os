package config

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// VLANDev is the interface for the tagged traffic of the WAN with this path. Port
// names have no dot, so it cannot collide with one.
func VLANDev(path string) string { return "isp." + path }

// Base is the Ethernet interface a WAN uses: its port, or a VLAN on it.
func (w *WAN) Base() string {
	if w.VLAN > 0 {
		return VLANDev(fmt.Sprint(w.Path))
	}
	return w.Port
}

// Dev is the interface that has the WAN's address.
func (w *WAN) Dev() string {
	if w.Addressing == "pppoe" {
		return fmt.Sprintf("ppp.%d", w.Path)
	}
	return w.Base()
}

func (w *WAN) validateLogin() (errs []error) {
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf("WAN "+w.Port+": "+f, a...)) }
	if w.Address.IsValid() || w.Gateway.IsValid() {
		bad("PPPoE and a fixed address exclude each other")
	}
	for what, s := range map[string]string{"user name": w.Username, "password": w.Password} {
		switch {
		case s == "":
			bad("PPPoE needs a %s", what)
		case len(s) > 200 || !utf8.ValidString(s) || strings.ContainsFunc(s, unicode.IsControl):
			bad("the %s is too long or contains characters that cannot be typed", what)
		}
	}
	if w.Password == Hidden {
		bad("the password is hidden, and the router has none for this connection")
	}
	return errs
}

// takePassword replaces Hidden with the password that old has for this
// connection. The same user name counts most, then the same path: a port can
// get a new name.
func (w *WAN) takePassword(old []*Config) {
	if w.Password != Hidden {
		return
	}
	best := 0
	for _, o := range old {
		if o == nil {
			continue
		}
		for _, x := range o.WANs {
			score := 0
			if x.Password == "" || x.Password == Hidden {
				continue
			}
			if x.Username == w.Username {
				score += 4
			}
			if x.Path == w.Path {
				score += 2
			}
			if x.Port == w.Port {
				score++
			}
			if score > best {
				best, w.Password = score, x.Password
			}
		}
	}
}
