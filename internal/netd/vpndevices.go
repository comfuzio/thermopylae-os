package netd

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

// The devices in each VPN, for the Devices page. Each VPN tells something else:
// what one does not tell is left out, and never guessed.

// VPNDevice is a device in a VPN, as the router sees it.
type VPNDevice struct {
	Name      string   `json:"name,omitempty"`
	Addresses []string `json:"addresses"`
	MAC       string   `json:"mac,omitempty"` // only ZeroTier has them
	// State: online, offline, off for one that was turned off on the router, or
	// idle while the router finds out whether a sleeping one is there.
	State string `json:"state"`
	// Seen is the last sign of life; left out if there was none.
	Seen time.Time `json:"seen,omitzero"`
	// Way: direct, or relay through somebody else's server, named in Relay.
	Way   string `json:"way,omitempty"`
	Relay string `json:"relay,omitempty"`
	// From is where on the internet the device is at the moment.
	From    string  `json:"from,omitempty"`
	Latency float64 `json:"latency_ms,omitempty"`
	// RX and TX are the bytes received from the device and sent to it, since the
	// VPN started.
	RX      int64     `json:"rx,omitempty"`
	TX      int64     `json:"tx,omitempty"`
	OS      string    `json:"os,omitempty"`
	Version string    `json:"version,omitempty"` // of the VPN's program on the device
	Owner   string    `json:"owner,omitempty"`
	ID      string    `json:"id,omitempty"` // ZeroTier's, by which its controller knows the device
	Added   time.Time `json:"added,omitzero"`
	Expires time.Time `json:"expires,omitzero"` // when it must log in again
	// Networks are behind the device: others can reach them through it.
	Networks []string `json:"networks,omitempty"`
}

// VPNDevices are the devices of one VPN; ZeroTier has one for each of its networks.
type VPNDevices struct {
	Kind    string      `json:"kind"` // wireguard, tailscale, netbird, zerotier
	Name    string      `json:"name,omitempty"`
	Up      bool        `json:"up"`
	Problem string      `json:"problem,omitempty"` // why the devices are not known
	Devices []VPNDevice `json:"devices"`
}

// vpnLimit is how long a VPN has for its answer: less than the page waits.
const vpnLimit = 5 * time.Second

type vpnQuestion struct {
	kind, name string
	up         bool
	ask        func() ([]VPNDevice, error)
}

type vpnAnswer struct {
	done    chan struct{} // closed when the rest is there
	devices []VPNDevice
	err     error
}

// vpnQuestions asks the VPNs, each only once at a time: who comes while the last
// question to one is still running waits for its answer, too.
type vpnQuestions struct {
	mu      sync.Mutex
	running map[string]*vpnAnswer
}

func (q *vpnQuestions) start(x vpnQuestion) *vpnAnswer {
	q.mu.Lock()
	defer q.mu.Unlock()
	key := x.kind + ":" + x.name
	if a := q.running[key]; a != nil {
		return a
	}
	a := &vpnAnswer{done: make(chan struct{})}
	if q.running == nil {
		q.running = map[string]*vpnAnswer{}
	}
	q.running[key] = a
	go func() {
		a.devices, a.err = x.ask()
		slices.SortStableFunc(a.devices, func(a, b VPNDevice) int {
			return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(first(a.Addresses), first(b.Addresses)))
		})
		q.mu.Lock()
		delete(q.running, key)
		q.mu.Unlock()
		close(a.done)
	}()
	return a
}

