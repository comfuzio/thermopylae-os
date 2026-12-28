package netd

import (
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

// serverConf is what wg reads for the WireGuard server: each device may only
// send from its own addresses.
func serverConf(w *config.WireGuard) string {
	s := fmt.Sprintf("[Interface]\nPrivateKey = %s\nListenPort = %d\n", w.PrivateKey, w.Port)
	for _, p := range w.Peers {
		if p.Off {
			continue // the router does not let a turned-off device connect
		}
		s += fmt.Sprintf("\n[Peer]\nPublicKey = %s\nAllowedIPs = %s/32, %s/128\n", p.PublicKey, p.Address, w.Address6(p.Address))
		if p.PresharedKey != "" {
			s += fmt.Sprintf("PresharedKey = %s\n", p.PresharedKey)
		}
	}
	return s
}

// serverMTU leaves room for WireGuard in the smallest WAN packet.
func serverMTU(c *config.Config) int {
	if slices.ContainsFunc(c.WANs, isPPPoE) {
		return 1412
	}
	return 1420
}

// wireguard creates, changes and removes the WireGuard servers. Devices that
// stay keep their connection.
func (d *Daemon) wireguard(s *script, c *config.Config, ls []link) {
	on := c.Servers()
	if d.wgAddrs == nil {
		d.wgAddrs = map[string]string{}
	}
	for _, l := range ls {
		if l.Info.Kind == "wireguard" && strings.HasPrefix(l.Name, config.WireGuardPrefix) &&
			!slices.ContainsFunc(on, func(w *config.WireGuard) bool { return w.Dev() == l.Name }) {
			s.do("ip", "link del dev", l.Name)
			delete(d.wgAddrs, l.Name)
		}
	}
	// Two servers may swap their ports, and a port can only be taken when it is free.
	for _, w := range on {
		if find(ls, w.Dev()) == nil {
			continue
		}
		if out, err := run("", "wg", "show", w.Dev(), "listen-port"); err == nil && strings.TrimSpace(string(out)) != fmt.Sprint(w.Port) {
			s.do("wg", "set", w.Dev(), "listen-port", "0")
		}
	}
	for _, w := range on {
		d.server(s, c, w, find(ls, w.Dev()) != nil)
	}
}

func (d *Daemon) server(s *script, c *config.Config, w *config.WireGuard, there bool) {
	dev := w.Dev()
	if !there {
		s.do("ip", "link add dev", dev, "type", "wireguard")
		delete(d.wgAddrs, dev)
	}
	if s.err == nil {
		// Through stdin: arguments are visible to every user.
		_, s.err = run(serverConf(w), "wg", "syncconf", dev, "/dev/stdin")
	}
	server, server6 := w.Server()
	addrs := fmt.Sprintf("%s/%d %s/64", server, w.Range.Bits(), server6)
	if d.wgAddrs[dev] != addrs {
		s.do("ip", "addr flush dev", dev)
		s.do("ip", "addr add", fmt.Sprintf("%s/%d", server, w.Range.Bits()), "dev", dev)
		s.do("ip", "-6 addr add", server6.String()+"/64", "dev", dev, "nodad")
	}
	s.do("ip", "link set up mtu", fmt.Sprint(serverMTU(c)), "dev", dev)
	if s.err == nil {
		d.wgAddrs[dev] = addrs
	}
}

// PeerName is a device of one server.
type PeerName struct {
	Server string `json:"server"`
	Peer   string `json:"peer"`
}

// PeerFile is a device's file, for the web interface.
type PeerFile struct {
	Name string `json:"name"` // of the file; the WireGuard apps name the tunnel after it
	Text string `json:"text"`
	// Note tells about a problem with the address in the file.
	Note string `json:"note,omitempty"`
}

// PeerFile makes the file of a device from the running configuration.
func (d *Daemon) PeerFile(server, name string) (*PeerFile, error) {
	d.mu.Lock()
	c := d.cfg
	var w *config.WireGuard
	var host, note string
	if c != nil {
		if w = c.WGServer(server); w != nil {
			host, note = d.publicHost(c, w)
		}
	}
	d.mu.Unlock()
	if w == nil || w.Peer(name) == nil {
		return nil, &rpc.Error{Text: fmt.Sprintf("there is no device %q, or it is not applied yet", name), Code: 404}
	}
	if host == "" {
		return nil, &rpc.Error{Text: note, Code: 409}
	}
	text, err := c.PeerFile(server, name, host)
	if err != nil {
		return nil, err
	}
	file := c.Hostname
	if len(c.WireGuard) > 1 {
		file = w.Name // a device may have a file of each
	}
	if len(file) > 15 { // the longest name of an interface
		file = file[:15]
	}
	return &PeerFile{strings.Trim(file, "-") + ".conf", text, note}, nil
}

// publicHost is where devices find the router: its name, or its internet
// address now. The caller holds the lock.
func (d *Daemon) publicHost(c *config.Config, server *config.WireGuard) (host, note string) {
	if h := server.Host; h != "" {
		return h, ""
	}
	name := c.DynDNSHost(server.On)
	for _, w := range c.WANs {
		a := w.Address
		if w.Addressing != "static" {
			a = d.leases[w.ID()].Address
		}
		if w.Service() || !a.IsValid() || !server.On(w.ID()) {
			continue
		}
		ip := a.Addr()
		if behind := ip.IsPrivate(); name != "" && !netip.MustParsePrefix("100.64.0.0/10").Contains(ip) {
			if !behind {
				return name, ""
			}
			return name, fmt.Sprintf("This router is behind another router. Forward UDP port %d there to %s.", server.Port, ip)
		}
		if ip.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip) {
			return ip.String(), fmt.Sprintf("The file uses %s, an address behind another router. Forward UDP port %d there to this router, and enter its internet address or name as the address of the server.", ip, server.Port)
		}
		note := ""
		if w.Addressing != "static" {
			note = "The file uses the internet address the router has now. Most providers change it now and then: a name that follows it (dynamic DNS, on the page Internet) is better."
		}
		return ip.String(), note
	}
	return "", "The router has no internet address yet. Enter a name or address for the server."
}

