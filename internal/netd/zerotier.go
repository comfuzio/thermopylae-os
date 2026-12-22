package netd

// ZeroTier joins the networks the configuration names, and leaves every other.
// Its controller decides who is in a network and which addresses they get. The
// router takes those addresses and routes inside the network's range, and
// nothing else: no routes to the internet, no default route, no DNS. If the
// controller gives it anything outside the range, the router leaves that
// network and says what it saw, until the configuration changes.
// SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

var (
	zerotierAPI       = "http://127.0.0.1:9993"
	zerotierToken     = "/var/lib/zerotier-one/authtoken.secret"
	zerotierDeviceMap = "/run/thermopylae/zerotier/devicemap"
	zerotierClient    = http.Client{Timeout: 15 * time.Second}
)

// ZeroTierStatus is what ZeroTier says about itself and its networks.
type ZeroTierStatus struct {
	State string `json:"state"` // starting, up
	// Node is this router's ID: the controller of each network approves it by it.
	Node     string            `json:"node,omitempty"`
	Online   bool              `json:"online"`
	Networks []ZeroTierNetwork `json:"networks"`
}

// ZeroTierNetwork is one network of the configuration.
type ZeroTierNetwork struct {
	Name    string `json:"name"`
	ID      string `json:"id"`
	State   string `json:"state"` // joining, approval, up, left
	Address string `json:"address,omitempty"`
	Problem string `json:"problem,omitempty"`
}

// ztNetwork is a network as ZeroTier's API shows it.
type ztNetwork struct {
	ID                string   `json:"id"`
	Status            string   `json:"status"`
	PortDeviceName    string   `json:"portDeviceName"`
	AssignedAddresses []string `json:"assignedAddresses"`
	Routes            []struct {
		Target string  `json:"target"`
		Via    *string `json:"via"`
	} `json:"routes"`
	AllowManaged bool `json:"allowManaged"`
	AllowGlobal  bool `json:"allowGlobal"`
	AllowDefault bool `json:"allowDefault"`
	AllowDNS     bool `json:"allowDNS"`
}

// zerotierSettings is what the router sets for every network it joins.
var zerotierSettings = map[string]bool{"allowManaged": true, "allowGlobal": false, "allowDefault": false, "allowDNS": false}

