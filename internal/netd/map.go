package netd

// The map of the network: how much each network, WAN and VPN carried over the
// last 24 hours, in 5-minute steps. Per-network figures are rolled up from the
// per-device traffic the router already keeps (only how much, never with whom).
// Per-WAN and per-VPN figures come from a small ring of the interface byte
// counters, sampled here. SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

const (
	mapSteps    = 288 // 24 hours in 5-minute steps
	mapStepSecs = 300
)

// MapSeries is down and up bytes for each of the last mapSteps steps, oldest first.
type MapSeries struct {
	Down []uint64 `json:"down"`
	Up   []uint64 `json:"up"`
}

func newSeries() *MapSeries {
	return &MapSeries{Down: make([]uint64, mapSteps), Up: make([]uint64, mapSteps)}
}

// MapDevice is one device's traffic: its total over the 24 hours, and the newest step.
type MapDevice struct {
	Down    uint64 `json:"down"`
	Up      uint64 `json:"up"`
	DownNow uint64 `json:"down_now"`
	UpNow   uint64 `json:"up_now"`
}

// MapVPN is one VPN of any kind, with its traffic. The kinds are client (a
// tunnel the router dials out through), wireguard (a server for your devices),
// tailscale, netbird and zerotier.
type MapVPN struct {
	Name   string     `json:"name"`
	Kind   string     `json:"kind"`
	Series *MapSeries `json:"series"`
}

// MapResult is everything the Map page needs about traffic. The names and VLANs
// of networks, and which device is where, come from the configuration and the
// clients; VPNs carry their own kind here, as they come from several places.
type MapResult struct {
	Step     int                   `json:"step"` // seconds in one step
	To       int64                 `json:"to"`   // Unix time of the newest step
	Networks map[string]*MapSeries `json:"networks"`
	WANs     map[string]*MapSeries `json:"wans"`
	VPNs     []MapVPN              `json:"vpns"`
	Internet *MapSeries            `json:"internet"`
	// Devices by hardware address, or by IP where there is none (a VPN).
	Devices map[string]*MapDevice `json:"devices"`
}

// vpnIface is a VPN and the interface that carries it.
type vpnIface struct{ name, kind, dev string }

// vpnIfaces lists every VPN of the configuration, of any kind, with its interface.
func vpnIfaces(c *config.Config) (out []vpnIface) {
	if c == nil {
		return nil
	}
	for i := range c.VPNs {
		out = append(out, vpnIface{c.VPNs[i].Name, "client", c.VPNs[i].Name})
	}
	for i := range c.WireGuard {
		out = append(out, vpnIface{c.WireGuard[i].Name, "wireguard", c.WireGuard[i].Dev()})
	}
	for i := range c.ZeroTier {
		out = append(out, vpnIface{c.ZeroTier[i].Name, "zerotier", c.ZeroTier[i].Dev()})
	}
	if c.Tailscale != nil {
		out = append(out, vpnIface{"tailscale", "tailscale", config.TailscaleDev})
	}
	if c.NetBird != nil {
		out = append(out, vpnIface{"netbird", "netbird", config.NetBirdDev})
	}
	return out
}

// ifRing samples the byte counters of the WAN and VPN interfaces into a ring, so
// each has 24 hours of history. Steps are numbered by Unix time, so they survive
// a restart without a shift.
type ifRing struct {
	mu   sync.Mutex
	now  func() time.Time
	at   int64                           // newest step number
	ring map[string]*[mapSteps][2]uint64 // by interface: down (received), up (sent)
	last map[string][2]uint64            // the last cumulative reading
}

// ifState is what survives a restart.
type ifState struct {
	At   int64                          `json:"at"`
	Ring map[string][mapSteps][2]uint64 `json:"ring"`
	Last map[string][2]uint64           `json:"last"`
}

func newIfRing() *ifRing {
	return &ifRing{now: time.Now, ring: map[string]*[mapSteps][2]uint64{}, last: map[string][2]uint64{}}
}

// readIfCounter reads an interface's counters; tests replace it.
var readIfCounter = readCounter

// readCounter reads an interface's received and sent bytes. Missing is zero.
func readCounter(dev string) (rx, tx uint64, ok bool) {
	read := func(which string) (uint64, bool) {
		b, err := os.ReadFile("/sys/class/net/" + dev + "/statistics/" + which + "_bytes")
		if err != nil {
			return 0, false
		}
		n, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
		return n, err == nil
	}
	rx, ok1 := read("rx")
	tx, ok2 := read("tx")
	return rx, tx, ok1 && ok2
}

// Sample adds what each interface carried since the last sample into the current
// step. Devices not in the list are forgotten.
func (r *ifRing) Sample(devs []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := r.now().Unix() / mapStepSecs
	if n > r.at {
		for _, ring := range r.ring {
			for i := max(r.at+1, n-mapSteps+1); i <= n; i++ {
				ring[i%mapSteps] = [2]uint64{}
			}
		}
		r.at = n
	}
	want := map[string]bool{}
	for _, dev := range devs {
		want[dev] = true
		rx, tx, ok := readIfCounter(dev)
		if !ok {
			continue
		}
		if r.ring[dev] == nil {
			r.ring[dev] = &[mapSteps][2]uint64{}
		}
		last, had := r.last[dev]
		if had && rx >= last[0] && tx >= last[1] {
			b := &r.ring[dev][n%mapSteps]
			b[0] += rx - last[0]
			b[1] += tx - last[1]
		}
		r.last[dev] = [2]uint64{rx, tx}
	}
	for dev := range r.ring {
		if !want[dev] {
			delete(r.ring, dev)
			delete(r.last, dev)
		}
	}
}

