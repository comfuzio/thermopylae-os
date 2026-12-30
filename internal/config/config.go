// Package config defines the router configuration document and its rules.
// SPDX-License-Identifier: AGPL-3.0-or-later
package config

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/comfuzio/thermopylae-os/internal/dyndns"
	"github.com/comfuzio/thermopylae-os/internal/lists"
)

type Config struct {
	Version  int       `json:"version"`
	Hostname string    `json:"hostname"`
	Ports    []Port    `json:"ports"`
	Networks []Network `json:"networks"`
	WANs     []WAN     `json:"wans"`
	Through  []Through `json:"through,omitempty"`
	VPNs     []VPN     `json:"vpns,omitempty"`
	// WireGuard are the servers for your own devices, see wireguard.go.
	WireGuard WireGuards     `json:"wireguard,omitempty"`
	Groups    []Group        `json:"groups,omitempty"`
	Rules     []TrafficRule  `json:"rules,omitempty"`
	Lists     []List         `json:"lists,omitempty"`
	Forwards  []Forward      `json:"forwards,omitempty"`
	Firewall  []FirewallRule `json:"firewall,omitempty"`
	Countries *Countries     `json:"countries,omitempty"` // see countries.go
	DNS       DNS            `json:"dns,omitzero"`
	Alerts    Alerts         `json:"alerts,omitzero"`
	// DynDNS are names that follow the router's internet address, see dyndns.go.
	DynDNS []dyndns.Name `json:"dyndns,omitempty"`
	// Tunnel puts services on the internet through Cloudflare, see tunnel.go.
	Tunnel *Tunnel `json:"tunnel,omitempty"`

	Packages  []Package     `json:"packages,omitempty"` // see packages.go
	Tailscale *Tailscale    `json:"tailscale,omitempty"`
	NetBird   *NetBird      `json:"netbird,omitempty"`
	ZeroTier  []ZeroTierNet `json:"zerotier,omitempty"` // see zerotier.go
	CrowdSec  *CrowdSec     `json:"crowdsec,omitempty"`
	Suricata  *Suricata     `json:"suricata,omitempty"`
	Zabbix    *Zabbix       `json:"zabbix,omitempty"` // see zabbix.go
	Beszel    *Beszel       `json:"beszel,omitempty"` // see beszel.go

	Containers []Container `json:"containers,omitempty"` // see containers.go
	Disks      []Disk      `json:"disks,omitempty"`      // see disks.go
	GameCache  *GameCache  `json:"game_cache,omitempty"`
	// Controllers of access points and switches, see controllers.go.
	Controllers []Controller `json:"controllers,omitempty"`
	TFTP        *TFTP        `json:"tftp,omitempty"` // see tftp.go

	Updates Updates `json:"updates,omitzero"`
	// FastPath lets known connections skip the rules: on (default), off.
	FastPath string `json:"fast_path,omitempty"`
	// Terminal allows a shell in the web interface: on, off (default).
	Terminal string `json:"terminal,omitempty"`
	// StatisticsDays is how long the load and the traffic of devices are kept; 0 is 30.
	StatisticsDays int `json:"statistics_days,omitempty"`
}

// MaxStatisticsDays is the longest that statistics are kept.
const MaxStatisticsDays = 365

// KeepStatistics is for how many days statistics are kept.
func (c *Config) KeepStatistics() int { return cmp.Or(c.StatisticsDays, 30) }

// Updates of the router itself. Installing one, and restarting, is always up to
// the administrator.
type Updates struct {
	Check string `json:"check,omitempty"` // daily (default), never
}

// Port is one network interface, bound to its NIC by MAC address.
type Port struct {
	Name    string   `json:"name"`
	MAC     string   `json:"mac"`
	Role    string   `json:"role"`              // wan, lan, trunk, disabled
	Network string   `json:"network,omitempty"` // untagged network of a lan or trunk port
	Tagged  []string `json:"tagged,omitempty"`  // tagged networks of a trunk port
	MTU     int      `json:"mtu,omitempty"`
	Speed   int      `json:"speed,omitempty"` // Mbit/s, the only one it offers; 0 lets both sides agree
}

// Speeds are what a port can be told to use, in Mbit/s. What a card can really
// do is in the status.
var Speeds = []int{10, 100, 1000, 2500, 5000, 10000, 25000, 40000, 50000, 100000}

