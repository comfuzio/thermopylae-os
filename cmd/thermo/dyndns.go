package main

import (
	"context"
	"log"
	"net/netip"
	"sync"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/alerts"
	"github.com/comfuzio/thermopylae-os/internal/dyndns"
	"github.com/comfuzio/thermopylae-os/internal/netd"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

// names keeps the names of dynamic DNS up to date. It lives in the service of
// the alerts, which already reads the router's state and talks to services
// outside, without any rights.
var names nameKeeper

type nameKeeper struct {
	mu   sync.Mutex
	up   *dyndns.Updater
	wake chan struct{}
}

func (n *nameKeeper) updater() *dyndns.Updater {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.up
}

func (n *nameKeeper) list() []dyndns.State {
	if u := n.updater(); u != nil {
		return u.States()
	}
	return []dyndns.State{}
}

func (n *nameKeeper) again(host string) bool {
	u := n.updater()
	if u == nil || !u.Again(host) {
		return false
	}
	select {
	case n.wake <- struct{}{}:
	default:
	}
	return true
}

// keepNames runs for as long as the service. It is apart from the alerts, so
// that a slow service holds up neither.
func keepNames(dir string, stuck chan<- alerts.Alert) {
	dyndns.Agent = "thermopylae-os Router/" + version + " https://thermopylae-os.eu"
	u := dyndns.Open(dir)
	u.Send = func(ctx context.Context, x dyndns.Update) error { return dyndns.Send(ctx, x, nil) }
	u.Outside = func(_ context.Context, wan string) (a netip.Addr, err error) {
		return a, rpc.Call(rpc.NetdAPI, "outside", wan, &a, 20*time.Second)
	}
	names.mu.Lock()
	names.up, names.wake = u, make(chan struct{}, 1)
	names.mu.Unlock()
	gen, list, tiers := -1, []dyndns.Name(nil), map[string]int{}
	for {
		var st netd.Status
		if err := rpc.Call(rpc.NetdAPI, "status", nil, &st, 10*time.Second); err == nil {
			if st.Gen != gen {
				if st.Gen == 0 { // the safe configuration
					gen, list = 0, nil
				} else if c, _, err := disk.Load(st.Gen); err == nil {
					gen, list = st.Gen, c.DynDNS
					clear(tiers)
					for _, w := range c.WANs {
						tiers[w.ID()] = max(w.Tier, 1)
					}
				} else {
					log.Printf("configuration %d: %v", st.Gen, err)
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			for _, host := range u.Round(ctx, time.Now(), list, linesOf(&st, tiers)) {
				a := alerts.Alert{Kind: alerts.DynDNSStuck, Subject: host, Level: "warning", Text: "the name " + host + " no longer follows the internet address: its service refuses the update, or cannot be reached"}
				select {
				case stuck <- a:
				default:
				}
			}
			cancel()
		}
		select {
		case <-names.wake:
		case <-time.After(10 * time.Second):
		}
	}
}

// linesOf are the internet connections, those that the router prefers first.
func linesOf(st *netd.Status, tiers map[string]int) (out []dyndns.Line) {
	addr := func(s string) netip.Addr {
		p, _ := netip.ParsePrefix(s)
		return p.Addr()
	}
	for _, w := range st.WANs {
		if w.Service {
			continue
		}
		l := dyndns.Line{Name: w.Name, Up: w.Up, V4: addr(w.Address), V6: addr(w.Address6)}
		if !l.V6.IsValid() && w.Prefix6 != "" {
			// The provider sent only a subnet: the router has an address of it on its networks.
			if p, err := netip.ParsePrefix(w.Prefix6); err == nil {
				for _, n := range st.Networks {
					for _, x := range n.IPv6 {
						if a := addr(x); !l.V6.IsValid() && p.Contains(a) {
							l.V6 = a
						}
					}
				}
			}
		}
		out = append(out, l)
	}
	dyndns.Order(out, func(name string) int { return tiers[name] })
	return out
}
