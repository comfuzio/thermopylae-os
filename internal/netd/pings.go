package netd

import (
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/ping"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

// OpenPings keeps the history of the health check's pings next to the
// configurations, which survive updates, and writes it out once a minute.
func (d *Daemon) OpenPings() {
	p, err := ping.Open(filepath.Join(d.Store.Dir, "ping"))
	if err != nil {
		log.Printf("ping history: %v", err)
		return
	}
	d.Pings = p
	go func() {
		for range time.Tick(time.Minute) {
			if err := p.Flush(); err != nil {
				log.Printf("ping history: %v", err)
			}
		}
	}()
	// systemd stops us with SIGTERM, before an update's restart, too. Routing
	// needs nothing from us at that moment, so write the history and end.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		<-stop
		d.saveStatistics()
		if err := p.Close(); err != nil {
			log.Printf("ping history: %v", err)
		}
		os.Exit(0)
	}()
}

// PingHistory returns latency, jitter and loss of every path the health check
// watches: to each target it pings and, for a WAN, to its gateway.
func (d *Daemon) PingHistory(span string) (*ping.History, error) {
	if _, ok := ping.Ranges[span]; !ok {
		return nil, &rpc.Error{Text: "the range must be one of 1h, 1d, 7d, 30d, 1y", Code: 400}
	}
	d.mu.Lock()
	var want []ping.Want
	if d.cfg != nil {
		for _, w := range d.cfg.WANs {
			if len(w.Check) == 0 {
				continue // not checked, see watch
			}
			want = append(want, ping.Want{Key: ping.Key{Path: w.ID(), Target: "gateway"}, Kind: "wan"})
			for _, t := range w.Check {
				want = append(want, ping.Want{Key: ping.Key{Path: w.ID(), Target: t.String()}, Kind: "wan"})
			}
		}
		for _, v := range d.cfg.VPNs {
			for _, t := range v.Check {
				want = append(want, ping.Want{Key: ping.Key{Path: v.Name, Target: t.String()}, Kind: "vpn"})
			}
		}
	}
	d.mu.Unlock()
	return d.Pings.Read(span, want)
}