// Network is one VLAN with its gateway on the router.
type Network struct {
	Name       string       `json:"name"`
	VLAN       int          `json:"vlan"`
	Address    netip.Prefix `json:"address"` // gateway address, e.g. 10.0.10.1/24
	DHCP       *DHCP        `json:"dhcp,omitempty"`
	Management bool         `json:"management,omitempty"` // may reach SSH and the web interface
	IPv6       *NetIPv6     `json:"ipv6,omitempty"`       // see ipv6.go
	// Kind is empty for a VLAN, or "containers" for a bridge of its own, without
	// ports, for containers on the router: see containers.go.
	Kind string `json:"kind,omitempty"`
}

type DHCP struct {
	Start        netip.Addr `json:"start"`
	End          netip.Addr `json:"end"`
	LeaseSeconds int        `json:"lease_seconds,omitempty"`
	// TFTP is where devices find their files: "router", or the address of a server.
	TFTP string `json:"tftp,omitempty"`
	// Fixed are devices that always get the same address: see dhcp.go.
	Fixed []Fixed `json:"fixed,omitempty"`
}

// WAN is a path to the internet. Path is its mark and (plus 1000) its routing table.
type WAN struct {
	Port       string       `json:"port"`
	Name       string       `json:"name,omitempty"` // needed if its port has another WAN, too
	Path       int          `json:"path"`
	Addressing string       `json:"addressing"` // dhcp, static or pppoe
	Address    netip.Prefix `json:"address,omitzero"`
	Gateway    netip.Addr   `json:"gateway,omitzero"`
	Username   string       `json:"username,omitempty"` // for pppoe
	Password   string       `json:"password,omitempty"`
	VLAN       int          `json:"vlan,omitempty"`      // if the provider wants its traffic tagged
	Tier       int          `json:"tier,omitempty"`      // the lowest healthy tier is used
	Weight     int          `json:"weight,omitempty"`    // share within a tier
	Check      []netip.Addr `json:"check,omitempty"`     // pinged to see whether the path works
	DownKbit   int          `json:"down_kbit,omitempty"` // what the provider really delivers
	UpKbit     int          `json:"up_kbit,omitempty"`
	Queues     *Queues      `json:"queues,omitempty"` // smart queues, on by default with the speeds above
	IPv6       string       `json:"ipv6,omitempty"`   // "auto", "static", or empty for none
	// For static: what the provider assigned for good. See validateStatic6.
	Address6 netip.Prefix `json:"address6,omitzero"`
	Gateway6 netip.Addr   `json:"gateway6,omitzero"`
	Prefix6  netip.Prefix `json:"prefix6,omitzero"` // for the networks
	// Only makes this the provider's voice or TV service instead of the internet:
	// traffic to these addresses, and nothing else, uses it.
	Only []netip.Prefix `json:"only,omitempty"`
	// Domains are the provider's own names, such as those of its telephone service.
	// Only DNS servers behind this WAN are asked for them, never another one.
	Domains []string     `json:"domains,omitempty"`
	DNS     []netip.Addr `json:"dns,omitempty"`  // instead of the servers DHCP names
	PBit    int          `json:"pbit,omitempty"` // 802.1p priority of what we send, 0 to 7
	DHCP    *WANDHCP     `json:"dhcp,omitempty"`
	// TV names the networks that get this connection's TV streams (multicast):
	// a device there asks for a channel, and the router asks the provider.
	TV []string `json:"tv,omitempty"`
	// Subnets are IPv4 addresses that the provider sends here in addition to
	// Address: a subnet, or single ones as /32. The router counts what comes.
	Subnets []netip.Prefix `json:"subnets,omitempty"`
	// Outgoing says who goes out with one of these instead of Address.
	Outgoing []Outgoing `json:"outgoing,omitempty"`
}

// WANDHCP is what a provider's DHCP server may want to hear, or tells.
type WANDHCP struct {
	VendorClass string `json:"vendor_class,omitempty"` // option 60
	ClientID    string `json:"client_id,omitempty"`    // option 61, some providers use it as a login
	// Routes takes the service's addresses from the provider (options 121 and
	// 249), in addition to Only.
	Routes bool `json:"routes,omitempty"`
}