// all asks all of them at the same time. One without an answer in time has only
// its own problem.
func (q *vpnQuestions) all(l []vpnQuestion, limit time.Duration) []VPNDevices {
	answers := make([]*vpnAnswer, len(l))
	for i, x := range l {
		if x.up {
			answers[i] = q.start(x)
		}
	}
	late, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	out := []VPNDevices{}
	for i, x := range l {
		g := VPNDevices{Kind: x.kind, Name: x.name, Up: x.up}
		if a := answers[i]; a != nil {
			select {
			case <-a.done:
			case <-late.Done():
			}
			select { // an answer that is there counts, even if another one was late
			case <-a.done:
				g.Devices = a.devices
				if a.err != nil {
					g.Problem = a.err.Error()
				}
			default:
				g.Problem = fmt.Sprintf("no answer within %v", limit)
			}
		}
		if g.Devices == nil {
			g.Devices = []VPNDevice{}
		}
		out = append(out, g)
	}
	return out
}

// VPNDevices asks every VPN that is set up for its devices.
func (d *Daemon) VPNDevices() []VPNDevices {
	d.mu.Lock()
	c, tailnet, mesh, zt := d.cfg, d.tailnet, d.mesh, d.zt
	d.mu.Unlock()
	if c == nil {
		return []VPNDevices{}
	}
	var l []vpnQuestion
	for i := range c.WireGuard {
		w := &c.WireGuard[i]
		l = append(l, vpnQuestion{"wireguard", w.Name, !w.Off, func() ([]VPNDevice, error) {
			ends, err := run("", "wg", "show", w.Dev(), "endpoints")
			return wireguardDevices(w, peerStatus(w), string(ends), time.Now()), err
		}})
	}
	if c.Package("tailscale") != "" {
		l = append(l, vpnQuestion{"tailscale", "", tailnet != nil && tailnet.State == "up", func() ([]VPNDevice, error) {
			var raw json.RawMessage
			if err := askTailscale("GET", "status", nil, &raw); err != nil {
				return nil, err
			}
			return tailscaleDevices(raw)
		}})
	}
	if c.Package("netbird") != "" {
		l = append(l, vpnQuestion{"netbird", "", mesh != nil && mesh.State == "up", func() ([]VPNDevice, error) {
			st, err := newGRPC(netbirdSocket, "daemon.DaemonService").call(context.Background(), "Status", (&pb{}).flag(1, true), 15*time.Second)
			if err != nil {
				return nil, err
			}
			l := netbirdDevices(st.sub(2))
			d.sleepers.settle(l, time.Now())
			return l, nil
		}})
	}
	if c.Package("zerotier") != "" {
		for i := range c.ZeroTier {
			z := &c.ZeroTier[i]
			up := zt != nil && slices.ContainsFunc(zt.Networks, func(n ZeroTierNetwork) bool { return n.ID == z.ID && n.State == "up" })
			l = append(l, vpnQuestion{"zerotier", z.Name, up, func() ([]VPNDevice, error) {
				var peers []ztPeer
				if err := askZeroTier("GET", "/peer", nil, &peers); err != nil {
					return nil, err
				}
				near, err := run("", "ip", "-s", "-j", "neigh", "show", "dev", z.Dev())
				if err != nil {
					return nil, err
				}
				return zerotierDevicesOf(z, near, peers, time.Now())
			}})
		}
	}
	return d.vpnAsks.all(l, vpnLimit)
}

func first(l []string) string {
	if len(l) == 0 {
		return ""
	}
	return l[0]
}

// wireguardDevices joins the configured devices with what the kernel saw of them.
func wireguardDevices(w *config.WireGuard, st []PeerStatus, endpoints string, now time.Time) []VPNDevice {
	from := map[string]string{}
	for line := range strings.Lines(endpoints) {
		if f := strings.Fields(line); len(f) == 2 && f[1] != "(none)" {
			from[f[0]] = f[1]
		}
	}
	var out []VPNDevice
	for i, p := range w.Peers {
		x := VPNDevice{Name: p.Name, Addresses: []string{p.Address.String(), w.Address6(p.Address).String()}, State: "offline"}
		if i < len(st) {
			s := st[i]
			x.RX, x.TX = s.Rx, s.Tx
			if s.Seen > 0 {
				x.Seen = time.Unix(s.Seen, 0).UTC()
				x.From, x.Way = from[p.PublicKey], "direct"
				// A device in use makes a new handshake every two minutes.
				if now.Sub(x.Seen) < 3*time.Minute {
					x.State = "online"
				}
			}
		}
		if p.Off {
			x.State = "off"
		}
		out = append(out, x)
	}
	return out
}

