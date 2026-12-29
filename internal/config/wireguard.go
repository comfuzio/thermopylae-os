package config

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"
)

// WireGuards are the servers. Up to version 0.1.6 there was one, without a name:
// it is still read, and becomes the server "home".
type WireGuards []WireGuard

func (l *WireGuards) UnmarshalJSON(b []byte) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if t := bytes.TrimSpace(b); len(t) == 0 || t[0] != '{' {
		return d.Decode((*[]WireGuard)(l))
	}
	one := WireGuard{}
	if err := d.Decode(&one); err != nil {
		return err
	}
	if one.Name == "" {
		one.Name = WireGuardFirst
	}
	*l = WireGuards{one}
	return nil
}

// WireGuard is a server on the router: your own phone or laptop connects to it
// from anywhere and reaches home. Each device is a peer. There can be several,
// such as one for the family and one for work: their devices do not reach each
// other.
type WireGuard struct {
	Name string `json:"name"`
	// Off keeps the server, its keys and devices, but closes its port.
	Off  bool `json:"off,omitempty"`
	Port int  `json:"port,omitempty"` // UDP, on every WAN
	// Host is the name or address that devices connect to. Empty: the router's
	// internet address when the file is made, which may change.
	Host   string       `json:"host,omitempty"`
	Range  netip.Prefix `json:"range,omitzero"`  // IPv4; the router has its first address
	Range6 netip.Prefix `json:"range6,omitzero"` // a /64 of private IPv6 addresses
	// PrivateKey is the router's own. The router makes it.
	PrivateKey string `json:"private_key,omitempty"`
	Peers      []Peer `json:"peers,omitempty"`
	// WANs are the only connections on which its port is open. Empty: all of them.
	WANs []string `json:"wans,omitempty"`
	// Quiet: no message when a device connects from a network it never used before.
	Quiet bool `json:"quiet,omitempty"`
	// Countries are those from which its port can be reached.
	Countries CountryRule `json:"countries,omitzero"`
}

// Peer is one device. The router makes its keys unless the device brings its
// own public key: then its file has no private key.
type Peer struct {
	Name    string     `json:"name"`
	Address netip.Addr `json:"address,omitzero"` // in Range; empty: the next free one
	// Reach is what the device may use: router (only the router itself),
	// networks (also the Networks named) or all (every network, and the
	// internet through home).
	Reach        string   `json:"reach"`
	Networks     []string `json:"networks,omitempty"`
	PublicKey    string   `json:"public_key,omitempty"`
	PrivateKey   string   `json:"private_key,omitempty"`
	PresharedKey string   `json:"preshared_key,omitempty"`
	// Off keeps the device and its keys, but the router does not let it connect.
	Off bool `json:"off,omitempty"`
}

const (
	WireGuardFirst  = "home" // the name of the server that had none
	WireGuardPrefix = "wgs-" // of the interfaces
	WireGuardMost   = 16     // servers
	WireGuardPort   = 51820
	// NetBird's own WireGuard listens here unless told otherwise.
	netbirdPort = 51820
)

// WireGuardRange6 is the IPv6 range a new server takes. Its IPv4 range is a
// free one, see FreeRange.
var WireGuardRange6 = netip.MustParsePrefix("fd3c:9e4b:1a07::/64")

var serverName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,10}$`) // an interface has 15 characters

// Dev is the server's interface.
func (w *WireGuard) Dev() string { return WireGuardPrefix + w.Name }

// On tells whether the server's port is open on this WAN.
func (w *WireGuard) On(wan string) bool { return len(w.WANs) == 0 || slices.Contains(w.WANs, wan) }

// Servers are the WireGuard servers that are not turned off.
func (c *Config) Servers() (out []*WireGuard) {
	for i := range c.WireGuard {
		if !c.WireGuard[i].Off {
			out = append(out, &c.WireGuard[i])
		}
	}
	return out
}

// WGServer is the server of that name, or nil.
func (c *Config) WGServer(name string) *WireGuard {
	for i := range c.WireGuard {
		if c.WireGuard[i].Name == name {
			return &c.WireGuard[i]
		}
	}
	return nil
}

var peerName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,23}$`)

// Reach values of a peer.
const (
	ReachRouter   = "router"
	ReachNetworks = "networks"
	ReachAll      = "all"
)

// Server is the router's address in the range, IPv4 and IPv6.
func (w *WireGuard) Server() (netip.Addr, netip.Addr) {
	return w.Range.Masked().Addr().Next(), w.Range6.Masked().Addr().Next()
}

