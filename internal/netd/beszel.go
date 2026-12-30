package netd

// The settings of the Beszel agent. SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"fmt"
	"log"
	"os"
	"os/user"
	"strconv"
	"strings"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

const (
	beszelUnit = "thermo-beszel.service"
	beszelDir  = "/run/thermopylae/beszel/" // written here, read by the service
)

// beszelSettings writes what the agent reads, and tells if that changed.
// Without a hub it has nothing to do, and its service waits.
func (d *Daemon) beszelSettings(c *config.Config) bool {
	if c.Package("beszel") == "" || c.Beszel == nil {
		os.RemoveAll(beszelDir)
		return false
	}
	g, err := user.LookupGroup("thermo-beszel")
	if err != nil {
		log.Printf("beszel: %v", err)
		return false
	}
	gid, _ := strconv.Atoi(g.Gid)
	changed := false
	// The token first: the service starts once agent.env is there.
	for _, f := range []struct{ path, text string }{{beszelDir + "token", c.Beszel.Token + "\n"}, {beszelDir + "agent.env", beszelEnv(c)}} {
		x, err := writeFileMode(f.path, []byte(f.text), 0o640)
		if err == nil {
			err = os.Chown(f.path, 0, gid)
		}
		if err != nil {
			log.Printf("beszel: %v", err)
		}
		changed = changed || x
	}
	return changed
}

// beszelEnv names the hub and the ports to count. Only ports of the router:
// a network or a VPN on top of them would count the same traffic again.
func beszelEnv(c *config.Config) string {
	var ports []string
	for _, p := range c.Ports {
		if p.Role != "disabled" {
			ports = append(ports, p.Name)
		}
	}
	return fmt.Sprintf("BESZEL_AGENT_HUB_URL=%q\nBESZEL_AGENT_KEY=%q\nBESZEL_AGENT_NICS=%q\n", c.Beszel.Hub, c.Beszel.Key, strings.Join(ports, ","))
}