func tailscaleDevices(raw []byte) ([]VPNDevice, error) {
	var st struct {
		Peer map[string]struct {
			HostName, DNSName, OS, CurAddr, Relay, PeerRelay string
			UserID                                           int64
			TailscaleIPs, PrimaryRoutes                      []string
			RxBytes, TxBytes                                 int64
			Created, LastSeen, LastHandshake                 time.Time
			KeyExpiry                                        *time.Time
			Online, Active, ShareeNode                       bool
		}
		User map[string]struct{ LoginName string }
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, err
	}
	out := []VPNDevice{}
	for _, p := range st.Peer {
		if p.ShareeNode { // only somebody a device was shared with
			continue
		}
		x := VPNDevice{Name: p.HostName, Addresses: append([]string{}, p.TailscaleIPs...), State: "offline", OS: p.OS, From: p.CurAddr,
			RX: p.RxBytes, TX: p.TxBytes, Networks: p.PrimaryRoutes, Owner: st.User[strconv.FormatInt(p.UserID, 10)].LoginName}
		// Names on the tailnet are unique, those the devices give themselves are not.
		if n, _, _ := strings.Cut(p.DNSName, "."); n != "" {
			x.Name = n
		}
		if p.Online {
			x.State = "online"
		}
		// A time that was never set is the year 1.
		for _, t := range []time.Time{p.LastSeen, p.LastHandshake} {
			if t.Year() > 1970 && t.After(x.Seen) {
				x.Seen = t.UTC().Truncate(time.Second)
			}
		}
		if p.Created.Year() > 1970 {
			x.Added = p.Created.UTC().Truncate(time.Second)
		}
		if p.KeyExpiry != nil && p.KeyExpiry.Year() > 1970 {
			x.Expires = p.KeyExpiry.UTC().Truncate(time.Second)
		}
		// Without traffic there is no way yet, only the relay it would start with.
		switch {
		case p.CurAddr != "":
			x.Way = "direct"
		case p.Active && p.PeerRelay != "":
			x.Way, x.Relay = "relay", p.PeerRelay
		case p.Active && p.Relay != "":
			x.Way, x.Relay = "relay", p.Relay
		}
		out = append(out, x)
	}
	return out, nil
}

// netbirdDevices reads the peers of NetBird's FullStatus. The numbers are the
// fields of PeerState in its daemon.proto.
func netbirdDevices(full msg) []VPNDevice {
	at := func(m msg) (t time.Time) {
		if s := m.num(1); s > 0 {
			t = time.Unix(s, 0).UTC()
		}
		return t
	}
	out := []VPNDevice{}
	for _, p := range full.subs(4) {
		x := VPNDevice{Addresses: []string{}, State: "offline", Seen: at(p.sub(12)), RX: p.num(13), TX: p.num(14)}
		x.Name, _, _ = strings.Cut(p.str(9), ".")
		for _, a := range []string{p.str(1), p.str(20)} {
			if a, _, _ = strings.Cut(a, "/"); a != "" {
				x.Addresses = append(x.Addresses, a)
			}
		}
		for _, n := range p[16] {
			if b, ok := n.([]byte); ok {
				x.Networks = append(x.Networks, string(b))
			}
		}
		if p.str(3) == "Idle" {
			x.State = "idle" // see sleepers
		}
		if p.str(3) == "Connected" {
			x.State = "online"
			if p.flag(5) {
				x.Way, x.Relay = "relay", p.str(18)
			} else {
				x.Way, x.From = "direct", p.str(11)
			}
			l := p.sub(17)
			x.Latency = float64(l.num(1))*1000 + float64(l.num(2))/1e6
		}
		out = append(out, x)
	}
	return out
}

