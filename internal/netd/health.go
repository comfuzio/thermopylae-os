package netd

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/ping"
	"github.com/comfuzio/thermopylae-os/internal/suricata"
)

const (
	checkEvery = 2 * time.Second
	failAfter  = 3
	riseAfter  = 5
)

// monitor starts one health check per WAN and VPN. The caller holds the lock.
func (d *Daemon) monitor() {
	ctx, cancel := context.WithCancel(context.Background())
	d.stop = cancel
	d.startLoops(ctx)
	if len(d.cfg.Servers()) > 0 {
		go d.watchServers(ctx, d.cfg)
	}
	for _, e := range d.cfg.Egress() {
		go d.watch(ctx, e)
	}
	for _, v := range d.cfg.VPNs {
		go d.resolve(ctx, v)
	}
	if d.cfg.Package("tailscale") == "" || d.missing["tailscale"] != "" {
		d.tailnet = nil
	} else {
		if d.tailnet == nil {
			d.tailnet = &TailscaleStatus{State: "starting", Address: []string{}}
		}
		go d.tailscale(ctx, tailscalePrefs(d.cfg), d.cfg.TailscaleRange())
	}
	if d.cfg.Package("netbird") == "" || d.missing["netbird"] != "" {
		d.mesh, d.netbirdLink = nil, ""
	} else {
		// packages() has just started it, also after it was stopped.
		d.mesh = &NetBirdStatus{State: "starting"}
		go d.netbird(ctx, netbirdWanted(d.cfg))
	}
	if d.cfg.Package("zerotier") == "" || d.missing["zerotier"] != "" {
		d.zt = nil
	} else {
		if d.zt == nil {
			d.zt = &ZeroTierStatus{State: "starting", Networks: []ZeroTierNetwork{}}
		}
		go d.zerotier(ctx, d.cfg)
	}
	if d.cfg.Zabbix != nil && d.missing["zabbix"] == "" {
		go d.reportZabbix(ctx)
	}
	if d.cfg.Package("crowdsec") == "" || d.missing["crowdsec"] != "" {
		d.guards = nil
	} else {
		if d.guards == nil {
			d.guards = &CrowdSecStatus{State: "starting", Noticed: []BlockedEntry{}}
		}
		go d.crowdsec(ctx, d.cfg)
	}
	if d.cfg.Package("suricata") == "" || d.missing["suricata"] != "" {
		d.ids = nil
	} else {
		if d.ids == nil {
			d.ids = &SuricataStatus{State: "starting", Mode: d.cfg.SuricataMode(), Alerts: []suricata.Alert{}}
		}
		go d.suricata(ctx)
	}
}

func (d *Daemon) watch(ctx context.Context, w config.Egress) {
	if len(w.Check) == 0 {
		return // a service of the provider: it works while it has an address
	}
	tick := time.NewTicker(checkEvery)
	defer tick.Stop()
	count := 0 // consecutive results that contradict the current state
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		d.mu.Lock()
		connected := ctx.Err() == nil && d.connected(w.Name)
		var gw netip.Addr
		if c := d.cfg.WAN(w.Name); c != nil && connected {
			gw = d.gateway(*c)
		}
		d.mu.Unlock()
		if !connected {
			count = 0
			continue
		}
		ok := probe(w, gw, d.Pings)
		d.mu.Lock()
		if ctx.Err() != nil {
			d.mu.Unlock()
			return
		}
		if !ok { // the failure counts all the same: the next check shows whether this helped
			d.restore(w.Name)
		}
		if ok != d.down[w.Name] { // agrees with what we believe
			count = 0
		} else if count++; (ok && count >= riseAfter) || (!ok && count >= failAfter) {
			d.down[w.Name], count = !ok, 0
			d.refresh()
		}
		d.mu.Unlock()
	}
}

// probe pings the targets through this path only: the mark selects its routing
// table, so a dead WAN cannot look healthy through another one. The answers,
// and one from the WAN's gateway if it has one, go into the ping history; the
// gateway does not count for health, the provider's own may not answer.
func probe(w config.Egress, gw netip.Addr, history *ping.Store) bool {
	targets := append([]netip.Addr(nil), w.Check...)
	if gw.IsValid() {
		targets = append(targets, gw)
	}
	got := make([]ping.Sample, len(targets))
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Go(func() {
			out, err := pinger(w, t)
			got[i] = ping.Sample{Key: ping.Key{Path: w.Name, Target: t.String()}, Lost: true}
			if i == len(w.Check) {
				got[i].Key.Target = "gateway"
			}
			if err == nil {
				got[i].RTT, got[i].Lost = rtt(out)
			}
		})
	}
	wg.Wait()
	history.Add(got...)
	for _, s := range got[:len(w.Check)] {
		if !s.Lost {
			return true
		}
	}
	return false
}

