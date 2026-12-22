package main

import (
	"errors"
	"log"
	"net"
	"os"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/assistant"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

// runAssistant is the service thermo-assistant. systemd starts it when the web
// interface asks, and it ends again when nothing needs it. It keeps the key and
// is the only part that talks to the AI provider.
func runAssistant([]string) error {
	if os.Getenv("LISTEN_FDS") != "1" {
		return errors.New("this is started by systemd, with a socket")
	}
	l, err := net.FileListener(os.NewFile(3, "assistant.sock"))
	if err != nil {
		return err
	}
	d := assistant.New(os.Getenv("STATE_DIRECTORY"))
	if err := d.Load(); err != nil {
		log.Print(err)
	}
	go func() {
		for range time.Tick(5 * time.Second) {
			if d.Idle() {
				os.Exit(0)
			}
		}
	}()
	ready()
	return rpc.Serve(l, d.Handle)
}
