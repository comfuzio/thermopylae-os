package config

// Fixed addresses that the DHCP server gives to single devices.
// SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"fmt"
	"net/netip"
	"slices"
	"unicode/utf8"
)

// Fixed is a device that always gets the same address.
type Fixed struct {
	MAC     string     `json:"mac"`
	Address netip.Addr `json:"address"` // in the range or outside of it
	Name    string     `json:"name,omitempty"`
	// Port is the only port of the router where the device may be, itself or behind
	// a switch. Several devices may have the same one.
	Port string `json:"port,omitempty"`
}

// PortLocks are the ports where a device may be, by its hardware address. A
// device in several networks may be at the port of each.
func (c *Config) PortLocks() map[string][]string {
	out := map[string][]string{}
	for _, n := range c.Networks {
		if n.DHCP == nil {
			continue
		}
		for _, f := range n.DHCP.Fixed {
			if f.Port != "" && !slices.Contains(out[f.MAC], f.Port) {
				out[f.MAC] = append(out[f.MAC], f.Port)
			}
		}
	}
	return out
}

// Carries tells whether devices of a network can be at this port.
func (p *Port) Carries(network string) bool {
	return (p.Role == "lan" || p.Role == "trunk") && (p.Network == network || slices.Contains(p.Tagged, network))
}

func (c *Config) validateFixed() (errs []error) {
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf(f, a...)) }
	for _, n := range c.Networks {
		if n.DHCP == nil || !gateway(n.Address) {
			continue
		}
		macs, used := map[string]bool{}, map[netip.Addr]bool{}
		for _, f := range n.DHCP.Fixed {
			// The second digit of an address for groups is odd.
			if !macRe.MatchString(f.MAC) || f.MAC == "00:00:00:00:00:00" || f.MAC[1]&1 == 1 && f.MAC[1] <= '9' || f.MAC[1] == 'b' || f.MAC[1] == 'd' || f.MAC[1] == 'f' {
				bad("network %s: %q is not the hardware address of a device", n.Name, f.MAC)
				continue
			}
			if macs[f.MAC] {
				bad("network %s: %s has two fixed addresses", n.Name, f.MAC)
			}
			macs[f.MAC] = true
			switch p := n.Address.Masked(); {
			case !f.Address.Is4() || !p.Contains(f.Address) || f.Address == p.Addr() || !p.Contains(f.Address.Next()):
				bad("network %s: the fixed address %s of %s is not one for a device in %s", n.Name, f.Address, f.MAC, p)
			case f.Address == n.Address.Addr():
				bad("network %s: the fixed address %s of %s is the router's own", n.Name, f.Address, f.MAC)
			case used[f.Address]:
				bad("network %s: two devices have the fixed address %s", n.Name, f.Address)
			}
			used[f.Address] = true
			if utf8.RuneCountInString(f.Name) > 64 || slices.ContainsFunc([]rune(f.Name), func(r rune) bool { return r < ' ' || r == 0x7f }) {
				bad("network %s: the name of %s is not valid, or longer than 64 characters", n.Name, f.MAC)
			}
			if f.Port != "" && !slices.ContainsFunc(c.Ports, func(p Port) bool { return p.Name == f.Port && p.Carries(n.Name) }) {
				bad("network %s: %s may only be at port %s, which does not carry this network", n.Name, f.MAC, f.Port)
			}
		}
	}
	return errs
}
