package netd

import (
	"context"
	"fmt"
	"net/netip"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

const (
	checkEvery = 2 * time.Second
	failAfter  = 3
	riseAfter  = 5
)

// monitor starts one health check per WAN. The caller holds the lock.
func (d *Daemon) monitor() {
	ctx, cancel := context.WithCancel(context.Background())
	d.stop = cancel
	for _, w := range d.cfg.WANs {
		go d.watch(ctx, w)
	}
}

func (d *Daemon) watch(ctx context.Context, w config.WAN) {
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
		connected := d.gateway(w).IsValid()
		d.mu.Unlock()
		if !connected {
			count = 0
			continue
		}
		ok := probe(w)
		d.mu.Lock()
		if ctx.Err() != nil {
			d.mu.Unlock()
			return
		}
		if ok != d.down[w.Port] { // agrees with what we believe
			count = 0
		} else if count++; (ok && count >= riseAfter) || (!ok && count >= failAfter) {
			d.down[w.Port], count = !ok, 0
			d.refresh()
		}
		d.mu.Unlock()
	}
}

// probe pings the targets through this WAN only: the mark selects its routing
// table, so a dead WAN cannot look healthy through another one.
func probe(w config.WAN) bool {
	got := make(chan bool, len(w.Check))
	for _, t := range w.Check {
		go func(t netip.Addr) {
			_, err := run("", "ping", "-n", "-q", "-c", "1", "-W", "1", "-I", w.Port, "-m", fmt.Sprint(w.Path), t.String())
			got <- err == nil
		}(t)
	}
	for range w.Check {
		if <-got {
			return true
		}
	}
	return false
}

type PortStatus struct {
	Name  string `json:"name"`
	MAC   string `json:"mac"`
	State string `json:"state"`
	Role  string `json:"role"` // empty if not configured
}

type WANStatus struct {
	Port    string `json:"port"`
	Address string `json:"address"`
	Gateway string `json:"gateway"`
	Up      bool   `json:"up"`
}

type Status struct {
	Gen       int          `json:"gen"`
	Confirmed int          `json:"confirmed"`
	Mode      string       `json:"mode"`
	Ports     []PortStatus `json:"ports"`
	WANs      []WANStatus  `json:"wans"`
}

func (d *Daemon) Status() (*Status, error) {
	ls, err := links()
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	s := &Status{Gen: d.state.Gen, Mode: d.state.Mode, Confirmed: d.Store.Confirmed()}
	for _, l := range ls {
		if l.nic() {
			p := PortStatus{Name: l.Name, MAC: l.mac(), State: l.State}
			if d.cfg != nil {
				if c := d.cfg.Port(l.Name); c != nil {
					p.Role = c.Role
				}
			}
			s.Ports = append(s.Ports, p)
		}
	}
	if d.cfg != nil {
		for _, w := range d.cfg.WANs {
			a := w.Address
			if w.Addressing == "dhcp" {
				a = d.leases[w.Port].Address
			}
			x := WANStatus{Port: w.Port, Up: d.live[w.Port]}
			if a.IsValid() {
				x.Address, x.Gateway = a.String(), d.gateway(w).String()
			}
			s.WANs = append(s.WANs, x)
		}
	}
	return s, nil
}
