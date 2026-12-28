package netd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

// TunnelStatus tells whether the tunnel reaches Cloudflare. Whether the
// services behind it answer, only a visit shows.
type TunnelStatus struct {
	Connections int `json:"connections"` // to Cloudflare; usually four, 0 while there are none
}

// checkTunnel asks cloudflared itself, on the port that only the router reaches.
func (d *Daemon) checkTunnel(c *config.Config) {
	var s *TunnelStatus
	if c != nil && c.Tunnel != nil {
		s = &TunnelStatus{}
		if x := c.Container(c.Tunnel.Container); x != nil && !x.Stopped {
			client := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true},
				CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			if r, err := client.Get(fmt.Sprintf("http://%s:%d/ready", x.Address, config.TunnelMetrics)); err == nil {
				b, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
				r.Body.Close()
				var v struct {
					Ready int `json:"readyConnections"`
				}
				if json.Unmarshal(b, &v) == nil && r.StatusCode == http.StatusOK {
					s.Connections = min(max(v.Ready, 0), 100)
				}
			}
		}
	}
	d.mu.Lock()
	if d.cfg == c {
		d.tunnel = s
	}
	d.mu.Unlock()
}

// tunnelStatus follows the configuration at once: the last answer may belong to
// one that is gone, and a new tunnel was not asked yet. The caller holds the lock.
func (d *Daemon) tunnelStatus() *TunnelStatus {
	if d.cfg == nil || d.cfg.Tunnel == nil {
		return nil
	}
	if d.tunnel == nil {
		return &TunnelStatus{}
	}
	return d.tunnel
}