// Address6 is a peer's IPv6 address: the same host number as its IPv4 one.
func (w *WireGuard) Address6(a netip.Addr) netip.Addr {
	base, host := w.Range.Masked().Addr().As4(), a.As4()
	n := (uint32(host[0])<<24 | uint32(host[1])<<16 | uint32(host[2])<<8 | uint32(host[3])) -
		(uint32(base[0])<<24 | uint32(base[1])<<16 | uint32(base[2])<<8 | uint32(base[3]))
	b := w.Range6.Masked().Addr().As16()
	for i := range 4 {
		b[15-i] |= byte(n >> (8 * i))
	}
	return netip.AddrFrom16(b)
}

func (w *WireGuard) Peer(name string) *Peer {
	for i := range w.Peers {
		if w.Peers[i].Name == name {
			return &w.Peers[i]
		}
	}
	return nil
}

// freeAddress is the lowest address of the range that nothing uses.
func (w *WireGuard) freeAddress() netip.Addr {
	server, _ := w.Server()
	for a := server.Next(); w.Range.Contains(a.Next()); a = a.Next() {
		if !slices.ContainsFunc(w.Peers, func(p Peer) bool { return p.Address == a }) {
			return a
		}
	}
	return netip.Addr{}
}

func (c *Config) wireGuardDefaults() {
	ports, taken6 := map[int]bool{}, map[netip.Prefix]bool{}
	if c.Package("netbird") != "" {
		ports[netbirdPort] = true
	}
	for i := range c.WireGuard {
		ports[c.WireGuard[i].Port], taken6[c.WireGuard[i].Range6] = true, true
	}
	for i := range c.WireGuard {
		w := &c.WireGuard[i]
		// The next free port and ranges. Stored as parsed, so they stay.
		if w.Port == 0 {
			for w.Port = WireGuardPort; ports[w.Port]; w.Port++ {
			}
			ports[w.Port] = true
		}
		if !w.Range.IsValid() {
			w.Range, _ = c.FreeRange(UseWGServer, 24)
		}
		if !w.Range6.IsValid() {
			a := WireGuardRange6.Addr().As16()
			for w.Range6 = WireGuardRange6; taken6[w.Range6]; w.Range6 = netip.PrefixFrom(netip.AddrFrom16(a), 64) {
				a[7]++ // at most 16 servers
			}
			taken6[w.Range6] = true
		}
		w.addresses()
	}
}

// addresses gives each device without an address the next free one.
func (w *WireGuard) addresses() {
	if !w.Range.Addr().Is4() || w.Range.Bits() < 16 || w.Range.Bits() > 29 {
		return // reported by the validation
	}
	for i := range w.Peers {
		if !w.Peers[i].Address.IsValid() {
			w.Peers[i].Address = w.freeAddress()
		}
	}
}

// NewKeys returns a private key and its public key.
func NewKeys() (private, public string) {
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		panic(err) // the system has no randomness: nothing else is safe either
	}
	return base64.StdEncoding.EncodeToString(k.Bytes()), base64.StdEncoding.EncodeToString(k.PublicKey().Bytes())
}

// PublicKey returns the public key of a WireGuard private key, or "".
func PublicKey(private string) string {
	b, err := base64.StdEncoding.DecodeString(private)
	if err != nil || len(b) != 32 {
		return ""
	}
	// WireGuard clamps the key the same way X25519 does.
	k, err := ecdh.X25519().NewPrivateKey(b)
	if err != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(k.PublicKey().Bytes())
}

// makeKeys gives the server and each new peer their keys. A configuration is
// stored as parsed, so they are made once.
func (c *Config) makeKeys() {
	for i := range c.WireGuard {
		c.WireGuard[i].makeKeys()
	}
	c.Zabbix.makeKey()
}

func (w *WireGuard) makeKeys() {
	if w.PrivateKey == "" {
		w.PrivateKey, _ = NewKeys()
	}
	for i := range w.Peers {
		p := &w.Peers[i]
		switch {
		case p.PublicKey == "" && p.PrivateKey == "":
			p.PrivateKey, p.PublicKey = NewKeys()
		case p.PublicKey == "" && p.PrivateKey != Hidden:
			p.PublicKey = PublicKey(p.PrivateKey)
		}
	}
}

func (w *WireGuard) withoutSecrets() WireGuard {
	out := *w
	out.PrivateKey = Hidden
	out.Peers = slices.Clone(w.Peers)
	for i := range out.Peers {
		p := &out.Peers[i]
		if p.PrivateKey != "" {
			p.PrivateKey = Hidden
		}
		if p.PresharedKey != "" {
			p.PresharedKey = Hidden
		}
	}
	return out
}