type ztPeer struct {
	Address string  `json:"address"`
	Version string  `json:"version"`
	Latency float64 `json:"latency"`
	Role    string  `json:"role"`
	Paths   []struct {
		Address     string `json:"address"`
		Active      bool   `json:"active"`
		Preferred   bool   `json:"preferred"`
		LastReceive int64  `json:"lastReceive"` // milliseconds
	} `json:"paths"`
}

// ztNode is the ZeroTier ID of the device with this hardware address in this
// network: ZeroTier makes the one from the other (its node/MAC.hpp). "" if the
// address is not one of ZeroTier's, as behind a bridge.
func ztNode(mac, network string) string {
	m, err1 := strconv.ParseUint(strings.ReplaceAll(mac, ":", ""), 16, 48)
	n, err2 := strconv.ParseUint(network, 16, 64)
	if err1 != nil || err2 != nil {
		return ""
	}
	head := n&0xfe | 2
	if head == 0x52 {
		head = 0x32
	}
	if m>>40 != head {
		return ""
	}
	a := m & 0xffffffffff
	for i := range 5 {
		a ^= n >> (8 * (i + 1)) & 0xff << (8 * (4 - i))
	}
	return fmt.Sprintf("%010x", a)
}

// zerotierDevicesOf are the devices of a network that talked with the router
// lately: only the controller knows all of them.
func zerotierDevicesOf(z *config.ZeroTierNet, near []byte, peers []ztPeer, now time.Time) ([]VPNDevice, error) {
	var l []struct {
		IP        netip.Addr `json:"dst"`
		MAC       string     `json:"lladdr"`
		Confirmed int        `json:"confirmed"` // seconds ago
		State     []string   `json:"state"`
	}
	if len(strings.TrimSpace(string(near))) > 0 {
		if err := json.Unmarshal(near, &l); err != nil {
			return nil, err
		}
	}
	out := []VPNDevice{}
	for _, n := range l {
		if n.MAC == "" || n.IP.IsLinkLocalUnicast() || slices.Contains(n.State, "FAILED") || slices.Contains(n.State, "INCOMPLETE") {
			continue
		}
		seen := now.Add(-time.Duration(n.Confirmed) * time.Second).UTC().Truncate(time.Second)
		if i := slices.IndexFunc(out, func(x VPNDevice) bool { return x.MAC == n.MAC }); i >= 0 {
			out[i].Addresses = append(out[i].Addresses, n.IP.String())
			if seen.After(out[i].Seen) {
				out[i].Seen = seen
			}
			continue
		}
		x := VPNDevice{Addresses: []string{n.IP.String()}, MAC: n.MAC, State: "offline", Seen: seen, ID: ztNode(n.MAC, z.ID)}
		if i := slices.IndexFunc(peers, func(p ztPeer) bool { return x.ID != "" && p.Address == x.ID }); i >= 0 {
			p := peers[i]
			if p.Version != "" && !strings.HasPrefix(p.Version, "-1") {
				x.Version = p.Version
			}
			x.Latency = max(0, p.Latency)
			x.Way = "relay" // ZeroTier's own servers, when there is no path
			for _, a := range p.Paths {
				if !a.Active {
					continue
				}
				x.State, x.Way = "online", "direct"
				if x.From == "" || a.Preferred {
					// ZeroTier writes address/port.
					if i := strings.LastIndex(a.Address, "/"); i > 0 {
						host, _ := netip.ParseAddr(a.Address[:i])
						port, _ := strconv.ParseUint(a.Address[i+1:], 10, 16)
						x.From = netip.AddrPortFrom(host, uint16(port)).String()
					}
				}
				if t := time.UnixMilli(a.LastReceive).UTC().Truncate(time.Second); t.After(x.Seen) {
					x.Seen = t
				}
			}
		}
		if now.Sub(x.Seen) < 2*time.Minute {
			x.State = "online"
		}
		out = append(out, x)
	}
	return out, nil
}
