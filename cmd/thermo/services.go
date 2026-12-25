package main

import (
	"errors"
	"fmt"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/netd"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

func serviceCommand(args []string) error {
	switch {
	case len(args) == 0:
		var l []netd.ServiceState
		if err := rpc.Call(rpc.Netd, "services", nil, &l, 30*time.Second); err != nil {
			return rootHint(err)
		}
		for _, s := range l {
			fmt.Printf("  %-12s %-9s", s.Name, s.State)
			if s.Restarts > 0 {
				fmt.Printf(" restarted by itself: %d", s.Restarts)
			}
			fmt.Println()
		}
		return nil
	case len(args) == 2:
		return rootHint(rpc.Call(rpc.Netd, "service", netd.ServiceWish{Action: args[0], Name: args[1]}, nil, 30*time.Second))
	}
	return errors.New("usage: thermo service [start|stop|restart NAME]")
}

func statisticsCommand(args []string) error {
	if len(args) != 1 || args[0] != "clear" {
		return errors.New("usage: thermo statistics clear")
	}
	return rootHint(rpc.Call(rpc.Netd, "statistics-clear", nil, nil, 30*time.Second))
}
