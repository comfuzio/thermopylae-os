// Package speed is the other end of a speed test: iperf3, for a while and only
// for the networks that somebody chose. The firewall opens its port just as long.
// SPDX-License-Identifier: AGPL-3.0-or-later
package speed

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"os/exec"
	"strconv"
	"time"
)

const (
	Unit     = "thermo-speed.service"
	WishFile = "/run/thermopylae/services/speed.json" // gone after a restart, and so is the server
	Port     = 5201                                   // iperf3's own
)

// Wish is what thermo-netd asks Run for.
type Wish struct {
	On    []string  `json:"on"` // network:NAME or wireguard:NAME
	Until time.Time `json:"until"`
}

// Read returns the wish, or an empty one.
func Read(path string) (w Wish) {
	if b, err := os.ReadFile(path); err != nil || json.Unmarshal(b, &w) != nil {
		return Wish{}
	}
	return w
}

// Run is thermo-speed.service. iperf3 gives up after some errors, such as a
// client that vanishes at the wrong moment, so it is started again until the end.
func Run() error {
	w := Read(WishFile)
	ctx, stop := context.WithDeadline(context.Background(), w.Until)
	defer stop()
	return serve(ctx, "/usr/bin/iperf3", time.Second)
}

func serve(ctx context.Context, program string, pause time.Duration) error {
	for ctx.Err() == nil {
		c := exec.CommandContext(ctx, program, "-s", "-p", strconv.Itoa(Port))
		c.Stderr = os.Stderr // its results, with addresses, are for the client only
		err := c.Run()
		if errors.Is(err, os.ErrNotExist) {
			return err
		}
		if ctx.Err() == nil {
			log.Printf("iperf3 ended: %v", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(pause):
		}
	}
	return nil
}
