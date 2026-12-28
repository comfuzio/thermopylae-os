package netd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

const (
	tailscaleSocket  = "/run/tailscale/tailscaled.sock"
	tailscaleControl = "https://controlplane.tailscale.com"
)

// TailscaleStatus is what Tailscale says about itself.
type TailscaleStatus struct {
	State   string   `json:"state"` // starting, login, approval, up, down
	Name    string   `json:"name,omitempty"`
	Tailnet string   `json:"tailnet,omitempty"`
	Address []string `json:"address"`
	Devices int      `json:"devices"` // others that are online
	// LoginURL is a secret: whoever opens it decides whose tailnet this is.
	LoginURL string `json:"login_url,omitempty"`
	Health   string `json:"health,omitempty"`
	// Problem tells which addresses are outside the range in the configuration.
	Problem string `json:"problem,omitempty"`
}

var tailscaled = http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{
	DisableKeepAlives: true,
	DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "unix", tailscaleSocket)
	}}}

func askTailscale(method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	q, err := http.NewRequest(method, "http://local-tailscaled.sock/localapi/v0/"+path, body)
	if err != nil {
		return err
	}
	r, err := tailscaled.Do(q)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	if err != nil {
		return err
	}
	if r.StatusCode/100 != 2 {
		return fmt.Errorf("%s: %s", r.Status, strings.TrimSpace(string(b)))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}

// tailscalePrefs is everything we decide for Tailscale. It writes no firewall
// rules: ours are the only ones. It leaves our DNS alone, takes no routes from
// others, and does not update itself.
func tailscalePrefs(c *config.Config) map[string]any {
	t := c.Tailscale
	if t == nil {
		t = new(config.Tailscale)
	}
	p := map[string]any{
		"ControlURL": tailscaleControl, "Hostname": c.Hostname, "WantRunning": true,
		"NetfilterMode": 0.0, "CorpDNS": false, "RouteAll": false, "RunSSH": false, "ShieldsUp": false,
		"ExitNodeID": "", "AdvertiseRoutes": nil,
	}
	if t.ControlURL != "" {
		p["ControlURL"] = strings.TrimSuffix(t.ControlURL, "/")
	}
	if t.Hostname != "" {
		p["Hostname"] = t.Hostname
	}
	var routes []any
	for _, n := range t.Networks {
		routes = append(routes, c.Network(n).Address.Masked().String())
	}
	if routes != nil {
		p["AdvertiseRoutes"] = routes
	}
	return p
}

// tailscale keeps Tailscale as configured, and watches it.
func (d *Daemon) tailscale(ctx context.Context, want map[string]any, from netip.Prefix) {
	last := ""
	for {
		s, err := tailscaleStep(ctx, want, from)
		text := ""
		if err != nil {
			s = &TailscaleStatus{State: "starting", Address: []string{}}
			text = err.Error()
		}
		if text != last && text != "" {
			log.Printf("tailscale: %s", text)
		}
		last = text
		d.mu.Lock()
		if ctx.Err() != nil {
			d.mu.Unlock()
			return
		}
		if d.tailnet != nil && d.tailnet.State != s.State {
			switch s.State {
			case "up":
				d.news.add("info", "Tailscale is connected as %s", s.Name)
			case "login":
				d.news.add("warning", "Tailscale needs you to log in")
			case "down":
				d.news.add("warning", "Tailscale is not connected")
			}
		}
		d.tailnet = s
		d.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

func tailscaleStep(ctx context.Context, want map[string]any, from netip.Prefix) (*TailscaleStatus, error) {
	have := map[string]any{}
	if err := askTailscale("GET", "prefs", nil, &have); err != nil {
		return nil, err
	}
	change := tailscaleChange(have, want)
	if ctx.Err() != nil { // the configuration changed in the meantime
		return nil, ctx.Err()
	}
	if _, other := change["ControlURL"]; other {
		// Another server knows nothing about this router: start again with it.
		if err := startTailscale(have, want, ""); err != nil {
			return nil, err
		}
	} else if len(change) > 0 {
		if err := askTailscale("PATCH", "prefs", change, nil); err != nil {
			return nil, err
		}
	}
	var st struct {
		BackendState, AuthURL string
		TailscaleIPs          []string
		Self                  *struct{ DNSName, HostName string }
		CurrentTailnet        *struct{ Name string }
		Health                []string
		Peer                  map[string]struct {
			Online            bool
			DNSName, HostName string
			TailscaleIPs      []string
		}
	}
	if err := askTailscale("GET", "status", nil, &st); err != nil {
		return nil, err
	}
	s := &TailscaleStatus{Address: append([]string{}, st.TailscaleIPs...)}
	if st.Self != nil {
		s.Name = strings.TrimSuffix(st.Self.DNSName, ".")
		if s.Name == "" {
			s.Name = st.Self.HostName
		}
	}
	if st.CurrentTailnet != nil {
		s.Tailnet = st.CurrentTailnet.Name
	}
	var strays []string
	for _, p := range st.Peer {
		if p.Online {
			s.Devices++
		}
		if outside(p.TailscaleIPs, from) {
			name, _, _ := strings.Cut(p.DNSName, ".")
			if name == "" {
				name = p.HostName
			}
			strays = append(strays, name)
		}
	}
	s.Problem = misplacedTailnet(outside(s.Address, from), strays, from)
	switch st.BackendState {
	case "Running":
		s.State, s.Health = "up", strings.Join(st.Health, " ")
	case "NeedsLogin", "NoState":
		s.State = "login"
		// The server sends this, and people will click on it.
		if strings.HasPrefix(st.AuthURL, "https://") || strings.HasPrefix(st.AuthURL, "http://") {
			s.LoginURL = st.AuthURL
		}
	case "NeedsMachineAuth":
		s.State = "approval"
	case "Starting":
		s.State = "starting"
	default:
		s.State = "down"
	}
	return s, nil
}

// outside tells whether one of a device's IPv4 addresses is not in the range.
func outside(addresses []string, from netip.Prefix) bool {
	return slices.ContainsFunc(addresses, func(s string) bool {
		a, err := netip.ParseAddr(s)
		return err == nil && a.Is4() && !from.Contains(a)
	})
}

// misplacedTailnet names the devices that the range of the configuration
// leaves out, or "". The firewall lets none of them in, and what else uses
// their addresses gets the router's answers. An IP pool does not move devices
// that had an address before.
func misplacedTailnet(own bool, strays []string, from netip.Prefix) string {
	slices.Sort(strays)
	if own {
		strays = append([]string{"this router"}, strays...)
	}
	if len(strays) == 0 {
		return ""
	}
	who := strings.Join(strays[:min(len(strays), 5)], ", ")
	if n := len(strays) - 5; n > 0 {
		who += fmt.Sprintf(" and %d more", n)
	}
	return fmt.Sprintf("These have an address outside %s, the range of Tailscale here, and do not reach the router over IPv4: %s. Give them another address in Tailscale's admin console, under Machines", from, who)
}

// tailscaleChange is the difference, as Tailscale's PATCH wants it.
func tailscaleChange(have, want map[string]any) map[string]any {
	change := map[string]any{}
	for k, v := range want {
		if !reflect.DeepEqual(have[k], v) {
			change[k], change[k+"Set"] = v, true
		}
	}
	return change
}

func startTailscale(have, want map[string]any, key string) error {
	for k, v := range want {
		have[k] = v
	}
	return askTailscale("POST", "start", map[string]any{"UpdatePrefs": have, "AuthKey": key}, nil)
}

// TailscaleLogin starts a login: with a key, which is used once and not kept,
// or else with a link that shows up in the status.
func (d *Daemon) TailscaleLogin(key string) error {
	d.mu.Lock()
	c := d.cfg
	d.mu.Unlock()
	if c == nil || c.Package("tailscale") == "" {
		return &rpc.Error{Text: "Tailscale is not installed", Code: 409}
	}
	have := map[string]any{}
	if err := askTailscale("GET", "prefs", nil, &have); err != nil {
		log.Print("tailscale: ", err)
		return &rpc.Error{Text: "Tailscale is still starting, please try again in a moment", Code: 409}
	}
	if err := startTailscale(have, tailscalePrefs(c), strings.TrimSpace(key)); err != nil {
		return &rpc.Error{Text: "Tailscale refused this: " + err.Error()}
	}
	return askTailscale("POST", "login-interactive", nil, nil)
}

// TailscaleLogout leaves the tailnet. The server forgets this router's key.
func (d *Daemon) TailscaleLogout() error {
	if err := askTailscale("POST", "logout", nil, nil); err != nil {
		return &rpc.Error{Text: "Tailscale could not log out: " + err.Error()}
	}
	return nil
}
