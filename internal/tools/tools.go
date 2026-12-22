// Package tools finds faults in a network: is something reachable, where does
// it stop, what does a name point to, which devices are there. thermo-netd
// checks what is asked and starts Run, a service of its own with only the right
// to send and receive raw packets.
// SPDX-License-Identifier: AGPL-3.0-or-later
package tools

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	Unit        = "thermo-tools.service"
	RequestFile = "/run/thermopylae/tools.json"
	StatusFile  = "/run/thermo-tools/status.json"
)

// Wish is what someone asks for. Which fields count depends on the tool.
type Wish struct {
	Tool     string `json:"tool"`     // ping, trace, dns, port, scan, speed, neighbours or blocked
	Target   string `json:"target"`   // a name or address; for blocked the device, or empty
	Via      string `json:"via"`      // wan:NAME or vpn:NAME, or empty: as the router chooses; for scan and blocked also network:NAME
	Type     string `json:"type"`     // of DNS records
	Server   string `json:"server"`   // DNS server, or empty: the router's own
	To       string `json:"to"`       // blocked: where to, or empty
	Protocol string `json:"protocol"` // blocked: tcp, udp, icmp or empty
	Port     int    `json:"port"`
	// The connection that asks. Blocked leaves it out.
	Client netip.Addr `json:"client,omitzero"`
	Router netip.Addr `json:"router,omitzero"`
}

// Request is a checked wish, with what Run has to know of the configuration.
type Request struct {
	ID int64 `json:"id"`
	Wish
	Dev   string       `json:"dev,omitempty"`
	Mark  int          `json:"mark,omitempty"`  // selects the path
	Net   netip.Prefix `json:"net,omitzero"`    // scan: the router's address in the network
	Ports []string     `json:"ports,omitempty"` // neighbours
}

// Result is what came out so far.
type Result struct {
	Request
	State   string    `json:"state"` // running, done, failed
	Started time.Time `json:"started"`
	Updated time.Time `json:"updated"`
	Problem string    `json:"problem,omitempty"`
	Address string    `json:"address,omitempty"` // what the target's name points to

	Ping       *Ping       `json:"ping,omitempty"`
	Hops       []Hop       `json:"hops,omitempty"`
	DNS        *Answer     `json:"dns,omitempty"`
	Open       string      `json:"open,omitempty"` // port: open, refused, silent, unreachable
	MS         float64     `json:"ms,omitempty"`
	Devices    []Device    `json:"devices,omitempty"`
	Neighbours []Neighbour `json:"neighbours,omitempty"`
	Speed      *Speed      `json:"speed,omitempty"`
	Findings   []Finding   `json:"findings,omitempty"`
}

type Ping struct {
	Sent     int      `json:"sent"`
	Received int      `json:"received"`
	Min      float64  `json:"min"`
	Avg      float64  `json:"avg"`
	Max      float64  `json:"max"`
	Lines    []string `json:"lines"`
}

var (
	name  = regexp.MustCompile(`^[A-Za-z0-9_]([A-Za-z0-9_.-]{0,251}[A-Za-z0-9_.])?$`)
	types = []string{"A", "AAAA", "CNAME", "MX", "NS", "PTR", "SOA", "SRV", "TXT", "CAA"}
)

// address reads an address without a zone.
func address(s string) (netip.Addr, bool) {
	a, err := netip.ParseAddr(s)
	return a.Unmap(), err == nil && a.Zone() == ""
}

// Check looks at the fields that need no configuration, and tidies them.
func (w *Wish) Check() error {
	for _, s := range []*string{&w.Target, &w.Server, &w.To} {
		*s = strings.TrimSpace(*s)
	}
	if w.Port < 0 || w.Port > 65535 {
		return errors.New("a port is a number from 1 to 65535")
	}
	a, isAddr := address(w.Target)
	if isAddr {
		w.Target = a.String()
	}
	named := isAddr || name.MatchString(w.Target)
	switch w.Tool {
	case "ping", "trace", "port":
		if !named {
			return fmt.Errorf("%q is not a name or an address", w.Target)
		}
		if w.Tool == "port" && w.Port == 0 {
			return errors.New("which port?")
		}
	case "dns":
		if !named {
			return fmt.Errorf("%q is not a name or an address", w.Target)
		}
		if isAddr {
			w.Type = "PTR"
		} else if !slices.Contains(types, w.Type) {
			return fmt.Errorf("records of the type %q are not known here", w.Type)
		}
		if w.Server != "" {
			s, ok := address(w.Server)
			if !ok {
				return fmt.Errorf("the DNS server %q is not an address", w.Server)
			}
			w.Server = s.String()
		}
	case "scan", "neighbours":
	case "speed":
		if !isAddr {
			return fmt.Errorf("%q is not an address", w.Target)
		}
	case "blocked":
		if w.Target != "" && !isAddr {
			return fmt.Errorf("%q is not an address", w.Target)
		}
		if w.To != "" {
			to, ok := address(w.To)
			if !ok {
				return fmt.Errorf("%q is not an address", w.To)
			}
			if isAddr && to.Is4() != a.Is4() {
				return errors.New("one address is IPv4 and the other IPv6")
			}
			w.To = to.String()
		}
		if !slices.Contains([]string{"", "tcp", "udp", "icmp"}, w.Protocol) {
			return fmt.Errorf("the protocol %q is not known here", w.Protocol)
		}
		if w.Protocol == "icmp" && w.Port != 0 {
			return errors.New("icmp has no ports")
		}
	default:
		return fmt.Errorf("there is no tool %q", w.Tool)
	}
	return nil
}

// clean makes text from strangers safe to show.
func clean(s string, most int) string {
	s = strings.Map(func(c rune) rune {
		if c < ' ' || c == 0x7f || c >= 0x80 && c < 0xa0 {
			return ' '
		}
		return c
	}, strings.ToValidUTF8(s, "?"))
	if r := []rune(s); len(r) > most {
		s = string(r[:most]) + "…"
	}
	return strings.TrimSpace(s)
}