// pinger sends one ping. Tests replace it.
var pinger = func(w config.Egress, t netip.Addr) ([]byte, error) {
	return run("", "ping", "-n", "-q", "-c", "1", "-W", "1", "-I", w.Dev, "-m", fmt.Sprint(w.Path), t.String())
}

// rtt reads the time from ping's summary, such as
// "rtt min/avg/max/mdev = 11.271/11.271/11.271/0.000 ms". lost is true if there
// is none: then the answer did not come.
func rtt(out []byte) (ms float64, lost bool) {
	_, after, ok := strings.Cut(string(out), "min/avg/max")
	if !ok {
		return 0, true
	}
	_, after, ok = strings.Cut(after, "= ")
	f := strings.Split(after, "/")
	if !ok || len(f) < 2 {
		return 0, true
	}
	v, err := strconv.ParseFloat(f[1], 64)
	if err != nil || v < 0 {
		return 0, true
	}
	return v, false
}

type PortStatus struct {
	Name  string `json:"name"`
	MAC   string `json:"mac"`
	State string `json:"state"`
	Role  string `json:"role"` // empty if not configured
	// In Mbit/s: what the link has now, if it is up and the card tells, and
	// what the card can be set to.
	Speed  int   `json:"speed,omitempty"`
	Half   bool  `json:"half,omitempty"` // half duplex
	Speeds []int `json:"speeds,omitempty"`
	// A cable connects this port to another one of the same network.
	Loop *LoopStatus `json:"loop,omitempty"`
}

type WANStatus struct {
	Name    string `json:"name"`
	Port    string `json:"port"`
	Service bool   `json:"service,omitempty"` // voice or TV, not the internet
	Address string `json:"address"`
	Gateway string `json:"gateway"`
	Up      bool   `json:"up"`
	Problem string `json:"problem,omitempty"` // why there is no connection, if we know
	// IPv6, if the WAN has it turned on and the provider sent it.
	Address6 string `json:"address6,omitempty"`
	Prefix6  string `json:"prefix6,omitempty"`
	Up6      bool   `json:"up6,omitempty"`
}

// NetworkStatus tells what IPv6 a network has, or why it has none.
type NetworkStatus struct {
	Name   string   `json:"name"`
	IPv6   []string `json:"ipv6"`
	NoIPv6 string   `json:"no_ipv6,omitempty"`
}

type VPNStatus struct {
	Name     string `json:"name"`
	Address  string `json:"address"`
	Endpoint string `json:"endpoint"`
	Up       bool   `json:"up"`
}

type Status struct {
	Gen       int               `json:"gen"`
	Confirmed int               `json:"confirmed"`
	Mode      string            `json:"mode"`
	Ports     []PortStatus      `json:"ports"`
	WANs      []WANStatus       `json:"wans"`
	Lines     []Line            `json:"lines"` // every VLAN of every provider, see service.go
	VPNs      []VPNStatus       `json:"vpns"`
	Networks  []NetworkStatus   `json:"networks"`
	Tailscale *TailscaleStatus  `json:"tailscale,omitempty"`
	NetBird   *NetBirdStatus    `json:"netbird,omitempty"`
	ZeroTier  *ZeroTierStatus   `json:"zerotier,omitempty"`
	CrowdSec  *CrowdSecStatus   `json:"crowdsec,omitempty"`
	Suricata  *SuricataStatus   `json:"suricata,omitempty"`
	WireGuard []WireGuardStatus `json:"wireguard,omitempty"` // the servers
	System    *SystemStatus     `json:"system,omitempty"`    // missing where the system is not updated from here
	// Missing while the configuration has no network for containers.
	Containers *ContainersStatus `json:"containers,omitempty"`
	Arch       string            `json:"arch"`
	Disks      []DiskStatus      `json:"disks,omitempty"` // for the data of containers
	GameCache  *GameCacheStatus  `json:"game_cache,omitempty"`
	// Controllers of access points and switches, in the order of the configuration.
	Controllers []ControllerStatus `json:"controllers,omitempty"`
	Tunnel      *TunnelStatus      `json:"tunnel,omitempty"`
	Emergency   *Emergency         `json:"emergency,omitempty"`
}

