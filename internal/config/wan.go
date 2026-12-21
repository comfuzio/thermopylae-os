package config

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ID is the name rules, groups and forwards use for a WAN: its own, or its port's.
func (w *WAN) ID() string {
	if w.Name != "" {
		return w.Name
	}
	return w.Port
}

// Inside is the VLAN on the router's own bridge and on trunk ports.
func (t *Through) Inside() int {
	if t.As != 0 {
		return t.As
	}
	return t.VLAN
}

// Dev is the interface that connects the provider's VLAN to the bridge.
func (t *Through) Dev() string { return fmt.Sprintf("thru.%d", t.Inside()) }

// InsideVLAN is the VLAN of whatever a LAN port can carry, or 0.
func (c *Config) InsideVLAN(name string) int {
	if n := c.Network(name); n != nil {
		return n.VLAN
	}
	for _, t := range c.Through {
		if t.Name == name {
			return t.Inside()
		}
	}
	return 0
}

// WANsOn returns the WANs that share a port.
func (c *Config) WANsOn(port string) (on []WAN) {
	for _, w := range c.WANs {
		if w.Port == port {
			on = append(on, w)
		}
	}
	return on
}

func (w *WAN) validateOnly(c *Config) (errs []error) {
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf("WAN "+w.ID()+": "+f, a...)) }
	for _, p := range w.Only {
		if !p.IsValid() || !p.Addr().Is4() || p.Bits() == 0 {
			bad("only: %s is not an IPv4 range", p)
			continue
		}
		for _, n := range c.Networks {
			if n.Address.IsValid() && n.Address.Overlaps(p) {
				bad("only: %s overlaps your network %s", p, n.Name)
			}
		}
	}
	if len(w.Only) > 0 && w.IPv6 != "" {
		bad("IPv6 is only for internet connections, not for a service of the provider")
	}
	return errs
}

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
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf("WAN "+w.ID()+": "+f, a...)) }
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
			if x.ID() == w.ID() {
				score++
			}
			if score > best {
				best, w.Password = score, x.Password
			}
		}
	}
}
