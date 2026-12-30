package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
)

// VPN is a WireGuard tunnel to a provider. It is a path like a WAN, but traffic
// only uses it when a rule says so, and stops when the tunnel is down.
type VPN struct {
	Name         string       `json:"name"` // also the interface name
	Path         int          `json:"path"`
	Via          string       `json:"via,omitempty"` // WAN that carries the tunnel; empty: the best one
	Endpoint     string       `json:"endpoint"`      // host:port
	PublicKey    string       `json:"public_key"`    // the provider's
	PrivateKey   string       `json:"private_key"`
	PresharedKey string       `json:"preshared_key,omitempty"`
	Address      netip.Addr   `json:"address"`
	Address6     netip.Addr   `json:"address6,omitzero"` // without it, the tunnel carries no IPv6
	DNS          netip.Addr   `json:"dns,omitzero"`      // asked through the tunnel
	MTU          int          `json:"mtu,omitempty"`
	Check        []netip.Addr `json:"check,omitempty"`
}

// Hidden stands in for a secret wherever a configuration is shown. Sending it
// back keeps the secret the router already has.
const Hidden = "hidden"

// WithoutSecrets returns a copy that is safe to show.
func (c *Config) WithoutSecrets() *Config {
	out := *c
	out.WANs = append([]WAN(nil), c.WANs...)
	for i := range out.WANs {
		if out.WANs[i].Password != "" {
			out.WANs[i].Password = Hidden
		}
		if d := out.WANs[i].DHCP; d != nil && d.ClientID != "" {
			x := *d
			x.ClientID = Hidden
			out.WANs[i].DHCP = &x
		}
	}
	out.VPNs = append([]VPN(nil), c.VPNs...)
	for i := range out.VPNs {
		v := &out.VPNs[i]
		v.PrivateKey = Hidden
		if v.PresharedKey != "" {
			v.PresharedKey = Hidden
		}
	}
	out.hideAlertSecrets()
	out.hideDynDNSSecrets()
	out.hideTunnelToken()
	if c.Zabbix != nil {
		z := *c.Zabbix
		z.Key = Hidden
		out.Zabbix = &z
	}
	if c.Beszel != nil {
		b := *c.Beszel
		b.Token = Hidden
		out.Beszel = &b
	}
	out.WireGuard = nil
	for i := range c.WireGuard {
		out.WireGuard = append(out.WireGuard, c.WireGuard[i].withoutSecrets())
	}
	return &out
}

// takeSecrets replaces Hidden with what old has under the same name. The same
// server counts more than the order: a configuration that goes back to an
// earlier server needs the key that belonged to it.
func (c *Config) takeSecrets(old []*Config) {
	c.takeAlertSecrets(old)
	c.takeDynDNSSecrets(old)
	c.takeTunnelToken(old)
	c.Zabbix.takeKey(old)
	c.Beszel.takeToken(old)
	for i := range c.WANs {
		c.WANs[i].takePassword(old)
	}
	for i := range c.WireGuard {
		c.WireGuard[i].takeSecrets(old)
	}
	for i := range c.VPNs {
		v := &c.VPNs[i]
		if v.PrivateKey != Hidden && v.PresharedKey != Hidden {
			continue
		}
		var from *VPN
		for _, o := range old {
			if o == nil {
				continue
			}
			x := o.VPN(v.Name)
			if x != nil && x.PublicKey == v.PublicKey {
				from = x
				break
			}
			if from == nil {
				from = x
			}
		}
		if from == nil {
			continue // reported when the keys are checked
		}
		if v.PrivateKey == Hidden {
			v.PrivateKey = from.PrivateKey
		}
		if v.PresharedKey == Hidden {
			v.PresharedKey = from.PresharedKey
		}
	}
}

// Egress is any way out: a WAN or a VPN.
type Egress struct {
	Name  string // of a WAN or VPN
	Dev   string // interface
	Path  int
	Check []netip.Addr
}