// WithoutSecrets returns a copy for programs that may only look.
func (s Status) WithoutSecrets() *Status {
	if s.Tailscale != nil {
		t := *s.Tailscale
		t.LoginURL = ""
		s.Tailscale = &t
	}
	if s.NetBird != nil {
		b := *s.NetBird
		b.LoginURL = ""
		s.NetBird = &b
	}
	return &s
}

func (d *Daemon) Status() (*Status, error) {
	ls, err := links()
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	s := &Status{Arch: runtime.GOARCH, Gen: d.state.Gen, Mode: d.state.Mode, Confirmed: d.Store.Confirmed(),
		Ports: []PortStatus{}, WANs: []WANStatus{}, Lines: d.lines(ls), VPNs: []VPNStatus{}, Networks: []NetworkStatus{}, Tailscale: d.tailnet, NetBird: d.mesh, ZeroTier: d.zt, CrowdSec: d.guards, Suricata: d.ids, System: d.system, WireGuard: d.wireguardStatus(d.cfg), Emergency: d.emergency}
	for _, l := range ls {
		if l.nic() {
			p := PortStatus{Name: l.Name, MAC: l.mac(), State: l.State, Speeds: d.speeds(l.Name)}
			if l.State == "UP" {
				p.Speed = max(0, sysInt(l.Name, "speed"))
				b, _ := os.ReadFile(filepath.Join(sysNet, l.Name, "duplex"))
				p.Half = strings.TrimSpace(string(b)) == "half"
			}
			if d.cfg != nil {
				if c := d.cfg.Port(l.Name); c != nil {
					p.Role = c.Role
				}
				if vlans, with := d.guard.Blocked(l.Name); len(vlans) > 0 {
					p.Loop = &LoopStatus{With: with}
					for _, v := range vlans {
						p.Loop.Networks = append(p.Loop.Networks, networkOf(d.cfg, v))
					}
				}
			}
			s.Ports = append(s.Ports, p)
		}
	}
	if d.cfg != nil && slices.ContainsFunc(d.cfg.Networks, func(n config.Network) bool { return n.Containers() }) {
		s.Containers = containerStatus(d.cfg)
	}
	if d.cfg != nil {
		s.Disks, s.GameCache, s.Controllers, s.Tunnel = diskStatus(d.cfg), d.gameCacheStatus(), d.controllerStatus(), d.tunnelStatus()
		for _, w := range d.cfg.WANs {
			a := w.Address
			if w.Addressing != "static" {
				a = d.leases[w.ID()].Address
			}
			// When a line drops, its address goes a moment before we call it down.
			x := WANStatus{Name: w.ID(), Port: w.Port, Service: w.Service(), Up: d.live[w.ID()] && a.IsValid(), Problem: d.problems[w.ID()]}
			if a.IsValid() {
				x.Address, x.Gateway = a.String(), d.gateway(w).String()
			}
			if l := d.leases6[w.ID()]; w.HasIPv6() {
				if l.Address.IsValid() {
					x.Address6 = l.Address.String()
				}
				if l.Prefix.IsValid() {
					x.Prefix6 = l.Prefix.String()
				}
				x.Up6 = x.Up && d.live6[w.ID()]
			}
			s.WANs = append(s.WANs, x)
		}
		for _, v := range d.cfg.VPNs {
			s.VPNs = append(s.VPNs, VPNStatus{v.Name, v.Address.String(), v.Endpoint, d.live[v.Name]})
		}
		for i := range d.cfg.Networks {
			n := &d.cfg.Networks[i]
			x := NetworkStatus{Name: n.Name, IPv6: []string{}}
			for _, p := range d.nets6[n.Name] {
				x.IPv6 = append(x.IPv6, p.String())
			}
			if n.IPv6 != nil && len(x.IPv6) == 0 {
				x.NoIPv6 = d.cfg.NoIPv6(n)
				if x.NoIPv6 == "" {
					x.NoIPv6 = noPrefix(d.leases6, n.IPv6.Subnet)
				}
			}
			s.Networks = append(s.Networks, x)
		}
	}
	return s, nil
}

// noPrefix says why a network that wants IPv6 got no /64, when the
// configuration allows it: what the WANs learned decides.
func noPrefix(leases map[string]Lease6, subnet int) string {
	why := "waiting for a prefix from the provider"
	for _, l := range leases {
		if l.Prefix.IsValid() {
			return fmt.Sprintf("subnet %d does not fit into the prefix the provider gave", subnet)
		}
		if l.Address.IsValid() {
			// Common behind another router that does not delegate prefixes.
			why = "the provider gave an address but no prefix"
		}
	}
	return why
}