// before finds this server in an earlier configuration, also when it has got
// another name or range: the one with the same devices, or else the same name,
// or else the same range. The web interface has the same rule in edit.ts.
func (w *WireGuard) before(c *Config) *WireGuard {
	for i := range c.WireGuard {
		for _, p := range c.WireGuard[i].Peers {
			if p.PublicKey != "" && slices.ContainsFunc(w.Peers, func(q Peer) bool { return q.PublicKey == p.PublicKey }) {
				return &c.WireGuard[i]
			}
		}
	}
	if o := c.WGServer(w.Name); o != nil {
		return o
	}
	for i := range c.WireGuard {
		if w.Range.IsValid() && c.WireGuard[i].Range == w.Range {
			return &c.WireGuard[i]
		}
	}
	return nil
}

// takeSecrets restores hidden keys: the server's from the same server in any
// earlier configuration, a peer's from the peer with the same public key.
func (w *WireGuard) takeSecrets(old []*Config) {
	for _, o := range old {
		if o == nil {
			continue
		}
		was := w.before(o)
		if was == nil {
			continue
		}
		if w.PrivateKey == Hidden {
			w.PrivateKey = was.PrivateKey
		}
		for i := range w.Peers {
			p := &w.Peers[i]
			j := slices.IndexFunc(was.Peers, func(x Peer) bool { return x.PublicKey == p.PublicKey })
			if j < 0 {
				continue
			}
			if p.PrivateKey == Hidden {
				p.PrivateKey = was.Peers[j].PrivateKey
			}
			if p.PresharedKey == Hidden {
				p.PresharedKey = was.Peers[j].PresharedKey
			}
		}
	}
}

func private4(p netip.Prefix) bool {
	for _, s := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"} {
		q := netip.MustParsePrefix(s)
		if q.Bits() <= p.Bits() && q.Contains(p.Addr()) {
			return true
		}
	}
	return false
}

func (c *Config) validateWireGuard() (errs []error) {
	if len(c.WireGuard) > WireGuardMost {
		errs = append(errs, fmt.Errorf("at most %d WireGuard servers", WireGuardMost))
	}
	for i := range c.WireGuard {
		errs = append(errs, c.validateServer(i)...)
	}
	return errs
}

func (c *Config) validateServer(at int) (errs []error) {
	w := &c.WireGuard[at]
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf("WireGuard server "+w.Name+": "+f, a...)) }
	if !serverName.MatchString(w.Name) {
		// Not repeated: anything can be in it.
		return []error{fmt.Errorf("WireGuard server %d: the name must have up to 11 lower-case letters, digits or -, and not start with -", at+1)}
	}
	for i := range c.WireGuard[:at] {
		o := &c.WireGuard[i]
		if o.Name == w.Name {
			bad("the name is used twice")
		}
		if o.Port == w.Port {
			bad("server %s uses port %d, too", o.Name, w.Port)
		}
		if o.Range6.IsValid() && w.Range6.IsValid() && o.Range6.Overlaps(w.Range6) {
			bad("the IPv6 range %s is that of server %s, too", w.Range6, o.Name)
		}
	}
	if !port(w.Port) || slices.Contains([]int{53, 67, 68, 123, 546, 547, 41641}, w.Port) {
		bad("port %d is not valid or used by the router", w.Port)
	}
	if w.Port == netbirdPort && c.Package("netbird") != "" {
		bad("NetBird uses port %d, please choose another one, like %d", netbirdPort, netbirdPort+1)
	}
	for i, f := range c.Forwards {
		if f.Protocol == "udp" && f.Port == w.Port && w.On(f.WAN) {
			bad("port forward %d uses its port %d", i+1, w.Port)
		}
	}
	for i, n := range w.WANs {
		if c.WAN(n) == nil {
			bad("WAN %q does not exist", n)
		} else if slices.Contains(w.WANs[:i], n) {
			bad("WAN %s is there twice", n)
		}
	}
	if h := w.Host; h != "" {
		a, err := netip.ParseAddr(h)
		if (err == nil && (a.Zone() != "" || !a.IsGlobalUnicast())) || (err != nil && !dnsName.MatchString(h)) {
			bad("the address %q must be a name like home.example.eu, or an internet address", h)
		}
	}
	if r := w.Range; !r.Addr().Is4() || r.Bits() < 16 || r.Bits() > 29 || r != r.Masked() || !private4(r) {
		bad("the range %s must be private IPv4, between /16 and /29, like 10.100.0.0/24", r)
		return errs
	}
	if r := w.Range6; !r.Addr().Is6() || r.Bits() != 64 || r != r.Masked() || !netip.MustParsePrefix("fc00::/7").Contains(r.Addr()) {
		bad("the IPv6 range %s must be a private /64, like %s", r, WireGuardRange6)
		return errs
	}
	// Overlaps of the IPv4 range are found with all others, see ranges.go.
	if w.Range6.Overlaps(TailnetV6) {
		bad("the IPv6 range %s overlaps Tailscale's addresses %s", w.Range6, TailnetV6)
	}
	if !wgKey(w.PrivateKey) {
		bad("the router's key is not a WireGuard key")
	}
	server, _ := w.Server()
	names, keys, addrs := map[string]bool{}, map[string]bool{}, map[netip.Addr]bool{}
	for _, p := range w.Peers {
		bad := func(f string, a ...any) { bad("device "+p.Name+": "+f, a...) }
		if !peerName.MatchString(p.Name) || names[p.Name] {
			bad("the name is not valid or used twice: use up to 24 lower-case letters, digits, - or _")
		}
		names[p.Name] = true
		if !w.Range.Contains(p.Address) || p.Address == server || p.Address == w.Range.Addr() || !w.Range.Contains(p.Address.Next()) || addrs[p.Address] {
			bad("the address %s is not free in %s", p.Address, w.Range)
		}
		addrs[p.Address] = true
		switch {
		case p.PrivateKey == Hidden || p.PresharedKey == Hidden:
			bad("a key is hidden, and the router has none for this device")
		case !wgKey(p.PublicKey) || keys[p.PublicKey]:
			bad("the public key is not a WireGuard key, or another device has it")
		case p.PrivateKey != "" && PublicKey(p.PrivateKey) != p.PublicKey:
			bad("the private key does not belong to the public key")
		case p.PresharedKey != "" && !wgKey(p.PresharedKey):
			bad("the preshared key is not a WireGuard key")
		}
		keys[p.PublicKey] = true
		on := map[string]bool{}
		for _, n := range p.Networks {
			if c.Network(n) == nil || on[n] {
				bad("network %q does not exist, or is there twice", n)
			}
			on[n] = true
		}
		switch p.Reach {
		case ReachRouter, ReachAll:
			if len(p.Networks) > 0 {
				bad("networks are only for reach networks")
			}
		case ReachNetworks:
			if len(p.Networks) == 0 {
				bad("choose at least one network")
			}
		default:
			bad("reach must be router, networks or all")
		}
	}
	return errs
}

