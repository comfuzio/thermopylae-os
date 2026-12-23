package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/comfuzio/thermopylae-os/internal/netd"
	"github.com/comfuzio/thermopylae-os/internal/packages"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

// update looks for a new version of the system, or installs it.
func update(args []string) error {
	if os.Geteuid() != 0 {
		return rootHint(os.ErrPermission)
	}
	switch {
	case len(args) == 0:
		return updateCheck()
	case len(args) == 1 && args[0] == "install":
		if err := updateCheck(); err != nil {
			return err
		}
		return updateInstall()
	}
	return errors.New("usage: thermo update [install]")
}

func updateStatus() (u netd.UpdateStatus, err error) {
	err = rpc.Call(rpc.Netd, "update", nil, &u, 30*time.Second)
	return u, err
}

func updateCheck() error {
	if err := rpc.Call(rpc.Netd, "update-check", nil, nil, time.Minute); err != nil {
		return rootHint(err)
	}
	for packages.Current(packages.System).Busy {
		time.Sleep(200 * time.Millisecond)
	}
	u, err := updateStatus()
	if err != nil {
		return err
	}
	fmt.Printf("This router runs version %s.\n", u.Version)
	printSupport(u.SystemStatus, true)
	for _, w := range u.Keys {
		fmt.Println(w)
	}
	if u.Failed != "" {
		fmt.Printf("Version %s did not start, so this one runs again.\n", u.Failed)
	}
	if u.Ready != "" {
		fmt.Printf("Version %s is installed and starts at the next restart: thermo restart\n", u.Ready)
	}
	if u.Check.Error != "" {
		return fmt.Errorf("no news from the update server: %s", u.Check.Error)
	}
	switch {
	case u.Update != "":
		fmt.Printf("Version %s is available. To install it: thermo update install\n", u.Update)
		fmt.Print(printable(news(u.News)))
	case u.Failed != "" && u.Failed == u.Latest:
		fmt.Println("There is nothing newer than that yet.")
	case u.Ready == "":
		fmt.Println("There is no newer version.")
	}
	return nil
}

func printSupport(u netd.SystemStatus, always bool) {
	switch {
	case u.Support == "ended":
		fmt.Printf("Support for this early version ended on %s. Everything keeps working, but please update.\n", u.SupportEnd)
	case u.Support == "soon" || always && u.SupportEnd != "":
		fmt.Printf("This early version is supported until %s.\n", u.SupportEnd)
	}
}

var kinds = map[string]string{"security": "Security", "new": "New", "changed": "Changed", "fixed": "Fixed", "removed": "Removed"}

// news writes what is new for the console.
func news(all []packages.Release) string {
	var b strings.Builder
	for _, r := range all {
		fmt.Fprintf(&b, "\nWhat is new in %s:\n", r.Version)
		if r.Intro != "" {
			fmt.Fprintf(&b, "\n%s\n", r.Intro)
		}
		for _, g := range r.Groups {
			b.WriteString("\n")
			if k := kinds[g.Kind]; k != "" {
				b.WriteString(k + ":\n")
			}
			for _, i := range g.Items {
				b.WriteString("- " + i + "\n")
			}
		}
	}
	if b.Len() > 0 {
		b.WriteString("\n")
	}
	return b.String()
}

// printable keeps control characters away from the terminal.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

func updateInstall() error {
	u, err := updateStatus()
	if err != nil || u.Update == "" {
		return err
	}
	if err := rpc.Call(rpc.Netd, "update-install", nil, nil, time.Minute); err != nil {
		return err
	}
	shown := int64(-1)
	for {
		p := packages.Current(packages.SystemInstall)
		if p.Busy && p.Done != shown {
			shown = p.Done
			fmt.Printf("\r  installing: %d %% ", shown)
		}
		if !p.Busy {
			fmt.Println()
			if p.Error != "" {
				return errors.New(p.Error)
			}
			fmt.Printf("Version %s is installed. It starts when you restart the router: thermo restart\n"+
				"If it does not start, this version comes back by itself.\n", u.Update)
			return nil
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func restart([]string) error {
	if err := rpc.Call(rpc.Netd, "restart", nil, nil, time.Minute); err != nil {
		return rootHint(err)
	}
	fmt.Println("The router restarts now.")
	return nil
}
