package main

// DNS blocking from the command line. SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/blocklists"
	"github.com/comfuzio/thermopylae-os/internal/netd"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

func dnsCommand(args []string) error {
	switch {
	case len(args) == 0:
		var s netd.DNSStatus
		if err := rpc.Call(rpc.Netd, "dns", nil, &s, 10*time.Second); err != nil {
			return rootHint(err)
		}
		printDNS(&s)
		return nil
	case args[0] == "pause" && len(args) == 2:
		minutes, err := strconv.Atoi(args[1])
		if args[1] == "off" {
			minutes, err = 0, nil
		}
		if err != nil {
			return errors.New("usage: thermo dns pause MINUTES|off")
		}
		return rootHint(rpc.Call(rpc.Netd, "dns-pause", minutes, nil, 30*time.Second))
	case args[0] == "update" && len(args) == 1:
		if err := rpc.Call(rpc.Netd, "dns-update", nil, nil, 30*time.Second); err != nil {
			return rootHint(err)
		}
		fmt.Println("The lists are being downloaded.")
		return nil
	}
	return errors.New("usage: thermo dns [pause MINUTES|off | update]")
}

func printDNS(s *netd.DNSStatus) {
	if !s.On {
		fmt.Println("No network blocks names. Set dns.blocking to change that.")
	} else if !s.PausedUntil.IsZero() {
		fmt.Printf("Blocking is paused until %s.\n", s.PausedUntil.Local().Format("15:04"))
	} else {
		fmt.Println("Blocking is on.")
	}
	for _, l := range s.Lists {
		fmt.Printf("  %-16s %8d names  %s\n", l.Name, l.Entries, l.Title)
		if l.Error != "" {
			fmt.Printf("  %-16s last download failed: %s\n", "", l.Error)
		}
		if l.Problem != "" {
			fmt.Printf("  %-16s not in use: %s\n", "", l.Problem)
		}
	}
	c := s.Counts
	fmt.Printf("\nLast 24 hours: %d questions, %d blocked\n", c.Questions, c.Blocked)
	if !s.Counting && s.On {
		fmt.Println("(the DNS server does not report yet)")
	}
	for _, x := range c.TopBlocked {
		fmt.Printf("  %6d  %s\n", x.Count, x.Name)
	}
	if len(c.TopClients) > 0 {
		fmt.Println("\nDevices that ask the most")
	}
	for _, x := range c.TopClients {
		fmt.Printf("  %6d  %-16s %d blocked\n", x.Questions, x.Address, x.Blocked)
	}
}

// blocklistsUpdate downloads the lists that thermo-netd wants, into DIR.
func blocklistsUpdate(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: thermo blocklists-update DIR")
	}
	if why := os.Getenv("SERVICE_RESULT"); why != "" { // systemd: it has ended
		return blocklists.Ended(args[0], why)
	}
	wanted, err := blocklists.ReadWanted(blocklists.Wanted)
	if err != nil {
		return err
	}
	return blocklists.Update(args[0], wanted)
}
