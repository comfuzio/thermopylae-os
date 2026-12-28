package config

import (
	"encoding/base64"
	"net/netip"
	"slices"
	"strings"
	"testing"
)

func withTunnel(t *testing.T) *Config {
	c := full(t)
	c.Networks = append(c.Networks, Network{Name: "tunnel", Kind: KindContainers, Address: netip.MustParsePrefix("10.99.7.1/24")})
	c.Containers = append(c.Containers, Container{Name: "cloudflared", Image: "docker.io/cloudflare/cloudflared:latest", Network: "tunnel", Address: netip.MustParseAddr("10.99.7.2"), Command: []string{"tunnel", "run"}, MemoryMB: 128, CPUs: 1})
	c.Tunnel = &Tunnel{Container: "cloudflared", Token: base64.StdEncoding.EncodeToString([]byte(`{"a":"account","t":"tunnel","s":"secret"}`)),
		To: []TunnelTarget{{c.Network("lan").Address.Addr().Next(), 8123}}}
	return c
}

func TestTunnel(t *testing.T) {
	c := withTunnel(t)
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	x := c.Container("cloudflared")
	args := strings.Join(c.PodmanArgs(c.WithTunnel(x), "/x"), " ")
	file, _ := c.WithTunnel(x).Variables()
	if strings.Contains(args, c.Tunnel.Token) || !strings.Contains(args, "--userns=auto:size=65536") || !strings.Contains(file, "TUNNEL_TOKEN="+c.Tunnel.Token+"\n") || !strings.Contains(file, "TUNNEL_METRICS=0.0.0.0:20241\n") {
		t.Error(args, file)
	}
	if x.Env != nil {
		t.Error("the token is in the settings of the container, where everybody sees it")
	}

	hidden := c.WithoutSecrets()
	if hidden.Tunnel.Token != Hidden || c.Tunnel.Token == Hidden {
		t.Error("the token is not hidden, or lost")
	}
	hidden.Container("cloudflared").Image = "docker.io/cloudflare/cloudflared:2026.12.2"
	hidden.takeSecrets([]*Config{nil, c})
	if hidden.Tunnel.Token != c.Tunnel.Token {
		t.Error("the token did not come back")
	}
	other := c.WithoutSecrets()
	other.Containers = slices.Clone(other.Containers)
	other.Container("cloudflared").Image = "docker.io/somebody/else:latest"
	other.takeSecrets([]*Config{nil, c})
	if other.Tunnel.Token != Hidden || other.Validate() == nil {
		t.Error("another program got the token")
	}

	for want, change := range map[string]func(c *Config){
		"not the token":           func(c *Config) { c.Tunnel.Token = "eyJub3BlIjoxfQ==" },
		"no container":            func(c *Config) { c.Tunnel.Container = "nobody" },
		"the router itself":       func(c *Config) { c.Tunnel.To[0].Address = c.Network("lan").Address.Addr() },
		"not an address in one":   func(c *Config) { c.Tunnel.To[0].Address = netip.MustParseAddr("8.8.8.8") },
		"is there twice":          func(c *Config) { c.Tunnel.To = append(c.Tunnel.To, c.Tunnel.To[0]) },
		"is not a port":           func(c *Config) { c.Tunnel.To[0].Port = 0 },
		"needs nobody in from":    func(c *Config) { c.Container("cloudflared").From = []string{"lan"} },
		"belongs into the tunnel": func(c *Config) { c.Container("cloudflared").Env = map[string]string{"TUNNEL_TOKEN": "x"} },
		"must be alone": func(c *Config) {
			c.Containers = append(c.Containers, Container{Name: "two", Image: "docker.io/library/nginx:1", Network: "tunnel", Address: netip.MustParseAddr("10.99.7.3"), MemoryMB: 64, CPUs: 1})
		},
	} {
		c := withTunnel(t)
		change(c)
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}
