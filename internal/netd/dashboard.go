package netd

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/compile"
	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/load"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
	"github.com/comfuzio/thermopylae-os/internal/traffic"
)

// What the dashboard shows beside the status: how busy the router is, whether
// its services run, and which device uses the most traffic.

// Measure begins to record. Routing needs nothing of it: if it fails, the
// dashboard says so and everything else goes on.
func (d *Daemon) Measure() {
	d.traffic = traffic.New()
	d.iface = newIfRing()
	d.readStatistics()
	go d.load.Run(context.Background())
	go func() {
		for range time.Tick(saveEvery) {
			d.saveStatistics()
		}
	}()
	// The interface counters, for the per-WAN and per-VPN lines of the map.
	go func() {
		for {
			d.sampleInterfaces()
			time.Sleep(time.Minute)
		}
	}()
	go func() {
		for said := ""; ; time.Sleep(time.Minute) {
			d.watching.Store(true)
			err := d.traffic.Watch(context.Background(), d.home)
			d.watching.Store(false)
			if err != nil && err.Error() != said {
				said = err.Error()
				log.Printf("the traffic of devices is not counted, trying again: %v", err)
			}
		}
	}()
}

// span checks how far back somebody wants to look: an hour, or whole days.
func span(hours int) error {
	if hours != 1 && (hours < 24 || hours%24 != 0 || hours > config.MaxStatisticsDays*24) {
		return &rpc.Error{Text: fmt.Sprintf("hours must be 1, or 24 for each day, up to %d days", config.MaxStatisticsDays), Code: 400}
	}
	return nil
}

// Load tells how busy the router was; 0 hours are a day.
func (d *Daemon) Load(hours int) (*load.History, error) {
	if err := span(cmp.Or(hours, 24)); err != nil {
		return nil, err
	}
	h := d.load.History(hours / 24)
	return &h, nil
}

// Usage tells which devices exchanged the most with the internet.
func (d *Daemon) Usage(hours int) (*traffic.Usage, error) {
	if err := span(hours); err != nil {
		return nil, err
	}
	u := d.traffic.Top(time.Duration(hours)*time.Hour, 10)
	u.Counting = d.watching.Load() && kernelCounts(countFile)
	return &u, nil
}

// countFile is the kernel's switch for counting the bytes of connections. In a
// container it begins turned off, whatever the host has.
const countFile = "/proc/sys/net/netfilter/nf_conntrack_acct"

func kernelCounts(file string) bool {
	b, err := os.ReadFile(file)
	return err == nil && strings.TrimSpace(string(b)) == "1"
}

// secondAddresses leads from the IPv6 address of each device of a WireGuard
// server to its IPv4 address.
func secondAddresses(c *config.Config) map[netip.Addr]netip.Addr {
	out := map[netip.Addr]netip.Addr{}
	if c == nil {
		return out
	}
	for i := range c.WireGuard {
		w := &c.WireGuard[i]
		for _, p := range w.Peers {
			out[w.Address6(p.Address)] = p.Address
		}
	}
	return out
}

// home collects what the traffic counter must know about the networks.
func (d *Daemon) home() traffic.Home {
	d.mu.Lock()
	c := d.cfg
	d.mu.Unlock()
	h := traffic.Home{Router: map[netip.Addr]bool{}, MACs: map[netip.Addr]string{}, Second: secondAddresses(c)}
	devs := homeDevs(c)
	list, _ := net.Interfaces()
	for _, i := range list {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			p, err := netip.ParsePrefix(a.String())
			if err != nil {
				continue
			}
			h.Router[p.Addr()] = true
			if slices.Contains(devs, i.Name) && !p.Addr().IsLinkLocalUnicast() {
				h.Networks = append(h.Networks, p.Masked())
			}
		}
	}
	out, err := run("", "ip", "-j", "neigh", "show")
	var near []struct {
		IP  netip.Addr `json:"dst"`
		Dev string     `json:"dev"`
		MAC string     `json:"lladdr"`
	}
	if err == nil && json.Unmarshal(out, &near) == nil {
		for _, n := range near {
			if n.MAC != "" && slices.Contains(devs, n.Dev) {
				h.MACs[n.IP] = n.MAC
			}
		}
	}
	return h
}

// homeDevs are the interfaces with your own devices behind them.
func homeDevs(c *config.Config) (out []string) {
	if c == nil {
		return nil
	}
	for i := range c.Networks {
		out = append(out, c.Networks[i].Dev())
	}
	for _, w := range c.Servers() {
		out = append(out, w.Dev())
	}
	return out
}

