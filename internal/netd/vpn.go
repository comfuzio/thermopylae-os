package netd

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/netip"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

// vpnPlan changes whenever a tunnel has to be rebuilt. It is a hash, because it
// is stored and contains the keys.
func vpnPlan(c *config.Config, v config.VPN) string {
	b, _ := json.Marshal(v)
	return fmt.Sprintf("%x", sha256.Sum256(append(b, byte(c.Path(v.Via)))))
}

func wgConf(c *config.Config, v config.VPN) string {
	s := fmt.Sprintf("[Interface]\nPrivateKey = %s\n", v.PrivateKey)
	if v.Via != "" {
		// The encrypted packets themselves are bound to one WAN.
		s += fmt.Sprintf("FwMark = %d\n", c.Path(v.Via))
	}
	allowed := "0.0.0.0/0"
	if v.Address6.IsValid() {
		allowed += ", ::/0"
	}
	s += fmt.Sprintf("[Peer]\nPublicKey = %s\nAllowedIPs = %s\n", v.PublicKey, allowed)
	if v.PresharedKey != "" {
		s += fmt.Sprintf("PresharedKey = %s\n", v.PresharedKey)
	}
	return s
}

// tunnels removes, rebuilds and creates VPN interfaces. It returns the paths
// whose tunnel is new or gone.
func (d *Daemon) tunnels(s *script, c *config.Config, ls []link, old, want map[string]string) (changed []int) {
	for name, plan := range old {
		if plan == want[name] && find(ls, name) != nil {
			continue
		}
		if l := find(ls, name); l != nil && l.Info.Kind == "wireguard" {
			s.do("ip", "link del dev", name)
		}
		delete(d.endpoints, name)
		delete(d.down, name)
	}
	for _, v := range c.VPNs {
		if old[v.Name] != want[v.Name] || find(ls, v.Name) == nil {
			changed = append(changed, v.Path)
			s.do("ip", "link add dev", v.Name, "type", "wireguard")
			if s.err == nil {
				// Through stdin: arguments are visible to every user.
				_, s.err = run(wgConf(c, v), "wg", "setconf", v.Name, "/dev/stdin")
			}
			s.do("ip", "addr add", v.Address.String()+"/32", "dev", v.Name)
			if v.Address6.IsValid() {
				s.do("ip", "-6 addr add", v.Address6.String()+"/128", "dev", v.Name, "nodad")
			}
			s.do("ip", "link set up mtu", fmt.Sprint(v.MTU), "dev", v.Name)
		}
		if s.err != nil {
			return changed
		}
		if ep, err := netip.ParseAddrPort(v.Endpoint); err == nil {
			d.setEndpoint(v, ep)
		} else if !d.endpoints[v.Name].IsValid() {
			// After a restart of this daemon the tunnel still knows its endpoint.
			out, _ := run("", "wg", "show", v.Name, "endpoints")
			if f := strings.Fields(string(out)); len(f) == 2 {
				if ep, err := netip.ParseAddrPort(f[1]); err == nil {
					d.endpoints[v.Name] = ep
				}
			}
		}
		s.do("ip", "route replace unreachable default metric 4294967295 table", fmt.Sprint(1000+v.Path))
		s.do("ip", "route replace default dev", v.Name, "table", fmt.Sprint(1000+v.Path))
		// Without IPv6 in the tunnel, the table rejects it: it must not take another way.
		s.do("ip", "-6 route replace unreachable default metric 4294967295 table", fmt.Sprint(1000+v.Path))
		if v.Address6.IsValid() {
			s.do("ip", "-6 route replace default dev", v.Name, "table", fmt.Sprint(1000+v.Path))
		} else {
			run("", "ip", "-6", "route", "del", "unicast", "default", "table", fmt.Sprint(1000+v.Path))
		}
	}
	return changed
}

// setEndpoint also makes the tunnel forget which WAN it used last.
func (d *Daemon) setEndpoint(v config.VPN, ep netip.AddrPort) {
	if _, err := run("", "wg", "set", v.Name, "peer", v.PublicKey, "endpoint", ep.String()); err != nil {
		log.Print(err)
		return
	}
	d.endpoints[v.Name] = ep
}

// resolve finds the address of a tunnel's server, at first and again whenever
// the tunnel has been down for a while: providers move servers.
func (d *Daemon) resolve(ctx context.Context, v config.VPN) {
	host, port, err := net.SplitHostPort(v.Endpoint)
	if _, e := netip.ParseAddr(host); err != nil || e == nil {
		return
	}
	var last time.Time
	tick := time.NewTicker(checkEvery)
	defer tick.Stop()
	for {
		d.mu.Lock()
		known, down := d.endpoints[v.Name], d.down[v.Name]
		d.mu.Unlock()
		if !known.IsValid() || (down && time.Since(last) > 30*time.Second) {
			last = time.Now()
			q, cancel := context.WithTimeout(ctx, 5*time.Second)
			found, err := net.DefaultResolver.LookupNetIP(q, "ip4", host)
			cancel()
			if err == nil && len(found) > 0 {
				ep, err := netip.ParseAddrPort(net.JoinHostPort(found[0].Unmap().String(), port))
				d.mu.Lock()
				if err == nil && ctx.Err() == nil && ep != known {
					log.Printf("VPN %s: server is %s", v.Name, ep)
					d.setEndpoint(v, ep)
					d.refresh()
				}
				d.mu.Unlock()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
