package config

// A Cloudflare tunnel: a program in a container that connects to Cloudflare, so
// that services can be reached without an open port and also behind a shared
// address. SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"
)

type Tunnel struct {
	Container string `json:"container"` // runs cloudflared, in a network of its own
	// Token is a secret: who has it can stand in for the tunnel.
	Token string `json:"token"`
	// To is all that the tunnel may reach on your networks.
	To []TunnelTarget `json:"to,omitempty"`
}

// TunnelTarget is one service, over TCP.
type TunnelTarget struct {
	Address netip.Addr `json:"address"`
	Port    int        `json:"port"`
}

// TunnelMetrics is the port on which cloudflared tells the router how it is.
const TunnelMetrics = 20241

// tunnelToken says whether s can be a token: JSON in base64 with an account, a
// tunnel and its secret.
func tunnelToken(s string) bool {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		b, err = base64.RawStdEncoding.DecodeString(s)
	}
	var v struct{ A, T, S string }
	return err == nil && len(s) < 4096 && json.Unmarshal(b, &v) == nil && v.A != "" && v.T != "" && v.S != ""
}

func (c *Config) validateTunnel() (errs []error) {
	t := c.Tunnel
	if t == nil {
		return nil
	}
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf("tunnel: "+f, a...)) }
	switch {
	case t.Token == Hidden:
		bad("the token is not known: enter it again")
	case !tunnelToken(t.Token):
		bad("this is not the token of a tunnel. It is the long text that starts with eyJ")
	}
	x := c.Container(t.Container)
	if x == nil {
		bad("there is no container %q", t.Container)
		return errs
	}
	if len(x.From) > 0 {
		bad("the container %s needs nobody in from: visitors come through Cloudflare", x.Name)
	}
	// Containers of one network reach each other without the router in between.
	for _, y := range c.Containers {
		if y.Name != x.Name && y.Network == x.Network {
			bad("the container %s must be alone in its network %s, and %s is there, too", x.Name, x.Network, y.Name)
			break
		}
	}
	for k := range x.Env {
		if strings.HasPrefix(k, "TUNNEL_TOKEN") {
			bad("the token belongs into the tunnel's settings, not into the variable %s", k)
		}
	}
	if len(t.To) > 50 {
		bad("at most 50 services")
	}
	seen := map[TunnelTarget]bool{}
	for _, a := range t.To {
		if a.Port < 1 || a.Port > 65535 {
			bad("%d is not a port", a.Port)
		}
		if seen[a] {
			bad("%s port %d is there twice", a.Address, a.Port)
		}
		seen[a] = true
		inside := false
		for i := range c.Networks {
			n := &c.Networks[i]
			if n.Address.Addr() == a.Address {
				bad("%s is the router itself, and it is never put on the internet", a.Address)
			}
			inside = inside || a.Address.Is4() && n.Address.Contains(a.Address) && n.Name != x.Network
		}
		if !inside {
			bad("%s is not an address in one of your networks", a.Address)
		}
	}
	return errs
}

func (c *Config) hideTunnelToken() {
	if c.Tunnel != nil {
		t := *c.Tunnel
		t.Token = Hidden
		c.Tunnel = &t
	}
}

// takeTunnelToken restores a hidden token, if the program that gets it is still
// the same one.
func (c *Config) takeTunnelToken(old []*Config) {
	if c.Tunnel == nil || c.Tunnel.Token != Hidden {
		return
	}
	now := c.Container(c.Tunnel.Container)
	for _, o := range old {
		if o == nil || o.Tunnel == nil || o.Tunnel.Token == Hidden || o.Tunnel.Token == "" {
			continue
		}
		// Another program must not get it by taking the container's place.
		if x := o.Container(o.Tunnel.Container); now != nil && x != nil && repository(x.Image) == repository(now.Image) {
			c.Tunnel.Token = o.Tunnel.Token
			return
		}
	}
}

// repository is an image without its tag and digest.
func repository(image string) string {
	image, _, _ = strings.Cut(image, "@")
	if i := strings.LastIndexByte(image, ':'); i > strings.LastIndexByte(image, '/') {
		image = image[:i]
	}
	return image
}

// WithTunnel is a container as it is started: the one of the tunnel gets its token.
func (c *Config) WithTunnel(x *Container) *Container {
	if c.Tunnel == nil || c.Tunnel.Container != x.Name {
		return x
	}
	y := *x
	y.Env = map[string]string{"TUNNEL_TOKEN": c.Tunnel.Token, "TUNNEL_METRICS": fmt.Sprintf("0.0.0.0:%d", TunnelMetrics)}
	for k, v := range x.Env {
		y.Env[k] = v
	}
	y.Env["TUNNEL_METRICS"] = fmt.Sprintf("0.0.0.0:%d", TunnelMetrics)
	return &y
}
