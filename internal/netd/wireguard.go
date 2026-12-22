package netd

import (
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"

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

// wireguard creates, changes or removes the WireGuard server. Devices that
// stay keep their connection.
func (d *Daemon) wireguard(s *script, c *config.Config, ls []link) {
	dev, w := config.WireGuardDev, c.WireGuard
	l := find(ls, dev)
	if w == nil {
		if l != nil {
			s.do("ip", "link del dev", dev)
		}
		d.wgAddrs = ""
		return
	}
	if l == nil {
		s.do("ip", "link add dev", dev, "type", "wireguard")
		d.wgAddrs = ""
	}
	if s.err == nil {
		// Through stdin: arguments are visible to every user.
		_, s.err = run(serverConf(w), "wg", "syncconf", dev, "/dev/stdin")
	}
	server, server6 := w.Server()
	addrs := fmt.Sprintf("%s/%d %s/64", server, w.Range.Bits(), server6)
	if d.wgAddrs != addrs {
		s.do("ip", "addr flush dev", dev)
		s.do("ip", "addr add", fmt.Sprintf("%s/%d", server, w.Range.Bits()), "dev", dev)
		s.do("ip", "-6 addr add", server6.String()+"/64", "dev", dev, "nodad")
	}
	s.do("ip", "link set up mtu", fmt.Sprint(serverMTU(c)), "dev", dev)
	if s.err == nil {
		d.wgAddrs = addrs
	}
}

// PeerFile is a device's file, for the web interface.
type PeerFile struct {
	Name string `json:"name"` // of the file; the WireGuard apps name the tunnel after it
	Text string `json:"text"`
	// Note tells about a problem with the address in the file.
	Note string `json:"note,omitempty"`
}

// PeerFile makes the file of a device from the running configuration.
func (d *Daemon) PeerFile(name string) (*PeerFile, error) {
	d.mu.Lock()
	c := d.cfg
	var host, note string
	if c != nil && c.WireGuard != nil {
		host, note = d.publicHost(c)
	}
	d.mu.Unlock()
	if c == nil || c.WireGuard == nil || c.WireGuard.Peer(name) == nil {
		return nil, &rpc.Error{Text: fmt.Sprintf("there is no device %q, or it is not applied yet", name), Code: 404}
	}
	if host == "" {
		return nil, &rpc.Error{Text: note, Code: 409}
	}
	text, err := c.PeerFile(name, host)
	if err != nil {
		return nil, err
	}
	file := c.Hostname
	if len(file) > 15 { // the longest name of an interface
		file = file[:15]
	}
	return &PeerFile{strings.Trim(file, "-") + ".conf", text, note}, nil
}

// publicHost is where devices find the router: its name, or its internet
// address now. The caller holds the lock.
func (d *Daemon) publicHost(c *config.Config) (host, note string) {
	if h := c.WireGuard.Host; h != "" {
		return h, ""
	}
	for _, w := range c.WANs {
		a := w.Address
		if w.Addressing != "static" {
			a = d.leases[w.ID()].Address
		}
		if w.Service() || !a.IsValid() {
			continue
		}
		ip := a.Addr()
		if ip.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip) {
			return ip.String(), fmt.Sprintf("The file uses %s, an address behind another router. Forward UDP port %d there to this router, and enter its internet address or name as the address of the server.", ip, c.WireGuard.Port)
		}
		note := ""
		if w.Addressing != "static" {
			note = "The file uses the internet address the router has now. Most providers change it now and then: a name that follows it (dynamic DNS) is better."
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

type WireGuardStatus struct {
	Peers []PeerStatus `json:"peers"`
}

// wireguardStatus reads when each device last connected.
func wireguardStatus(c *config.Config) *WireGuardStatus {
	if c == nil || c.WireGuard == nil {
		return nil
	}
	seen := map[string]int64{}
	out, _ := run("", "wg", "show", config.WireGuardDev, "latest-handshakes")
	for line := range strings.Lines(string(out)) {
		if f := strings.Fields(line); len(f) == 2 {
			seen[f[0]], _ = strconv.ParseInt(f[1], 10, 64)
		}
	}
	type flow struct{ rx, tx int64 }
	moved := map[string]flow{}
	out, _ = run("", "wg", "show", config.WireGuardDev, "transfer")
	for line := range strings.Lines(string(out)) {
		if f := strings.Fields(line); len(f) == 3 {
			rx, _ := strconv.ParseInt(f[1], 10, 64)
			tx, _ := strconv.ParseInt(f[2], 10, 64)
			moved[f[0]] = flow{rx, tx}
		}
	}
	s := &WireGuardStatus{Peers: []PeerStatus{}}
	for _, p := range c.WireGuard.Peers {
		m := moved[p.PublicKey]
		s.Peers = append(s.Peers, PeerStatus{Name: p.Name, Seen: seen[p.PublicKey], Off: p.Off, Rx: m.rx, Tx: m.tx})
	}
	return s
}

// cutOff are the tunnel addresses of devices that may reach less under c than
// under prev: removed, given a narrower reach, or moved to another address.
// The firewall lets open connections pass, so theirs must end. Devices that
// keep what they had keep their connections.
func cutOff(prev, c *config.Config) (out []netip.Addr) {
	if prev == nil || prev.WireGuard == nil {
		return nil
	}
	for _, p := range prev.WireGuard.Peers {
		var q *config.Peer
		if c.WireGuard != nil {
			for i := range c.WireGuard.Peers {
				if c.WireGuard.Peers[i].PublicKey == p.PublicKey {
					q = &c.WireGuard.Peers[i]
				}
			}
		}
		a6 := prev.WireGuard.Address6(p.Address)
		if q == nil || q.Address != p.Address || c.WireGuard.Address6(q.Address) != a6 || narrower(p, *q) {
			out = append(out, p.Address, a6)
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