func (c *Config) Egress() []Egress {
	var out []Egress
	for _, w := range c.WANs {
		out = append(out, Egress{w.ID(), w.Dev(), w.Path, w.Check})
	}
	for _, v := range c.VPNs {
		out = append(out, Egress{v.Name, v.Name, v.Path, v.Check})
	}
	return out
}

// Path is the path number of a WAN or VPN, or 0.
func (c *Config) Path(name string) int {
	for _, e := range c.Egress() {
		if e.Name == name {
			return e.Path
		}
	}
	return 0
}

func (c *Config) VPN(name string) *VPN {
	for i := range c.VPNs {
		if c.VPNs[i].Name == name {
			return &c.VPNs[i]
		}
	}
	return nil
}

func wgKey(s string) bool {
	b, err := base64.StdEncoding.DecodeString(s)
	return err == nil && len(b) == 32 && !strings.ContainsAny(s, "\r\n")
}

func (v *VPN) validate(c *Config) (errs []error) {
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf("VPN "+v.Name+": "+f, a...)) }
	if !portName.MatchString(v.Name) || reserved.MatchString(v.Name) {
		return []error{fmt.Errorf("VPN name %q is not valid: use up to 12 lower-case letters, digits, - or _", v.Name)}
	}
	for what, key := range map[string]string{"private": v.PrivateKey, "public": v.PublicKey, "preshared": v.PresharedKey} {
		switch {
		case what == "preshared" && key == "":
		case key == Hidden:
			bad("the %s key is hidden, and the router has none under this name", what)
		case !wgKey(key):
			bad("the %s key is not a WireGuard key", what)
		}
	}
	host, port, err := net.SplitHostPort(v.Endpoint)
	n, portErr := strconv.Atoi(port)
	ip, ipErr := netip.ParseAddr(host)
	if err != nil || portErr != nil || n < 1 || n > 65535 || (ipErr == nil && !ip.Is4()) || (ipErr != nil && !dnsName.MatchString(host)) {
		bad("the endpoint %q must look like vpn.example.com:51820 or 203.0.113.5:51820", v.Endpoint)
	}
	if !v.Address.Is4() {
		bad("an IPv4 address is needed")
	}
	if v.DNS.IsValid() && !v.DNS.Is4() {
		bad("the DNS server must be IPv4")
	}
	for _, a := range v.Check {
		if !a.Is4() {
			bad("check target %s is not IPv4", a)
		}
	}
	if v.MTU < 1280 || v.MTU > 9000 {
		bad("MTU must be between 1280 and 9000")
	}
	if v.Via != "" && (c.WAN(v.Via) == nil || c.WAN(v.Via).Service()) {
		bad("via must be a WAN for the internet, not %q", v.Via)
	}
	return errs
}

