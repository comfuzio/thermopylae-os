// Package zabbix prepares the settings of the Zabbix agent, an optional
// package, and the values of the router that it hands to a Zabbix server.
// SPDX-License-Identifier: AGPL-3.0-or-later
package zabbix

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

const (
	Unit       = "thermo-zabbix.service"
	Dir        = "/run/thermopylae/zabbix/" // written by thermo-netd, read by the agent
	ConfigFile = Dir + "agent.conf"
	KeyFile    = Dir + "key"
	ReportFile = Dir + "router.json"
	Group      = "thermo-zabbix"
)

// allowed is all that a server may ask. Everything else is refused: the agent
// could otherwise read files, look into logs and open connections for it.
var allowed = []string{
	"agent.ping", "agent.version", "agent.hostname", "agent.variant",
	"system.uptime", "system.localtime", "system.cpu.num", "system.cpu.load", "system.cpu.load[*]", "system.cpu.util", "system.cpu.util[*]",
	"vm.memory.size[*]", "net.if.in[*]", "net.if.out[*]",
	"vfs.file.contents[" + ReportFile + "]",
}

// Settings is the agent's configuration file.
func Settings(c *config.Config) string {
	var b strings.Builder
	p := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	z := c.Zabbix
	p("# Written by thermopylae-os.")
	p("LogType=console\nDebugLevel=2\nTimeout=5\nHostname=%s", c.ZabbixHost())
	if len(z.From) > 0 {
		// The firewall lets in only the server, from the chosen networks.
		p("Server=%s\nListenPort=%d\nStartAgents=2", z.Server, config.ZabbixPort)
	} else {
		p("StartAgents=0")
	}
	if z.Send {
		p("ServerActive=%s:%d", z.Server, config.ZabbixServer)
	}
	p("TLSConnect=psk\nTLSAccept=psk\nTLSPSKIdentity=%s\nTLSPSKFile=%s", c.ZabbixHost(), KeyFile)
	for _, k := range allowed {
		p("AllowKey=%s", k)
	}
	p("DenyKey=*")
	return b.String()
}

// Report is what the router says about itself. It holds no addresses and no
// names of devices. Yes and no are 1 and 0, as Zabbix draws them.
type Report struct {
	Time        int64    `json:"time"`
	Version     string   `json:"version"`
	Update      string   `json:"update"` // that waits to be installed, or that waits for a restart; or empty
	Unconfirmed int      `json:"unconfirmed"`
	Generation  int      `json:"generation"`
	Temperature *float64 `json:"temperature,omitempty"`
	Space       *Space   `json:"space,omitempty"`
	WANs        []Path   `json:"wans"`
	VPNs        []Path   `json:"vpns"`
	Ports       []Port   `json:"ports"`
	Services    []Part   `json:"services"`
}

type Space struct {
	Total int64 `json:"total"`
	Free  int64 `json:"free"`
}

// Path is a way to the internet, or a VPN to elsewhere. Without delay and
// loss, nobody measures them.
type Path struct {
	Name  string   `json:"name"`
	Up    int      `json:"up"`
	Delay *float64 `json:"delay_ms,omitempty"`
	Loss  *float64 `json:"loss_percent,omitempty"`
}

type Port struct {
	Name  string `json:"name"`
	Up    int    `json:"up"`
	Speed int    `json:"speed_mbit"`
}

// Part is a program of the router: 1 runs, 0 was stopped by hand, 2 failed.
type Part struct {
	Name  string `json:"name"`
	State int    `json:"state"`
}

// Sort puts everything in order, so that the same state gives the same report.
func (r *Report) Sort() {
	byName := func(a, b Path) int { return cmp.Compare(a.Name, b.Name) }
	slices.SortFunc(r.WANs, byName)
	slices.SortFunc(r.VPNs, byName)
	slices.SortFunc(r.Ports, func(a, b Port) int { return cmp.Compare(a.Name, b.Name) })
	slices.SortFunc(r.Services, func(a, b Part) int { return cmp.Compare(a.Name, b.Name) })
}
