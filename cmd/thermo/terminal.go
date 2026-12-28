package main

import (
	"log"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/rpc"
	"github.com/comfuzio/thermopylae-os/internal/terminal"
)

// runTerminal is one terminal in the web interface. systemd starts it for each,
// with the connection as standard input. The web server cannot start a shell
// without a pass, which only a login with the right password makes.
func runTerminal([]string) error {
	c, err := net.FileConn(os.Stdin)
	if err != nil {
		return err
	}
	ask := func(opened string) error { return rpc.Call(rpc.Netd, "terminal", opened, nil, 5*time.Second) }
	return terminal.Guard{
		Allowed: func() error { return ask("") },
		Check: func(user, pass string) error {
			err := terminal.System.Check(user, pass)
			if err == nil {
				err = isAdmin(user) // may have changed since the login
			}
			if err != nil {
				log.Printf("a terminal was refused: %v", err)
			}
			return err
		},
		Opened: func(user, from string) error {
			if a, err := netip.ParseAddr(from); err == nil {
				from = a.String()
			} else {
				from = "an unknown address"
			}
			log.Printf("%s opened a terminal from %s", user, from)
			return ask(user)
		},
		// A login like any other: the administrator's own account and settings.
		Shell: func(user string) *exec.Cmd {
			cmd := exec.Command("/usr/bin/runuser", "-l", user)
			cmd.Dir = "/"
			cmd.Env = []string{"TERM=xterm-256color", "PATH=" + os.Getenv("PATH")}
			return cmd
		},
		Idle: terminal.Idle, Every: 5 * time.Second,
	}.Serve(c)
}
