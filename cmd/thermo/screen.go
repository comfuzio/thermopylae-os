package main

import (
	"fmt"
	"os"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/netd"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
	"github.com/comfuzio/thermopylae-os/internal/screen"
)

// loginScreen shows the live screen on the terminal it was started on, and
// prints the user name that was typed there. libexec/thermopylae/console starts
// it, and then the login.
func loginScreen([]string) error {
	name, err := screen.Run(os.Stdin, netd.Version(), netd.ConsoleFile, func() error {
		return rpc.Call(rpc.Netd, "emergency", netd.EmergencyWish{On: true, Console: true}, nil, 30*time.Second)
	})
	if err == nil {
		fmt.Println(name)
	}
	return err
}
