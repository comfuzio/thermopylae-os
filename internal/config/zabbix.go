package config

// Zabbix, an optional package: an agent that tells a Zabbix server how the
// router is. SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
)

type Zabbix struct {
	Server string `json:"server"` // the address of the Zabbix server or proxy; with "send", it may be a name
	// From are the networks and VPNs from which the server may ask the agent.
	From []string `json:"from,omitempty"`
	Send bool     `json:"send,omitempty"` // the agent connects to the server by itself
	Host string   `json:"host,omitempty"` // the router's name in Zabbix; empty: the hostname
	// Key encrypts every connection. It is made by the router if left out.
	Key string `json:"key,omitempty"`
}

const (
	ZabbixPort   = 10050 // the agent's
	ZabbixServer = 10051 // the server's
)

var (
	zabbixKey  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	zabbixHost = regexp.MustCompile(`^[0-9A-Za-z._-]([0-9A-Za-z ._-]{0,126}[0-9A-Za-z._-])?$`)
)

// ZabbixHost is Host with its default. It is also the name of the key.
func (c *Config) ZabbixHost() string {
	if c.Zabbix == nil || c.Zabbix.Host == "" {
		return c.Hostname
	}
	return c.Zabbix.Host
}

// ZabbixDevs are the interfaces on which the server may ask.
func (c *Config) ZabbixDevs() (out []string) {
	if c.Zabbix == nil {
		return nil
	}
	for _, name := range c.Zabbix.From {
		if n := c.Network(name); n != nil {
			out = append(out, n.Dev())
		} else if v := c.VPN(name); v != nil {
			out = append(out, v.Name)
		}
	}
	return out
}

func (z *Zabbix) makeKey() {
	if z != nil && z.Key == "" {
		b := make([]byte, 32)
		rand.Read(b)
		z.Key = hex.EncodeToString(b)
	}
}

// takeKey restores a hidden key. The key itself never leaves the router: both
// sides only prove that they know it, so another server learns nothing.
func (z *Zabbix) takeKey(old []*Config) {
	if z == nil || z.Key != Hidden {
		return
	}
	for _, o := range old {
		if o != nil && o.Zabbix != nil && o.Zabbix.Key != "" && o.Zabbix.Key != Hidden {
			z.Key = o.Zabbix.Key
			return
		}
	}
}

func (c *Config) validateZabbix(installed bool) (errs []error) {
	z := c.Zabbix
	if z == nil {
		return nil
	}
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf("zabbix: "+f, a...)) }
	if !installed {
		bad("the package is not installed")
	}
	a, err := netip.ParseAddr(z.Server)
	switch {
	case err == nil && (!a.Is4() || !a.IsGlobalUnicast()):
		bad("server must be an IPv4 address, or a name")
	case err != nil && !dnsName.MatchString(z.Server):
		bad("server must be an IPv4 address, or a name")
	case err != nil && len(z.From) > 0:
		bad("for the server to ask, give its address and not its name: the firewall lets in only that address")
	}
	if len(z.From) == 0 && !z.Send {
		bad("choose from where the server may ask, or let the agent send")
	}
	for i, name := range z.From {
		if c.Network(name) == nil && c.VPN(name) == nil {
			bad("there is no network or VPN %q", name)
		} else if slices.Contains(z.From[:i], name) {
			bad("%s is there twice", name)
		}
	}
	if z.Host != "" && !zabbixHost.MatchString(z.Host) {
		bad("host may have letters, digits, spaces and . _ - only")
	}
	switch {
	case z.Key == Hidden:
		bad("the key is hidden, and the router has none")
	case z.Key != "" && !zabbixKey.MatchString(z.Key):
		bad("the key must be 64 digits from 0 to f")
	}
	return errs
}