// ServiceState is one part of the router that must run with this configuration.
type ServiceState struct {
	Name     string `json:"name"`  // dns, dhcp, ipv6, tv, undo, alerts, wireguard, or that of a package
	State    string `json:"state"` // on, starting, failed, stopped
	Since    string `json:"since,omitempty"`
	Restarts int    `json:"restarts,omitempty"` // by itself, after a failure
}

type wanted struct{ name, unit string }

// servicesOf returns what must run, the important ones first.
func servicesOf(c *config.Config, ipv6 bool) (out []wanted) {
	out = append(out, wanted{"dns", "thermo-dns.service"})
	if compile.HasDHCP(c) {
		out = append(out, wanted{"dhcp", "thermo-dhcp.service"})
	}
	if ipv6 {
		out = append(out, wanted{"ipv6", "thermo-ra.service"})
	}
	if c.TVWAN() != nil {
		out = append(out, wanted{"tv", "thermo-tv.service"})
	}
	out = append(out, wanted{"undo", "thermo-guard.service"}, wanted{"alerts", "thermo-alerts.service"})
	for _, p := range c.Packages {
		if p.Name == "zabbix" && c.Zabbix == nil {
			continue // it has nothing to do yet
		}
		out = append(out, wanted{p.Name, "thermo-" + p.Name + ".service"})
	}
	return out
}

// Services tells whether every part runs that this configuration needs.
func (d *Daemon) Services() []ServiceState {
	d.mu.Lock()
	c, ipv6 := d.cfg, d.announces
	d.mu.Unlock()
	if c == nil {
		return []ServiceState{}
	}
	want := servicesOf(c, ipv6)
	var units []string
	for _, w := range want {
		units = append(units, w.unit)
	}
	out := serviceStates(want, unitProperties(units))
	if on := c.Servers(); len(on) > 0 {
		w := ServiceState{Name: "wireguard", State: "on"}
		for _, x := range on {
			if index(x.Dev()) == "" {
				w.State = "stopped"
			}
		}
		out = append(out, w)
	}
	return out
}

// ServiceWish is what somebody wants a service to do.
type ServiceWish struct {
	Name   string `json:"name"`
	Action string `json:"action"` // start, stop, restart
}

// Service starts, stops or restarts one part of the router by hand. One that was
// stopped stays so until somebody starts it, a change of the settings needs it
// again, or the router restarts.
func (d *Daemon) Service(w ServiceWish) error {
	d.mu.Lock()
	c, ipv6 := d.cfg, d.announces
	d.mu.Unlock()
	unit, err := serviceUnit(c, ipv6, w)
	if err != nil {
		return err
	}
	if w.Action != "stop" {
		// Or systemd refuses one that failed too often in a short time.
		run("", "systemctl", "reset-failed", unit)
	}
	log.Printf("service %s: %s, asked by hand", w.Name, w.Action)
	return service(w.Action, unit)
}

func serviceUnit(c *config.Config, ipv6 bool, w ServiceWish) (string, error) {
	if !slices.Contains([]string{"start", "stop", "restart"}, w.Action) {
		return "", &rpc.Error{Text: "the action must be start, stop or restart", Code: 400}
	}
	if c != nil {
		for _, x := range servicesOf(c, ipv6) {
			if x.name != w.Name {
				continue
			}
			if x.name == "undo" && w.Action == "stop" {
				return "", &rpc.Error{Text: "undo cannot be stopped: it takes back a change that locks you out", Code: 422}
			}
			return x.unit, nil
		}
	}
	return "", &rpc.Error{Text: fmt.Sprintf("this router has no service %q", w.Name), Code: 404}
}

func serviceStates(want []wanted, props map[string]map[string]string) []ServiceState {
	out := []ServiceState{}
	for _, w := range want {
		p := props[w.unit]
		s := ServiceState{Name: w.name, State: "stopped"}
		s.Restarts, _ = strconv.Atoi(p["NRestarts"])
		switch {
		case p["ActiveState"] == "failed" || p["SubState"] == "auto-restart":
			s.State = "failed"
		case p["ActiveState"] == "active":
			s.State = "on"
			if t, err := time.Parse("Mon 2006-01-02 15:04:05 MST", p["ActiveEnterTimestamp"]); err == nil {
				s.Since = t.UTC().Format(time.RFC3339)
			}
		case p["ActiveState"] == "activating" || p["ActiveState"] == "reloading":
			s.State = "starting"
		}
		out = append(out, s)
	}
	return out
}