// series is one interface's last 24 hours, oldest first.
func (r *ifRing) series(dev string) *MapSeries {
	s := newSeries()
	if r == nil {
		return s
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	ring := r.ring[dev]
	if ring == nil {
		return s
	}
	for k := range mapSteps {
		step := r.at - int64(mapSteps-1) + int64(k)
		if step < 0 {
			continue
		}
		b := ring[step%mapSteps]
		s.Down[k], s.Up[k] = b[0], b[1]
	}
	return s
}

func (r *ifRing) State() ifState {
	r.mu.Lock()
	defer r.mu.Unlock()
	ring := map[string][mapSteps][2]uint64{}
	for dev, p := range r.ring {
		ring[dev] = *p
	}
	last := map[string][2]uint64{}
	for dev, v := range r.last {
		last[dev] = v
	}
	return ifState{At: r.at, Ring: ring, Last: last}
}

func (r *ifRing) Restore(s ifState) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s.Ring == nil {
		return
	}
	r.at = s.At
	r.ring = map[string]*[mapSteps][2]uint64{}
	for dev, v := range s.Ring {
		p := v
		r.ring[dev] = &p
	}
	r.last = map[string][2]uint64{}
	for dev, v := range s.Last {
		r.last[dev] = v
	}
}

func (r *ifRing) Clear() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ring = map[string]*[mapSteps][2]uint64{}
	r.last = map[string][2]uint64{}
}

// sampleInterfaces reads the counters of every WAN and VPN of the running
// configuration. The caller runs it every minute.
func (d *Daemon) sampleInterfaces() {
	d.mu.Lock()
	c := d.cfg
	d.mu.Unlock()
	if c == nil || d.iface == nil {
		return
	}
	var devs []string
	for i := range c.WANs {
		devs = append(devs, c.WANs[i].Dev())
	}
	for _, v := range vpnIfaces(c) {
		devs = append(devs, v.dev)
	}
	d.iface.Sample(devs)
}

// MapTraffic builds what the Map page shows.
func (d *Daemon) MapTraffic() *MapResult {
	d.mu.Lock()
	c := d.cfg
	d.mu.Unlock()
	if d.traffic == nil {
		return &MapResult{Step: mapStepSecs, To: time.Now().Unix(), Networks: map[string]*MapSeries{}, WANs: map[string]*MapSeries{}, VPNs: []MapVPN{}, Internet: newSeries(), Devices: map[string]*MapDevice{}}
	}
	to, steps, names := d.traffic.Snapshot()
	out := &MapResult{Step: mapStepSecs, To: to, Networks: map[string]*MapSeries{}, WANs: map[string]*MapSeries{}, VPNs: []MapVPN{}, Internet: newSeries(), Devices: map[string]*MapDevice{}}

	netOf := func(a netip.Addr) string {
		if c == nil {
			return ""
		}
		for i := range c.Networks {
			if c.Networks[i].Address.Contains(a) {
				return c.Networks[i].Name
			}
		}
		return ""
	}
	addrOf := func(who string) (netip.Addr, bool) {
		if l := names[who]; len(l) > 0 {
			return l[len(l)-1], true
		}
		a, err := netip.ParseAddr(who)
		return a, err == nil
	}
	ns := func(name string) *MapSeries {
		if out.Networks[name] == nil {
			out.Networks[name] = newSeries()
		}
		return out.Networks[name]
	}

	last := len(steps) - 1
	for k, step := range steps {
		for who, du := range step {
			down, up := du[0], du[1]
			if who != "" {
				dev := out.Devices[who]
				if dev == nil {
					dev = &MapDevice{}
					out.Devices[who] = dev
				}
				dev.Down += down
				dev.Up += up
				if k == last {
					dev.DownNow, dev.UpNow = down, up
				}
			}
			name := "other"
			if who != "" {
				if a, ok := addrOf(who); ok {
					if n := netOf(a); n != "" {
						name = n
					}
				}
			}
			s := ns(name)
			s.Down[k] += down
			s.Up[k] += up
		}
	}

	if c != nil {
		for i := range c.WANs {
			w := &c.WANs[i]
			s := d.iface.series(w.Dev())
			out.WANs[w.ID()] = s
			for k := range s.Down {
				out.Internet.Down[k] += s.Down[k]
				out.Internet.Up[k] += s.Up[k]
			}
		}
		for _, v := range vpnIfaces(c) {
			out.VPNs = append(out.VPNs, MapVPN{Name: v.name, Kind: v.kind, Series: d.iface.series(v.dev)})
		}
	}
	return out
}
