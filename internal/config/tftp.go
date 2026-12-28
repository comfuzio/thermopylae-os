package config

// Files for IP phones, switches and other devices, over TFTP. The files are not
// part of the configuration, and neither is whether the server is on: see netd.
// SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"fmt"
	"net/netip"
	"slices"
)

type TFTP struct {
	Networks []string `json:"networks"` // that may fetch files
}

// TFTPRouter in a network's dhcp.tftp stands for the router itself.
const TFTPRouter = "router"

// TFTPServer is the address that the DHCP server of a network tells, or none.
func (n *Network) TFTPServer() netip.Addr {
	if n.DHCP == nil || n.DHCP.TFTP == "" {
		return netip.Addr{}
	}
	if n.DHCP.TFTP == TFTPRouter {
		return n.Address.Addr()
	}
	a, _ := netip.ParseAddr(n.DHCP.TFTP)
	return a
}

func (c *Config) validateTFTP() (errs []error) {
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf(f, a...)) }
	if t := c.TFTP; t != nil {
		if len(t.Networks) == 0 {
			bad("tftp: choose at least one network")
		}
		for i, name := range t.Networks {
			if n := c.Network(name); n == nil || slices.Contains(t.Networks[:i], name) {
				bad("tftp: network %q does not exist, or is there twice", name)
			} else if n.Containers() {
				bad("tftp: %s is a network for containers", name)
			}
		}
	}
	for i := range c.Networks {
		n := &c.Networks[i]
		if n.DHCP == nil || n.DHCP.TFTP == "" {
			continue
		}
		if n.DHCP.TFTP == TFTPRouter {
			if c.TFTP == nil || !slices.Contains(c.TFTP.Networks, n.Name) {
				bad("network %s: its dhcp names the router for files, so add %s to the networks of tftp", n.Name, n.Name)
			}
		} else if a := n.TFTPServer(); !a.Is4() || !a.IsGlobalUnicast() {
			bad("network %s: tftp in dhcp must be router, or the IPv4 address of a server", n.Name)
		}
	}
	return errs
}
