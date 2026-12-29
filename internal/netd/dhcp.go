package netd

// Devices that shall ask for their address again, now.
// SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"encoding/json"
	"log"
	"net/netip"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/dhcp"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

// DHCPWish: with a MAC, only its port is meant.
type DHCPWish struct {
	Network string `json:"network"`
	MAC     string `json:"mac,omitempty"`
	// Clear forgets the devices that are not here now, so that their addresses are free.
	Clear bool `json:"clear,omitempty"`
	// Reconnect turns the ports off for a moment. Devices on a cable then ask again.
	Reconnect bool `json:"reconnect,omitempty"`
}

// DHCPDone says what happened.
type DHCPDone struct {
	Forgotten int      `json:"forgotten"`
	Ports     []string `json:"ports"` // being reconnected
}

// portOff is long enough for a device to notice.
const portOff = 3 * time.Second

func (d *Daemon) ClearDHCP(w DHCPWish) (*DHCPDone, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cfg == nil {
		return nil, &rpc.Error{Text: "the router has no configuration yet", Code: 409}
	}
	n := d.cfg.Network(w.Network)
	if n == nil || n.DHCP == nil {
		return nil, &rpc.Error{Text: "this network does not exist, or gives no addresses", Code: 422}
	}
	at, err := devicePorts()
	if err != nil {
		return nil, err
	}
	done := &DHCPDone{Ports: []string{}}
	if w.Reconnect {
		done.Ports = portsToReconnect(d.cfg, n, w.MAC, at)
		if w.MAC != "" && len(done.Ports) == 0 {
			return nil, &rpc.Error{Text: "this device is not at a port of the router now", Code: 409}
		}
	}
	if w.Clear {
		texts, err := dhcp.Files()
		if err != nil {
			return nil, err
		}
		gone := absent(n, dhcp.Current(time.Now(), texts...), at)
		if done.Forgotten = len(gone); len(gone) > 0 {
			b, _ := json.Marshal(dhcp.Wish{At: time.Now(), Addresses: gone})
			if _, err := writeFile(dhcp.Forget, b); err != nil {
				return nil, err
			}
			if err := service("restart", "thermo-dhcp.service"); err != nil {
				return nil, err
			}
		}
		d.news.add("info", "Addresses of %s: %d device(s) that are not here now were forgotten", n.Name, len(gone))
	}
	if len(done.Ports) > 0 {
		go d.reconnect(done.Ports)
	}
	return done, nil
}

// absent are the leases of a network whose device the router does not see at a port.
func absent(n *config.Network, leases []dhcp.Lease, at map[string][]string) (out []netip.Addr) {
	for _, l := range leases {
		if n.Address.Masked().Contains(l.Address) && len(at[l.MAC]) == 0 {
			out = append(out, l.Address)
		}
	}
	return out
}

func portsToReconnect(c *config.Config, n *config.Network, mac string, at map[string][]string) []string {
	out := []string{}
	for _, p := range c.Ports {
		if p.Carries(n.Name) && (mac == "" || slices.Contains(at[mac], p.Name)) {
			out = append(out, p.Name)
		}
	}
	return out
}

// devicePorts tells at which ports the devices are, by hardware address.
func devicePorts() (map[string][]string, error) {
	b, err := exec.Command("bridge", "-j", "fdb", "show", "br", "br0").Output()
	if err != nil {
		return nil, err
	}
	var list []struct{ MAC, Ifname, State string }
	if len(strings.TrimSpace(string(b))) > 0 {
		if err := json.Unmarshal(b, &list); err != nil {
			return nil, err
		}
	}
	out := map[string][]string{}
	for _, x := range list {
		if x.State != "permanent" && x.Ifname != "br0" && !slices.Contains(out[x.MAC], x.Ifname) {
			out[x.MAC] = append(out[x.MAC], x.Ifname)
		}
	}
	return out, nil
}

// reconnect lets the answer to whoever asked for it go out first. Nothing else
// changes the ports meanwhile.
func (d *Daemon) reconnect(ports []string) {
	time.Sleep(time.Second)
	d.mu.Lock()
	defer d.mu.Unlock()
	still := []string{}
	for _, p := range ports {
		if d.cfg != nil && slices.ContainsFunc(d.cfg.Ports, func(x config.Port) bool { return x.Name == p && (x.Role == "lan" || x.Role == "trunk") }) {
			still = append(still, p)
		}
	}
	for _, state := range []string{"down", "up"} {
		for _, p := range still {
			if _, err := run("", "ip", "link", "set", "dev", p, state); err != nil {
				log.Print(err)
			}
		}
		if state == "down" {
			time.Sleep(portOff)
			for _, p := range still { // this is no loose cable
				if x := d.cables[p]; x != nil {
					x.downs = sysInt(p, "carrier_down_count")
				}
			}
		}
	}
	d.news.add("info", "Reconnected %s, so that devices ask for their address again", strings.Join(still, ", "))
}