// Through passes a VLAN of the provider to your own ports as it is, for the
// provider's telephone or TV box. The router has no address in it. LAN and trunk
// ports carry it by its name, like a network.
type Through struct {
	Name string `json:"name"`
	Port string `json:"port"`           // the WAN port
	VLAN int    `json:"vlan"`           // the provider's number
	As   int    `json:"as,omitempty"`   // the number on your side, if it must be another one
	PBit int    `json:"pbit,omitempty"` // 802.1p priority of what we send, 0 to 7
}

// Group is a named choice of WANs and VPNs for traffic rules.
type Group struct {
	Name        string   `json:"name"`
	Members     []Member `json:"members"`
	WhenAllDown string   `json:"when_all_down,omitempty"` // block (default) or default
}

type Member struct {
	WAN    string `json:"wan"`
	Tier   int    `json:"tier,omitempty"`
	Weight int    `json:"weight,omitempty"`
}

// TrafficRule sends matching new connections to one WAN or group. First match wins.
type TrafficRule struct {
	Network  string       `json:"network,omitempty"`
	Source   netip.Prefix `json:"source,omitzero"`
	Dest     netip.Prefix `json:"dest,omitzero"`
	Protocol string       `json:"protocol,omitempty"`
	Ports    []string     `json:"ports,omitempty"` // "443" or "8000-8100"
	Via      string       `json:"via"`             // WAN port name or group name
}

// List is a named set of addresses: premade lists, your own entries, or both.
type List struct {
	Name    string   `json:"name"`
	Presets []string `json:"presets,omitempty"` // see package lists
	Entries []string `json:"entries,omitempty"` // "192.0.2.1" or "192.0.2.0/24"
}

type Forward struct {
	WAN      string     `json:"wan"`
	Protocol string     `json:"protocol"`
	Port     int        `json:"port"`
	To       netip.Addr `json:"to"`
	ToPort   int        `json:"to_port"`
	// From names the lists that may connect. Empty means everyone.
	From []string `json:"from,omitempty"`
	// Countries limits it further, by where a visitor is.
	Countries CountryRule `json:"countries,omitzero"`
	// Address is one of the WAN's Subnets. Without it, the WAN's own address.
	Address netip.Addr `json:"address,omitzero"`
}

// FirewallRule allows or blocks traffic between networks. Networks can reach
// the internet by default, but not each other.
type FirewallRule struct {
	From     string   `json:"from"` // network name or "any"
	To       string   `json:"to"`   // network name, "internet" or "any"
	Protocol string   `json:"protocol,omitempty"`
	Ports    []string `json:"ports,omitempty"`
	Action   string   `json:"action"` // accept or drop
	// ToLists limits the rule to destinations in one of these address lists.
	// Lists are IPv4, so such a rule does not match IPv6.
	ToLists []string `json:"to_lists,omitempty"`
}

type DNS struct {
	// TLSUpstreams are asked over DNS-over-TLS, as "address@name". Empty means
	// the router resolves names itself.
	TLSUpstreams []string `json:"tls_upstreams,omitempty"`
	// Blocking keeps the names of advertisers, trackers and the like from
	// devices, see blocking.go.
	Blocking *Blocking `json:"blocking,omitempty"`
	// Servers are your own, such as a Pi-hole, asked in plain text instead. They
	// are trusted: what they answer, or block, is not checked again.
	Servers []netip.Addr `json:"servers,omitempty"`
}

// EncryptedDNS is what the setup chooses: DNS4EU without filtering. Plain DNS is
// intercepted on many networks, and then fails the DNSSEC check.
var EncryptedDNS = []string{"86.54.11.100@unfiltered.joindns4.eu", "86.54.11.200@unfiltered.joindns4.eu"}

const DefaultGroup = "default"

// DefaultChecks are pinged when a WAN names no targets: DNS4EU and Quad9.
var DefaultChecks = []netip.Addr{netip.MustParseAddr("86.54.11.100"), netip.MustParseAddr("9.9.9.9")}

