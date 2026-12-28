package netd

// The settings of the Zabbix agent, and what it tells about the router.
// SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"context"
	"encoding/json"
	"log"
	"math"
	"os"
	"os/user"
	"strconv"
	"syscall"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/ping"
	"github.com/comfuzio/thermopylae-os/internal/zabbix"
)

const zabbixEvery = 30 * time.Second

// zabbixSettings writes what the agent reads, and tells if that changed.
// Without a server it has nothing to do, and its service waits.
func (d *Daemon) zabbixSettings(c *config.Config) bool {
	if c.Package("zabbix") == "" || c.Zabbix == nil {
		os.RemoveAll(zabbix.Dir)
		return false
	}
	g, err := user.LookupGroup(zabbix.Group)
	if err != nil {
		log.Printf("zabbix: %v", err)
		return false
	}
	gid, _ := strconv.Atoi(g.Gid)
	changed := false
	for _, f := range []struct{ path, text string }{{zabbix.KeyFile, c.Zabbix.Key + "\n"}, {zabbix.ConfigFile, zabbix.Settings(c)}} {
		x, err := writeFileMode(f.path, []byte(f.text), 0o640)
		if err == nil {
			err = os.Chown(f.path, 0, gid)
		}
		if err != nil {
			log.Printf("zabbix: %v", err)
		}
		changed = changed || x
	}
	return changed
}

// reportZabbix keeps the router's own values fresh for the agent.
func (d *Daemon) reportZabbix(ctx context.Context) {
	for {
		if r, err := d.zabbixReport(); err != nil {
			log.Printf("zabbix: %v", err)
		} else if b, err := json.Marshal(r); err == nil && ctx.Err() == nil {
			if _, err := writeFile(zabbix.ReportFile, b); err != nil {
				log.Printf("zabbix: %v", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(zabbixEvery):
		}
	}
}

func (d *Daemon) zabbixReport() (*zabbix.Report, error) {
	s, err := d.Status()
	if err != nil {
		return nil, err
	}
	r := &zabbix.Report{Time: time.Now().Unix(), Generation: s.Gen, Temperature: d.load.Temperature(),
		WANs: []zabbix.Path{}, VPNs: []zabbix.Path{}, Ports: []zabbix.Port{}, Services: []zabbix.Part{}}
	if s.System != nil {
		r.Version, r.Update = s.System.Version, s.System.Update
		if s.System.Ready != "" {
			r.Update = s.System.Ready
		}
	}
	if p, err := d.Store.Pending(); err == nil && p != nil {
		r.Unconfirmed = 1
	}
	var fs syscall.Statfs_t
	if syscall.Statfs(d.Store.Dir, &fs) == nil {
		r.Space = &zabbix.Space{Total: int64(fs.Blocks) * int64(fs.Bsize), Free: int64(fs.Bavail) * int64(fs.Bsize)}
	}
	h, _ := d.PingHistory("1h")
	for _, w := range s.WANs {
		r.WANs = append(r.WANs, zabbixPath(w.Name, w.Up, h, r.Time))
	}
	for _, v := range s.VPNs {
		r.VPNs = append(r.VPNs, zabbixPath(v.Name, v.Up, h, r.Time))
	}
	for _, p := range s.Ports {
		r.Ports = append(r.Ports, zabbix.Port{Name: p.Name, Up: bit(p.State == "UP"), Speed: p.Speed})
	}
	for _, x := range d.Services() {
		n := 1
		switch x.State {
		case "failed":
			n = 2
		case "stopped":
			n = 0
		}
		r.Services = append(r.Services, zabbix.Part{Name: x.Name, State: n})
	}
	r.Sort()
	return r, nil
}

func bit(b bool) int {
	if b {
		return 1
	}
	return 0
}

// zabbixPath adds delay and loss of the last five minutes: those of the target
// that answers best, as one that is down says nothing about the line.
func zabbixPath(name string, up bool, h *ping.History, now int64) zabbix.Path {
	out := zabbix.Path{Name: name, Up: bit(up)}
	if h == nil {
		return out
	}
	for _, s := range h.Series {
		if s.Path != name || s.Target == "gateway" {
			continue
		}
		sent, lost, sum := 0, 0, 0.0
		for _, p := range s.Points {
			if p.Time > now-300 {
				sent, lost, sum = sent+p.Sent, lost+p.Lost, sum+p.RTT*float64(p.Sent-p.Lost)
			}
		}
		if sent == 0 {
			continue
		}
		loss := math.Round(1000*float64(lost)/float64(sent)) / 10
		if out.Loss != nil && *out.Loss <= loss {
			continue
		}
		out.Loss, out.Delay = &loss, nil
		if sent > lost {
			delay := math.Round(100*sum/float64(sent-lost)) / 100
			out.Delay = &delay
		}
	}
	return out
}
