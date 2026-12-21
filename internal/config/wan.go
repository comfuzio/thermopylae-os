package config

import (
	"fmt"
	"net/netip"
	"regexp"
	"slices"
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

// Service tells whether this is a service of the provider, not the internet.
func (w *WAN) Service() bool { return len(w.Only) > 0 || w.DHCP != nil && w.DHCP.Routes }

// Usable tells whether a provider may name this range as part of its service. It
// must not take over the internet or your networks.
func (c *Config) Usable(p netip.Prefix) bool {
	if !p.IsValid() || !p.Addr().Is4() || p.Bits() < 8 || p.Addr().IsLoopback() || p.Addr().IsMulticast() {
		return false
	}
	for _, n := range c.Networks {
		if n.Address.IsValid() && n.Address.Overlaps(p) {
			return false
		}
	}
	return true
}

var option = regexp.MustCompile(`^[ -~]{1,200}$`)

func (w *WAN) validateService(c *Config) (errs []error) {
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
	if w.PBit < 0 || w.PBit > 7 || (w.PBit > 0 && w.VLAN == 0) {
		bad("the priority must be between 0 and 7, and needs a VLAN")
	}
	if d := w.DHCP; d != nil {
		if w.Addressing != "dhcp" {
			bad("DHCP options are only for DHCP")
		}
		for what, s := range map[string]string{"vendor class": d.VendorClass, "client ID": d.ClientID} {
			if s != "" && !option.MatchString(s) {
				bad("the %s must be plain text, up to 200 characters", what)
			}
		}
		if d.ClientID == Hidden {
			bad("the client ID is hidden, and the router has none for this connection")
		}
	}
	if len(w.Domains) > 0 && !w.Service() {
		bad("domains are only for a service of the provider")
	}
	if len(w.DNS) > 0 && len(w.Domains) == 0 {
		bad("DNS servers need the domains they are for")
	}
	if len(w.Domains) > 0 && len(w.DNS) == 0 && w.Addressing != "dhcp" {
		bad("without DHCP, the domains need a DNS server in \"dns\"")
	}
	for i, x := range w.Domains {
		if !dnsName.MatchString(x) || !strings.Contains(x, ".") || strings.Contains(x, "..") {
			bad("%q is not a domain", x)
		}
		for _, o := range c.WANs {
			for j, y := range o.Domains {
				if x == y && (o.ID() != w.ID() || i != j) {
					bad("the domain %s is there twice", x)
				}
			}
		}
	}
	for _, a := range w.DNS {
		if !a.Is4() || a.IsLoopback() || a.IsUnspecified() || a.IsMulticast() {
			bad("the DNS server %s is not a usable IPv4 address", a)
		}
	}
	if w.Service() && w.IPv6 != "" {
		bad("IPv6 is only for internet connections, not for a service of the provider")
	}
	return errs
}

// TVWAN is the connection whose TV streams go to your networks, or nil.
func (c *Config) TVWAN() *WAN {
	for i := range c.WANs {
		if len(c.WANs[i].TV) > 0 {
			return &c.WANs[i]
		}
	}
	return nil
}

func (w *WAN) validateTV(c *Config) (errs []error) {
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf("WAN "+w.ID()+": "+f, a...)) }
	if len(w.TV) == 0 {
		return nil
	}
	if t := c.TVWAN(); t.ID() != w.ID() {
		bad("TV can come from one connection only, and %s has it", t.ID())
	}
	if len(w.TV) > 30 {
		bad("TV can go to 30 networks at most")
	}
	for i, n := range w.TV {
		if c.Network(n) == nil {
			bad("tv: there is no network %q", n)
		}
		if slices.Contains(w.TV[:i], n) {
			bad("tv: %s is there twice", n)
		}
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
	hidden := w.DHCP != nil && w.DHCP.ClientID == Hidden
	for _, o := range old { // like the password, from the same name or path
		if o == nil || !hidden {
			continue
		}
		for _, x := range o.WANs {
			if (x.ID() == w.ID() || x.Path == w.Path) && x.DHCP != nil && x.DHCP.ClientID != "" && x.DHCP.ClientID != Hidden {
				w.DHCP.ClientID, hidden = x.DHCP.ClientID, false
				break
			}
		}
	}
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

// Queues are the smart queues of a WAN (CAKE): they keep the waiting in the
// router, where calls and games can skip it, instead of in the provider's box.
type Queues struct {
	Off  bool   `json:"off,omitempty"`  // keep the speeds, but do not shape
	Link string `json:"link,omitempty"` // what the line is: ethernet (default), docsis, vdsl or adsl
}

// MaxKbit is the fastest line smart queues are for: 40 Gbit/s.
const MaxKbit = 40_000_000

// Links are the kinds of line, and the bytes each adds to a packet on the wire.
var Links = map[string]int{
	"ethernet": 38, // fibre and Ethernet: header, check sum, preamble and gap
	"docsis":   18, // cable: what the cable modem counts
	"vdsl":     22, // VDSL2 (PTM): header, check sum and PTM
	"adsl":     32, // ADSL (ATM, LLC/SNAP): header, check sum and AAL5, in 53-byte cells
}

// Shaped tells whether this WAN has smart queues.
func (w *WAN) Shaped() bool { return w.UpKbit > 0 && (w.Queues == nil || !w.Queues.Off) }

// Link is the kind of line.
func (w *WAN) Link() string {
	if w.Queues == nil || w.Queues.Link == "" {
		return "ethernet"
	}
	return w.Queues.Link
}

// Overhead is how many bytes the line adds to every IP packet: those of the
// kind of line, PPPoE and the VLAN tag.
func (w *WAN) Overhead() int {
	n := Links[w.Link()]
	if w.Addressing == "pppoe" {
		n += 8
	}
	if w.VLAN > 0 {
		n += 4
	}
	return n
}

func (w *WAN) validateQueues() (errs []error) {
	q := w.Queues
	if q == nil {
		return nil
	}
	if _, ok := Links[q.Link]; q.Link != "" && !ok {
		errs = append(errs, fmt.Errorf("WAN %s: the line must be ethernet, docsis, vdsl or adsl", w.ID()))
	}
	if !q.Off && w.UpKbit == 0 {
		errs = append(errs, fmt.Errorf("WAN %s: smart queues need the download and upload speeds", w.ID()))
	}
	return errs
}