var (
	portName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,11}$`)
	labelRe  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,23}$`)
	hostRe   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	macRe    = regexp.MustCompile(`^([0-9a-f]{2}:){5}[0-9a-f]{2}$`)
	dnsName  = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?$`)
	reserved = regexp.MustCompile(`^(lo|br0|ifb.*|docker.*|podman.*|veth.*|tailscale.*|wt.*|zt.*|thm.*|tmp.*|ct-.*|wgs-.*|all|default)$`)
)

// Parse reads, fills in defaults and validates a configuration.
func Parse(data []byte) (*Config, error) { return ParseWith(data) }

// ParseWith also accepts Hidden in place of secrets that one of old has.
func ParseWith(data []byte, old ...*Config) (*Config, error) {
	if err := Exact(data); err != nil {
		return nil, err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	c := new(Config)
	if err := d.Decode(c); err != nil {
		return nil, fmt.Errorf("configuration: %w", err)
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("configuration: unexpected data after the document")
	}
	c.takeSecrets(old)
	c.makeKeys()
	c.defaults()
	return c, c.Validate()
}

// ParseStored reads a configuration that the router stored earlier. Ranges
// that collide (see ranges.go) do not stop it: those rules grow with new
// packages, and a configuration the router ran with must not leave it closed
// after an update. Everything else must still be valid.
func ParseStored(data []byte) (*Config, error) {
	c, err := Parse(data)
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		for _, e := range j.Unwrap() {
			if _, conflict := e.(Conflict); !conflict {
				return c, err
			}
		}
		return c, nil
	}
	return c, err
}

func (c *Config) JSON() []byte {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		panic(err) // plain data always marshals
	}
	return append(b, '\n')
}

func (c *Config) defaults() {
	if c.Hostname == "" {
		c.Hostname = "thermopylae"
	}
	for i := range c.Ports {
		c.Ports[i].MAC = strings.ToLower(c.Ports[i].MAC)
	}
	for i, m := range c.UnwatchedDevices() {
		c.Suricata.Except.Devices[i] = strings.ToLower(m)
	}
	for i := range c.Networks {
		if d := c.Networks[i].DHCP; d != nil && d.LeaseSeconds == 0 {
			d.LeaseSeconds = 43200
		}
	}
	for i := range c.WANs {
		w := &c.WANs[i]
		w.Tier, w.Weight = max(w.Tier, 1), max(w.Weight, 1)
		if len(w.Check) == 0 && !w.Service() { // the internet is not behind a voice service
			w.Check = DefaultChecks
		}
	}
	for i := range c.VPNs {
		v := &c.VPNs[i]
		if v.MTU == 0 {
			v.MTU = 1420
		}
		if len(v.Check) == 0 {
			v.Check = DefaultChecks
		}
	}
	c.containerDefaults()
	c.wireGuardDefaults()
	for i := range c.Groups {
		g := &c.Groups[i]
		if g.WhenAllDown == "" {
			g.WhenAllDown = "block"
		}
		for j := range g.Members {
			m := &g.Members[j]
			m.Tier, m.Weight = max(m.Tier, 1), max(m.Weight, 1)
		}
	}
}

func (c *Config) Port(name string) *Port {
	for i := range c.Ports {
		if c.Ports[i].Name == name {
			return &c.Ports[i]
		}
	}
	return nil
}

func (c *Config) Network(name string) *Network {
	for i := range c.Networks {
		if c.Networks[i].Name == name {
			return &c.Networks[i]
		}
	}
	return nil
}

func (c *Config) WAN(name string) *WAN {
	for i := range c.WANs {
		if c.WANs[i].ID() == name {
			return &c.WANs[i]
		}
	}
	return nil
}

// AllGroups returns the default group, built from every WAN, then the named ones.
func (c *Config) AllGroups() []Group {
	def := Group{Name: DefaultGroup, WhenAllDown: "keep"}
	for _, w := range c.WANs {
		if !w.Service() {
			def.Members = append(def.Members, Member{WAN: w.ID(), Tier: w.Tier, Weight: w.Weight})
		}
	}
	return append([]Group{def}, c.Groups...)
}

// Dev is the gateway interface of a network.
func (n *Network) Dev() string {
	if n.Containers() {
		return "ct-" + n.Name
	}
	return fmt.Sprintf("br0.%d", n.VLAN)
}

// Validate applies the rules of Phase 2, section 3.4, and reports every problem at once.
func (c *Config) Validate() error {
	var errs []error
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf(f, a...)) }
	if c.Version != 1 {
		bad("version must be 1")
	}
	if !hostRe.MatchString(c.Hostname) {
		bad("hostname %q is not valid", c.Hostname)
	}

	nets, vlans := map[string]bool{}, map[int]bool{}
	mgmt := false
	for _, n := range c.Networks {
		if !labelRe.MatchString(n.Name) || n.Name == "any" || n.Name == "internet" {
			bad("network name %q is not valid", n.Name)
		}
		if nets[n.Name] {
			bad("network %s exists twice", n.Name)
		}
		if n.Containers() {
			if n.VLAN != 0 {
				bad("network %s: a network for containers has no VLAN", n.Name)
			}
		} else if n.VLAN < 1 || n.VLAN > 4094 || vlans[n.VLAN] {
			bad("network %s: VLAN %d is out of range or used twice", n.Name, n.VLAN)
		} else {
			vlans[n.VLAN] = true
		}
		nets[n.Name] = true
		if !gateway(n.Address) {
			bad("network %s: %s is not a usable IPv4 gateway address", n.Name, n.Address)
			continue
		}
		if d := n.DHCP; d != nil {
			if !n.Address.Contains(d.Start) || !n.Address.Contains(d.End) || d.End.Less(d.Start) {
				bad("network %s: the DHCP range is not inside %s", n.Name, n.Address.Masked())
			} else if !n.Address.Addr().Less(d.Start) && !d.End.Less(n.Address.Addr()) {
				bad("network %s: the DHCP range contains the gateway address", n.Name)
			}
			if d.LeaseSeconds < 120 {
				bad("network %s: the DHCP lease time must be at least 120 seconds", n.Name)
			}
		}
	}

	carries := maps.Clone(nets) // what a LAN port can have
	for _, n := range c.Networks {
		if n.Containers() {
			delete(carries, n.Name) // only its containers are in it
		}
	}
	for _, x := range c.Through {
		if !labelRe.MatchString(x.Name) || x.Name == "any" || x.Name == "internet" || carries[x.Name] {
			bad("the name %q is not valid, or already used", x.Name)
		}
		if n := x.Inside(); n < 1 || n > 4094 || vlans[n] {
			bad("%s: VLAN %d is out of range, or one of your networks has it: set another one with \"as\"", x.Name, n)
		}
		carries[x.Name], vlans[x.Inside()] = true, true
	}

	ports, macs, carried := map[string]string{}, map[string]bool{}, map[string]bool{}
	for _, p := range c.Ports {
		if !portName.MatchString(p.Name) || reserved.MatchString(p.Name) {
			bad("port name %q is not valid", p.Name)
		}
		if _, dup := ports[p.Name]; dup {
			bad("port %s exists twice", p.Name)
		}
		ports[p.Name] = p.Role
		if !macRe.MatchString(p.MAC) || macs[p.MAC] {
			bad("port %s: MAC address %q is not valid or used twice", p.Name, p.MAC)
		}
		macs[p.MAC] = true
		if p.MTU != 0 && (p.MTU < 1280 || p.MTU > 9216) {
			bad("port %s: MTU must be between 1280 and 9216", p.Name)
		}
		if p.Speed != 0 && !slices.Contains(Speeds, p.Speed) {
			bad("port %s: the speed must be one of %v", p.Name, Speeds)
		}
		if p.Network != "" && !carries[p.Network] {
			bad("port %s: network %q does not exist", p.Name, p.Network)
		}
		on := map[string]bool{}
		for _, t := range p.Tagged {
			if !carries[t] {
				bad("port %s: network %q does not exist", p.Name, t)
			}
			if t == p.Network || on[t] {
				bad("port %s carries network %s twice", p.Name, t)
			}
			on[t] = true
		}
		switch p.Role {
		case "lan":
			if p.Network == "" || len(p.Tagged) > 0 {
				bad("port %s: a LAN port needs exactly one network, untagged", p.Name)
			}
		case "trunk":
			if len(p.Tagged) == 0 {
				bad("port %s: a trunk port needs at least one tagged network", p.Name)
			}
		case "wan", "disabled":
			if p.Network != "" || len(p.Tagged) > 0 {
				bad("port %s: a %s port cannot carry networks", p.Name, p.Role)
			}
		default:
			bad("port %s: unknown role %q", p.Name, p.Role)
		}
		if p.Role == "lan" || p.Role == "trunk" {
			for _, n := range append([]string{p.Network}, p.Tagged...) {
				carried[n] = true
			}
		}
	}
	for _, n := range c.Networks {
		mgmt = mgmt || (n.Management && carried[n.Name])
	}
	if !mgmt {
		bad("no LAN port carries a management network, so you would lock yourself out")
	}

	paths, withWAN := map[int]bool{}, map[string]bool{}
	type tag struct {
		port string
		vlan int
	}
	tags, inUse := map[tag]bool{}, map[string]bool{}
	take := func(port string, vlan int) bool {
		t := tag{port, vlan}
		ok := ports[port] == "wan" && !tags[t]
		tags[t], inUse[port] = true, true
		return ok
	}
	internet := false
	for _, w := range c.WANs {
		if !take(w.Port, w.VLAN) {
			bad("WAN %s: %s is not a port with the role wan, or something else uses its VLAN %d, too", w.ID(), w.Port, w.VLAN)
		}
		if _, dup := ports[w.Name]; dup || withWAN[w.ID()] || (w.Name != "" && (!portName.MatchString(w.Name) || reserved.MatchString(w.Name))) {
			bad("WAN %s: a port or another WAN has this name, or it is not valid. A second WAN on a port needs a name of its own", w.ID())
		}
		errs = append(errs, w.validateService(c)...)
		errs = append(errs, w.validateTV(c)...)
		internet = internet || !w.Service()
		withWAN[w.ID()] = true
		if w.Path < 1 || w.Path > 250 || paths[w.Path] {
			bad("WAN %s: path %d is out of range or used twice", w.ID(), w.Path)
		}
		paths[w.Path] = true
		if w.Weight > 100 || w.Tier > 100 || w.DownKbit < 0 || w.UpKbit < 0 || (w.DownKbit > 0) != (w.UpKbit > 0) || w.DownKbit > MaxKbit || w.UpKbit > MaxKbit {
			bad("WAN %s: weight, tier or line rates are not valid", w.ID())
		}
		errs = append(errs, w.validateQueues()...)
		for _, a := range w.Check {
			if !a.Is4() {
				bad("WAN %s: check target %s is not IPv4", w.ID(), a)
			}
		}
		if w.VLAN < 0 || w.VLAN > 4094 {
			bad("WAN %s: VLAN %d is out of range", w.ID(), w.VLAN)
		}
		if w.Addressing != "pppoe" && (w.Username != "" || w.Password != "") {
			bad("WAN %s: a user name and password are only for PPPoE", w.ID())
		}
		switch w.Addressing {
		case "pppoe":
			errs = append(errs, w.validateLogin()...)
		case "dhcp":
			if w.Address.IsValid() || w.Gateway.IsValid() {
				bad("WAN %s: DHCP and a fixed address exclude each other", w.ID())
			}
		case "static":
			if !w.Address.IsValid() || !w.Address.Addr().Is4() || !w.Gateway.Is4() || w.Gateway == w.Address.Addr() {
				bad("WAN %s: a fixed address needs an IPv4 address and gateway", w.ID())
			}
		default:
			bad("WAN %s: unknown addressing %q", w.ID(), w.Addressing)
		}
	}
	for _, x := range c.Through {
		if x.PBit < 0 || x.PBit > 7 {
			bad("%s: the priority must be between 0 and 7", x.Name)
		}
		if x.VLAN < 1 || x.VLAN > 4094 || !take(x.Port, x.VLAN) {
			bad("%s: %s is not a port with the role wan, or something else uses its VLAN %d, too", x.Name, x.Port, x.VLAN)
		}
	}
	for name, role := range ports {
		if role == "wan" && !inUse[name] {
			bad("port %s has the role wan but no WAN settings", name)
		}
	}
	if !internet {
		bad("at least one WAN for the internet is required")
	}
	errs = append(errs, c.validateIPv6()...)
	errs = append(errs, c.validateSubnets()...)
	errs = append(errs, c.validatePackages()...)
	errs = append(errs, c.validateContainers(nets)...)
	errs = append(errs, c.validateWireGuard()...)
	if !slices.Contains([]string{"", "on", "off"}, c.FastPath) {
		bad("fast_path must be on or off, not %q", c.FastPath)
	}
	if !slices.Contains([]string{"", "on", "off"}, c.Terminal) {
		bad("terminal must be on or off, not %q", c.Terminal)
	}
	if c.StatisticsDays < 0 || c.StatisticsDays > MaxStatisticsDays {
		bad("statistics_days must be 1 to %d", MaxStatisticsDays)
	}
	if !slices.Contains([]string{"", "daily", "never"}, c.Updates.Check) {
		bad("updates: check must be daily or never")
	}

	for i := range c.VPNs {
		v := &c.VPNs[i]
		errs = append(errs, v.validate(c)...)
		if _, dup := ports[v.Name]; dup || withWAN[v.Name] {
			bad("VPN %s: this name is already used", v.Name)
		}
		if v.Path < 1 || v.Path > 250 || paths[v.Path] {
			bad("VPN %s: path %d is out of range or used twice", v.Name, v.Path)
		}
		paths[v.Path], withWAN[v.Name] = true, true // from here on, a way out like any other
	}
	for _, x := range c.Conflicts() { // see ranges.go
		errs = append(errs, x)
	}

	via := map[string]bool{DefaultGroup: true}
	for w := range withWAN {
		via[w] = true
	}
	for _, g := range c.Groups {
		if !labelRe.MatchString(g.Name) || via[g.Name] {
			bad("group name %q is not valid or already used", g.Name)
		}
		via[g.Name] = true
		if len(g.Members) == 0 || (g.WhenAllDown != "block" && g.WhenAllDown != "default") {
			bad("group %s needs members, and when_all_down must be block or default", g.Name)
		}
		seen := map[string]bool{}
		for _, m := range g.Members {
			if !withWAN[m.WAN] || seen[m.WAN] || m.Weight > 100 {
				bad("group %s: member %q is not valid", g.Name, m.WAN)
			}
			seen[m.WAN] = true
		}
	}
	for i, r := range c.Rules {
		if !via[r.Via] {
			bad("traffic rule %d: %q is not a WAN, VPN or group", i+1, r.Via)
		}
		if r.Network != "" && !nets[r.Network] {
			bad("traffic rule %d: network %q does not exist", i+1, r.Network)
		}
		for _, p := range []netip.Prefix{r.Source, r.Dest} {
			if p.IsValid() && !p.Addr().Is4() {
				bad("traffic rule %d: %s is not IPv4", i+1, p)
			}
		}
		if err := match(r.Protocol, r.Ports); err != nil {
			bad("traffic rule %d: %w", i+1, err)
		}
	}
	known := map[string]bool{}
	for _, l := range c.Lists {
		if !labelRe.MatchString(l.Name) || known[l.Name] {
			bad("list name %q is not valid or already used", l.Name)
		}
		known[l.Name] = true
		if len(l.Presets)+len(l.Entries) == 0 {
			bad("list %s is empty", l.Name)
		}
		for _, p := range l.Presets {
			if lists.Find(p) == nil {
				bad("list %s: there is no premade list %q", l.Name, p)
			}
		}
		for _, s := range l.Entries {
			if p, err := lists.ParseEntry(s); err != nil {
				bad("list %s: %w", l.Name, err)
			} else if !p.Addr().Is4() || p.Bits() == 0 {
				bad("list %s: %s is not an IPv4 address or range", l.Name, s)
			}
		}
	}
	used := map[string]bool{}
	for i, f := range c.Forwards {
		key := fmt.Sprint(f.WAN, f.Address, f.Protocol, f.Port)
		if f.Address.IsValid() {
			if err := c.usable(c.WAN(f.WAN), f.Address); err != nil {
				bad("port forward %d: %w", i+1, err)
			}
		}
		if !withWAN[f.WAN] || used[key] || (f.Protocol != "tcp" && f.Protocol != "udp") || !port(f.Port) || !port(f.ToPort) {
			bad("port forward %d: WAN, protocol or port is not valid, or the port is used twice", i+1)
		}
		used[key] = true
		for _, l := range f.From {
			if !known[l] {
				bad("port forward %d: list %q does not exist", i+1, l)
			}
		}
		inside := false
		for _, n := range c.Networks {
			inside = inside || (n.Address.IsValid() && n.Address.Contains(f.To) && n.Address.Addr() != f.To)
		}
		if !inside {
			bad("port forward %d: %s is not a device in one of your networks", i+1, f.To)
		}
	}
	for i, r := range c.Firewall {
		if (r.From != "any" && !nets[r.From]) || (r.To != "any" && r.To != "internet" && !nets[r.To]) || (r.Action != "accept" && r.Action != "drop") {
			bad("firewall rule %d: from, to or action is not valid", i+1)
		}
		if err := match(r.Protocol, r.Ports); err != nil {
			bad("firewall rule %d: %w", i+1, err)
		}
		for _, l := range r.ToLists {
			if !known[l] {
				bad("firewall rule %d: list %q does not exist", i+1, l)
			}
		}
	}
	for _, u := range c.DNS.TLSUpstreams {
		addr, name, ok := strings.Cut(u, "@")
		a, err := netip.ParseAddr(addr)
		_, ip := netip.ParseAddr(name)
		// Without a dot it is a name that was not finished, and OpenSSL refuses one letter.
		if !ok || err != nil || a.Zone() != "" || !dnsName.MatchString(name) || !strings.Contains(name, ".") || ip == nil {
			bad("DNS upstream %q must look like 9.9.9.9@dns.quad9.net", u)
		}
	}
	if len(c.DNS.Servers) > 0 && len(c.DNS.TLSUpstreams) > 0 {
		bad("DNS: choose either your own servers or encrypted ones, or some names would pass by your own")
	}
	if len(c.DNS.Servers) > 4 {
		bad("DNS: at most 4 servers of your own")
	}
	for i, a := range c.DNS.Servers {
		own := slices.ContainsFunc(c.Networks, func(n Network) bool { return n.Address.Addr() == a })
		for _, w := range c.WANs {
			own = own || w.Address.IsValid() && w.Address.Addr() == a
		}
		switch {
		case !a.Is4() || !a.IsGlobalUnicast() || a.As4()[0] == 0 || a.As4()[0] >= 240:
			bad("DNS server %s must be the IPv4 address of a server", a)
		case own:
			bad("DNS server %s is this router itself, which would ask itself forever", a)
		case slices.Contains(c.DNS.Servers[:i], a):
			bad("DNS server %s is there twice", a)
		}
	}
	errs = append(errs, c.validateAlerts()...)
	errs = append(errs, c.validateDynDNS()...)
	errs = append(errs, c.validateTunnel()...)
	errs = append(errs, c.validateBlocking(nets)...)
	errs = append(errs, c.validateCountries(nets)...)
	errs = append(errs, c.validateDisks()...)
	errs = append(errs, c.validateGameCache()...)
	errs = append(errs, c.validateControllers()...)
	errs = append(errs, c.validateTFTP()...)
	errs = append(errs, c.validateFixed()...)
	return errors.Join(errs...)
}

func gateway(p netip.Prefix) bool {
	if !p.IsValid() || !p.Addr().Is4() || p.Bits() < 8 || p.Bits() > 30 {
		return false
	}
	a := p.Addr()
	return a != p.Masked().Addr() && p.Contains(a.Next()) && a.IsGlobalUnicast()
}

func port(n int) bool { return n >= 1 && n <= 65535 }

// PortRange parses "443" or "8000-8100".
func PortRange(s string) (lo, hi int, err error) {
	a, b, two := strings.Cut(s, "-")
	if !two {
		b = a
	}
	lo, e1 := strconv.Atoi(a)
	hi, e2 := strconv.Atoi(b)
	if e1 != nil || e2 != nil || !port(lo) || !port(hi) || hi < lo {
		return 0, 0, fmt.Errorf("port %q is not valid", s)
	}
	return lo, hi, nil
}

func match(proto string, ports []string) error {
	switch proto {
	case "tcp", "udp":
	case "", "icmp":
		if len(ports) > 0 {
			return errors.New("ports need the protocol tcp or udp")
		}
	default:
		return fmt.Errorf("unknown protocol %q", proto)
	}
	for _, p := range ports {
		if _, _, err := PortRange(p); err != nil {
			return err
		}
	}
	return nil
}