// Endpoint joins a host and a port the way WireGuard files write them.
func Endpoint(host string, port int) string {
	if a, err := netip.ParseAddr(host); err == nil && a.Is6() {
		return fmt.Sprintf("[%s]:%d", a, port)
	}
	return fmt.Sprintf("%s:%d", host, port)
}

// PeerAllowed is what a peer's device sends through the tunnel.
func (c *Config) PeerAllowed(w *WireGuard, p *Peer) []string {
	server, server6 := w.Server()
	switch p.Reach {
	case ReachAll:
		return []string{"0.0.0.0/0", "::/0"}
	case ReachNetworks:
		out := []string{server.String() + "/32", server6.String() + "/128"}
		for _, n := range p.Networks {
			out = append(out, c.Network(n).Address.Masked().String())
		}
		return out
	}
	return []string{server.String() + "/32", server6.String() + "/128"}
}

// PeerFile is the WireGuard file for a peer's device. host is the name or
// address it connects to.
func (c *Config) PeerFile(server, name, host string) (string, error) {
	w := c.WGServer(server)
	if w == nil {
		return "", fmt.Errorf("there is no WireGuard server %q", server)
	}
	p := w.Peer(name)
	if p == nil {
		return "", fmt.Errorf("there is no device %q", name)
	}
	own, _ := w.Server()
	var b strings.Builder
	f := func(s string, a ...any) { fmt.Fprintf(&b, s+"\n", a...) }
	f("# %s, to reach %s from anywhere. Made by thermopylae-os.", p.Name, c.Hostname)
	f("[Interface]")
	if p.PrivateKey != "" {
		f("PrivateKey = %s", p.PrivateKey)
	} else {
		f("# PrivateKey = the key this device made itself")
	}
	f("Address = %s/32, %s/128", p.Address, w.Address6(p.Address))
	if p.Reach != ReachRouter {
		f("DNS = %s", own) // the router answers for the names at home, too
	}
	f("\n[Peer]")
	f("PublicKey = %s", PublicKey(w.PrivateKey))
	if p.PresharedKey != "" {
		f("PresharedKey = %s", p.PresharedKey)
	}
	f("AllowedIPs = %s", strings.Join(c.PeerAllowed(w, p), ", "))
	f("Endpoint = %s", Endpoint(host, w.Port))
	// Keeps the way open through the firewalls in between, so home can answer.
	f("PersistentKeepalive = 25")
	return b.String(), nil
}
