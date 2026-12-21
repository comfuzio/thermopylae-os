package main

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/cloud"
	"github.com/comfuzio/thermopylae-os/internal/netd"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

// runCloud is the service thermo-cloud. systemd starts it with the system, and
// when someone asks on its socket. Without a link it ends again after a minute.
func runCloud([]string) error {
	url, err := os.ReadFile(netd.CloudURL)
	if err != nil {
		return err
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return err
	}
	if os.Getenv("LISTEN_FDS") != "1" {
		return errors.New("this is started by systemd, with a socket")
	}
	l, err := net.FileListener(os.NewFile(3, "cloud.sock"))
	if err != nil {
		return err
	}
	c := cloud.New(os.Getenv("STATE_DIRECTORY"), string(url), string(boot), func(op string, args, out any) error {
		return rpc.Call(rpc.NetdCloud, op, args, out, 30*time.Second)
	})
	if err := c.Load(); err != nil {
		log.Print(err)
	}
	go func() {
		for range time.Tick(5 * time.Second) {
			if c.Idle() {
				os.Exit(0)
			}
		}
	}()
	ready()
	return rpc.Serve(l, c.Handle)
}

// serveCloud answers thermo-cloud, which may know and ask no more than this.
func serveCloud(d *netd.Daemon) rpc.Handler {
	return func(op string, decode func(any) error) (any, error) {
		switch op {
		case "report":
			return d.CloudReport(), nil
		case "update":
			var a [2]string
			if err := decode(&a); err != nil {
				return nil, err
			}
			return d.CloudUpdate(a[0], a[1])
		}
		return nil, fmt.Errorf("unknown operation %q", op)
	}
}

// cloudCommand links this router to the cloud, or ends that.
func cloudCommand(args []string) error {
	if os.Geteuid() != 0 {
		return rootHint(os.ErrPermission)
	}
	var s netd.CloudSettings
	if err := rpc.Call(rpc.Netd, "cloud", nil, &s, 30*time.Second); err != nil {
		return rootHint(err)
	}
	if !s.Supported {
		return errors.New("this edition has no cloud link")
	}
	allow := func(on bool) error { return rpc.Call(rpc.Netd, "cloud-updates", on, nil, 30*time.Second) }
	switch {
	case len(args) == 0:
		return cloudStatus(s)
	case args[0] == "link" && (len(args) == 2 || len(args) == 3 && args[1] == "-no-updates"):
		var c cloud.Status
		if err := rpc.Call(rpc.Cloud, "status", nil, &c, 30*time.Second); err != nil {
			return err
		}
		if !c.Linked { // or it would only change the switch
			if err := allow(len(args) == 2); err != nil {
				return err
			}
		}
		if err := rpc.Call(rpc.Cloud, "link", args[len(args)-1], nil, 2*time.Minute); err != nil {
			return err
		}
		fmt.Println("This router is linked.")
		return cloudCommand(nil)
	case len(args) == 1 && args[0] == "unlink":
		var u cloud.Unlinked
		if err := rpc.Call(rpc.Cloud, "unlink", nil, &u, time.Minute); err != nil {
			return err
		}
		fmt.Println("This router is not linked any more.")
		if !u.Told {
			fmt.Println("The cloud could not be told. Please remove the router there, too.")
		}
		return allow(false)
	case len(args) == 2 && args[0] == "updates" && (args[1] == "on" || args[1] == "off"):
		if err := allow(args[1] == "on"); err != nil {
			return err
		}
		fmt.Println("The cloud may start updates:", args[1])
		return nil
	}
	return errors.New("usage: thermo cloud [link [-no-updates] CODE | unlink | updates on|off]")
}

func cloudStatus(s netd.CloudSettings) error {
	var c cloud.Status
	if err := rpc.Call(rpc.Cloud, "status", nil, &c, 30*time.Second); err != nil {
		return err
	}
	if !c.Linked {
		if c.Ended != "" {
			fmt.Println(c.Ended)
		}
		var lines []string
		for _, l := range s.Report.Lines {
			lines = append(lines, l.Name)
		}
		fmt.Printf("This router is not linked to the cloud. It does not need to be: updates come either way.\n\n"+
			"To link it, get a code from the cloud: thermo cloud link CODE\n"+
			"The cloud then gets: the name (%s), the version, the processor type, how long the\n"+
			"router runs, and for each connection to your provider (%s): its name, port, VLAN\n"+
			"and priority, how it connects, whether it is up, and since when. No addresses or logins.\n"+
			"It may also start updates; to not allow that: thermo cloud link -no-updates CODE\n", s.Report.Name, cmp.Or(strings.Join(lines, ", "), "none yet"))
		return nil
	}
	fmt.Printf("This router is linked to the account %s since %s.\n", c.Account, c.Since.Local().Format("2006-01-02 15:04"))
	if c.Contact != nil {
		fmt.Printf("The cloud last answered on %s.\n", c.Contact.Local().Format("2006-01-02 15:04"))
	}
	if c.Problem != "" {
		fmt.Println(c.Problem)
	}
	may := map[bool]string{true: "yes. Not any more: thermo cloud updates off", false: "no. To allow it: thermo cloud updates on"}
	fmt.Printf("The cloud may start updates: %s\n", may[s.Updates])
	if c.Sent != nil {
		fmt.Printf("\nThe last message to the cloud, as it was sent:\n%s\n", c.Sent)
	}
	return nil
}