func askZeroTier(method, path string, in, out any) error {
	token, err := os.ReadFile(zerotierToken)
	if err != nil {
		return fmt.Errorf("its API key: %w", err)
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	q, err := http.NewRequest(method, zerotierAPI+path, body)
	if err != nil {
		return err
	}
	q.Header.Set("X-ZT1-Auth", strings.TrimSpace(string(token)))
	r, err := zerotierClient.Do(q)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		return err
	}
	if r.StatusCode/100 != 2 {
		return fmt.Errorf("%s %s: %s %s", method, path, r.Status, strings.TrimSpace(string(b)))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}

// zerotierDevices is the devicemap file: ZeroTier names the interface of
// each network by it when it joins.
func zerotierDevices(c *config.Config) []byte {
	var b strings.Builder
	for _, z := range c.ZeroTier {
		fmt.Fprintf(&b, "%s=%s\n", z.ID, z.Dev())
	}
	return []byte(b.String())
}

// misplaced tells what of a network is outside its range, or "". A route
// through the router's own address is how the controller tells the others
// which of your networks they reach here: the router itself does not use it.
func (n *ztNetwork) misplaced(z *config.ZeroTierNet) string {
	var wrong, own []string
	for _, a := range n.AssignedAddresses {
		p, err := netip.ParsePrefix(a)
		if err != nil || !p.Addr().Is4() {
			continue // IPv6 from it is never let in or forwarded
		}
		own = append(own, p.Addr().String())
		if p.Bits() < z.Range.Bits() || !z.Range.Contains(p.Addr()) {
			wrong = append(wrong, "the address "+p.Masked().String())
		}
	}
	for _, r := range n.Routes {
		p, err := netip.ParsePrefix(r.Target)
		if err != nil || !p.Addr().Is4() || r.Via != nil && slices.Contains(own, *r.Via) {
			continue
		}
		if p.Bits() < z.Range.Bits() || !z.Range.Contains(p.Addr()) {
			wrong = append(wrong, "a route to "+p.Masked().String())
		}
	}
	if len(wrong) == 0 {
		return ""
	}
	return fmt.Sprintf("its controller gave the router %s, and the router expects only %s: the router left this network. Change its range in the controller, or here", strings.Join(wrong, " and "), z.Range)
}

// state turns ZeroTier's status of a network into ours.
func (n *ztNetwork) state() (state, problem string) {
	switch n.Status {
	case "OK":
		return "up", ""
	case "ACCESS_DENIED":
		return "approval", ""
	case "REQUESTING_CONFIGURATION", "":
		return "joining", ""
	case "NOT_FOUND":
		return "joining", "its controller says there is no such network"
	case "CLIENT_TOO_OLD":
		return "joining", "its controller needs a newer ZeroTier"
	case "AUTHENTICATION_REQUIRED":
		return "joining", "its controller wants a login in the browser, which the router does not do"
	}
	return "joining", "ZeroTier says " + strings.ToLower(strings.ReplaceAll(n.Status, "_", " "))
}

// zerotierRun remembers what happened during one configuration.
type zerotierRun struct {
	left    map[string]string // network ID: why the router left it
	renamed map[string]bool   // joined again once for the interface name
}

func (r *zerotierRun) step(c *config.Config) (*ZeroTierStatus, error) {
	var self struct {
		Address string `json:"address"`
		Online  bool   `json:"online"`
	}
	if err := askZeroTier("GET", "/status", nil, &self); err != nil {
		return nil, err
	}
	var have []ztNetwork
	if err := askZeroTier("GET", "/network", nil, &have); err != nil {
		return nil, err
	}
	s := &ZeroTierStatus{State: "up", Node: self.Address, Online: self.Online, Networks: []ZeroTierNetwork{}}
	for _, n := range have {
		if !slices.ContainsFunc(c.ZeroTier, func(z config.ZeroTierNet) bool { return z.ID == n.ID }) {
			if err := askZeroTier("DELETE", "/network/"+n.ID, nil, nil); err != nil {
				return nil, err
			}
			log.Printf("zerotier: left network %s, which is not in the configuration", n.ID)
		}
	}
	for i := range c.ZeroTier {
		z := &c.ZeroTier[i]
		out := ZeroTierNetwork{Name: z.Name, ID: z.ID, State: "joining"}
		j := slices.IndexFunc(have, func(n ztNetwork) bool { return n.ID == z.ID })
		switch {
		case r.left[z.ID] != "":
			out.State, out.Problem = "left", r.left[z.ID]
			if j >= 0 {
				if err := askZeroTier("DELETE", "/network/"+z.ID, nil, nil); err != nil {
					return nil, err
				}
			}
		case j < 0:
			if err := askZeroTier("POST", "/network/"+z.ID, zerotierSettings, nil); err != nil {
				return nil, err
			}
		default:
			n := &have[j]
			if n.AllowManaged != zerotierSettings["allowManaged"] || n.AllowGlobal || n.AllowDefault || n.AllowDNS {
				if err := askZeroTier("POST", "/network/"+z.ID, zerotierSettings, nil); err != nil {
					return nil, err
				}
				break // looked at again next time
			}
			if why := n.misplaced(z); why != "" {
				r.left[z.ID] = why
				log.Printf("zerotier: network %s: %s", z.Name, why)
				if err := askZeroTier("DELETE", "/network/"+z.ID, nil, nil); err != nil {
					return nil, err
				}
				out.State, out.Problem = "left", why
				break
			}
			if n.PortDeviceName != "" && n.PortDeviceName != z.Dev() {
				// It had this network before, under another name: our firewall
				// knows only ours. Joining again takes the name from devicemap.
				if !r.renamed[z.ID] {
					r.renamed[z.ID] = true
					if err := askZeroTier("DELETE", "/network/"+z.ID, nil, nil); err != nil {
						return nil, err
					}
					break
				}
				out.Problem = fmt.Sprintf("its interface is %s instead of %s, so nothing from it is let in", n.PortDeviceName, z.Dev())
			}
			state, problem := n.state()
			out.State = state
			if out.Problem == "" {
				out.Problem = problem
			}
			for _, a := range n.AssignedAddresses {
				if p, err := netip.ParsePrefix(a); err == nil && p.Addr().Is4() {
					out.Address = p.Addr().String()
				}
			}
		}
		s.Networks = append(s.Networks, out)
	}
	return s, nil
}

// zerotier keeps ZeroTier's networks as configured, and watches them.
func (d *Daemon) zerotier(ctx context.Context, c *config.Config) {
	if err := os.MkdirAll(filepath.Dir(zerotierDeviceMap), 0o755); err != nil {
		log.Print("zerotier: ", err)
	}
	if _, err := writeFile(zerotierDeviceMap, zerotierDevices(c)); err != nil {
		log.Print("zerotier: ", err)
	}
	r := &zerotierRun{left: map[string]string{}, renamed: map[string]bool{}}
	last := ""
	for {
		s, err := r.step(c)
		text := ""
		if err != nil {
			s = &ZeroTierStatus{State: "starting", Networks: []ZeroTierNetwork{}}
			text = err.Error()
		}
		if text != last && text != "" {
			log.Printf("zerotier: %s", text)
		}
		last = text
		d.mu.Lock()
		if ctx.Err() != nil {
			d.mu.Unlock()
			return
		}
		if old := d.zt; old != nil {
			for _, n := range s.Networks {
				i := slices.IndexFunc(old.Networks, func(o ZeroTierNetwork) bool { return o.ID == n.ID })
				if i >= 0 && old.Networks[i].State == n.State {
					continue
				}
				switch n.State {
				case "up":
					d.news.add("info", "ZeroTier network %s is connected, as %s", n.Name, n.Address)
				case "approval":
					d.news.add("warning", "ZeroTier network %s waits until its controller approves this router, %s", n.Name, s.Node)
				case "left":
					d.news.add("error", "The router left ZeroTier network %s: %s", n.Name, n.Problem)
				}
			}
		}
		d.zt = s
		d.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}