type PeerStatus struct {
	Name string `json:"name"`
	// Seen is when the device last connected, in Unix seconds; 0: not since the router started.
	Seen int64 `json:"seen"`
	Off  bool  `json:"off,omitempty"`
	// Rx and Tx are the bytes the device sent and the router sent back, since the
	// router started. 0 while the device has never connected.
	Rx int64 `json:"rx,omitempty"`
	Tx int64 `json:"tx,omitempty"`
}

// WireGuardStatus is one server.
type WireGuardStatus struct {
	Name  string       `json:"name"`
	Off   bool         `json:"off,omitempty"`
	Peers []PeerStatus `json:"peers"`
	// Strangers are addresses that sent something to its port in the last 24
	// hours, from networks that none of its devices ever used. WireGuard answers none of them.
	Strangers int `json:"strangers"`
	// Flood: in the last ten minutes, so many of them that some were cut off.
	Flood bool `json:"flood,omitempty"`
}

// wireguardStatus tells about every server. The caller holds the lock.
func (d *Daemon) wireguardStatus(c *config.Config) (out []WireGuardStatus) {
	if c == nil {
		return nil
	}
	for i := range c.WireGuard {
		w := &c.WireGuard[i]
		s := WireGuardStatus{Name: w.Name, Off: w.Off, Peers: peerStatus(w)}
		if k := d.knocks[w.Name]; k != nil && !w.Off {
			s.Strangers, s.Flood = k.strangers(w), time.Since(k.flood) < 10*time.Minute
		}
		out = append(out, s)
	}
	return out
}

// peerStatus reads when each device of a server last connected.
func peerStatus(w *config.WireGuard) []PeerStatus {
	if w.Off {
		out := []PeerStatus{}
		for _, p := range w.Peers {
			out = append(out, PeerStatus{Name: p.Name, Off: p.Off})
		}
		return out
	}
	seen := map[string]int64{}
	out, _ := run("", "wg", "show", w.Dev(), "latest-handshakes")
	for line := range strings.Lines(string(out)) {
		if f := strings.Fields(line); len(f) == 2 {
			seen[f[0]], _ = strconv.ParseInt(f[1], 10, 64)
		}
	}
	type flow struct{ rx, tx int64 }
	moved := map[string]flow{}
	out, _ = run("", "wg", "show", w.Dev(), "transfer")
	for line := range strings.Lines(string(out)) {
		if f := strings.Fields(line); len(f) == 3 {
			rx, _ := strconv.ParseInt(f[1], 10, 64)
			tx, _ := strconv.ParseInt(f[2], 10, 64)
			moved[f[0]] = flow{rx, tx}
		}
	}
	s := []PeerStatus{}
	for _, p := range w.Peers {
		m := moved[p.PublicKey]
		s = append(s, PeerStatus{Name: p.Name, Seen: seen[p.PublicKey], Off: p.Off, Rx: m.rx, Tx: m.tx})
	}
	return s
}

// cutOff are the tunnel addresses of devices that may reach less under c than
// under prev: removed, given a narrower reach, or moved to another address.
// The firewall lets open connections pass, so theirs must end. Devices that
// keep what they had keep their connections.
func cutOff(prev, c *config.Config) (out []netip.Addr) {
	if prev == nil {
		return nil
	}
	for _, was := range prev.Servers() {
		now := c.WGServer(was.Name)
		if now != nil && now.Off {
			now = nil
		}
		for _, p := range was.Peers {
			var q *config.Peer
			if now != nil {
				for i := range now.Peers {
					if now.Peers[i].PublicKey == p.PublicKey {
						q = &now.Peers[i]
					}
				}
			}
			a6 := was.Address6(p.Address)
			if q == nil || q.Address != p.Address || now.Address6(q.Address) != a6 || narrower(p, *q) {
				out = append(out, p.Address, a6)
			}
		}
	}
	return out
}

// narrower tells whether q may reach less than p.
func narrower(p, q config.Peer) bool {
	if p.Off != q.Off {
		return q.Off // turned off reaches nothing
	}
	rank := map[string]int{config.ReachRouter: 0, config.ReachNetworks: 1, config.ReachAll: 2}
	if rank[q.Reach] != rank[p.Reach] {
		return rank[q.Reach] < rank[p.Reach]
	}
	if p.Reach != config.ReachNetworks {
		return false
	}
	for _, n := range p.Networks {
		if !slices.Contains(q.Networks, n) {
			return true
		}
	}
	return false
}

// forgetDevices ends the open connections of these tunnel addresses, both ways.
func forgetDevices(as []netip.Addr) {
	for _, a := range as {
		family := "ipv4"
		if a.Is6() {
			family = "ipv6"
		}
		for _, dir := range []string{"-s", "-d"} {
			run("", "conntrack", "-D", "-f", family, dir, a.String()) // fails when there are none
		}
	}
}