// ImportWireGuard reads a provider's .conf file. Notes tell what was left out.
func ImportWireGuard(name, conf string) (v VPN, notes []string, err error) {
	v = VPN{Name: name}
	section, peers, allowed := "", 0, map[string]bool{}
	for line := range strings.Lines(strings.TrimPrefix(conf, "\ufeff")) {
		line, _, _ = strings.Cut(line, "#")
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") {
			section = strings.ToLower(line)
			if section == "[peer]" {
				peers++
			}
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return v, nil, errors.New("this is not a WireGuard configuration")
		}
		key, value = strings.ToLower(strings.TrimSpace(key)), strings.TrimSpace(value)
		switch section + key {
		case "[interface]privatekey":
			v.PrivateKey = value
		case "[interface]address", "[interface]dns":
			for x := range strings.SplitSeq(value, ",") {
				x, _, _ = strings.Cut(strings.TrimSpace(x), "/")
				a, err := netip.ParseAddr(x)
				switch {
				case err == nil && key == "address" && a.Is6() && !v.Address6.IsValid():
					v.Address6 = a // kept only if the tunnel carries IPv6, see below
				case err != nil || !a.Is4():
					notes = append(notes, "not used: "+key+" "+x)
				case key == "address" && !v.Address.IsValid():
					v.Address = a
				case key == "dns" && !v.DNS.IsValid():
					v.DNS = a
				}
			}
		case "[interface]mtu":
			if v.MTU, err = strconv.Atoi(value); err != nil {
				return v, nil, errors.New("the MTU is not a number")
			}
		case "[peer]publickey":
			v.PublicKey = value
		case "[peer]presharedkey":
			v.PresharedKey = value
		case "[peer]endpoint":
			v.Endpoint = strings.ToLower(value)
		case "[peer]allowedips":
			for x := range strings.SplitSeq(value, ",") {
				allowed[strings.TrimSpace(x)] = true
			}
		case "[peer]persistentkeepalive": // the health check keeps the tunnel alive
		case "[interface]preup", "[interface]postup", "[interface]predown", "[interface]postdown":
			notes = append(notes, "ignored for your safety: "+key+" runs a command")
		default:
			notes = append(notes, "not used: "+key)
		}
	}
	if peers != 1 {
		return v, notes, fmt.Errorf("the file has %d [Peer] sections, exactly one is supported", peers)
	}
	if !allowed["0.0.0.0/0"] && !(allowed["0.0.0.0/1"] && allowed["128.0.0.0/1"]) {
		return v, notes, errors.New("this tunnel does not carry all internet traffic (AllowedIPs has no 0.0.0.0/0); linking private networks is not supported yet")
	}
	if v.Address6.IsValid() && !allowed["::/0"] && !allowed["::0/0"] && !(allowed["::/1"] && allowed["8000::/1"]) {
		notes = append(notes, "not used: address "+v.Address6.String()+", because the tunnel does not carry all IPv6 traffic")
		v.Address6 = netip.Addr{}
	}
	return v, notes, nil
}

// AddVPN puts a VPN into the configuration. One with the same name is replaced
// and keeps its path. If network is set, all its traffic uses only this VPN.
func (c *Config) AddVPN(v VPN, network string) error {
	if old := c.VPN(v.Name); old != nil {
		v.Path = old.Path
		if v.Via == "" {
			v.Via = old.Via
		}
		*old = v
	} else {
		used := map[int]bool{}
		for _, e := range c.Egress() {
			used[e.Path] = true
		}
		for v.Path = 1; used[v.Path]; v.Path++ {
		}
		c.VPNs = append(c.VPNs, v)
	}
	if network == "" {
		return nil
	}
	if c.Network(network) == nil {
		return fmt.Errorf("there is no network %q", network)
	}
	// First, so that no other rule sends some of it elsewhere.
	rules := []TrafficRule{{Network: network, Via: v.Name}}
	for _, r := range c.Rules {
		if r.whole() && r.Network == network && !r.Source.IsValid() {
			continue // replaced by the new one
		}
		rules = append(rules, r)
	}
	c.Rules = rules
	return nil
}

// whole tells whether a rule covers everything its devices do, so that their
// DNS questions belong to it, too.
func (r *TrafficRule) whole() bool {
	return !r.Dest.IsValid() && r.Protocol == "" && len(r.Ports) == 0
}

// DNSRules are the rules that decide where a device's DNS questions go. It is
// empty if none of them involves a VPN: then the router answers them all.
func (c *Config) DNSRules() []TrafficRule {
	var out []TrafficRule
	vpn := false
	for _, r := range c.Rules {
		if r.whole() {
			out = append(out, r)
			vpn = vpn || c.UsesVPN(r.Via)
		}
	}
	if !vpn {
		return nil
	}
	return out
}

// UsesVPN tells whether a rule target is a VPN or a group that contains one.
func (c *Config) UsesVPN(via string) bool {
	if c.VPN(via) != nil {
		return true
	}
	for _, g := range c.Groups {
		for _, m := range g.Members {
			if g.Name == via && c.VPN(m.WAN) != nil {
				return true
			}
		}
	}
	return false
}
