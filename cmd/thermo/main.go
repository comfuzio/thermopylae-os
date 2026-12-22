// Command thermo is the single thermopylae-os binary. Daemons run as
// subcommands of it (thermo guard); the rest are console tools.
//
//	thermo guard                 run the commit rollback daemon
//	thermo arm <rev> [seconds]   apply-pending: start the timer for a generation
//	thermo confirm [nonce]       keep the pending change (root needs no nonce)
//	thermo rollback              revert the pending change now
//	thermo status                show the confirmed and pending generations
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/guard"
)

const (
	defaultRoot   = "/var/lib/thermopylae"
	defaultSocket = "/run/thermopylae/guard.sock"
	defaultRescue = "/usr/share/thermopylae/boot.nft"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "guard":
		err = runGuard(args)
	case "arm", "confirm", "rollback", "status":
		err = runClient(cmd, args)
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "thermo:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: thermo guard | arm <rev> [seconds] | confirm [nonce] | rollback | status")
	os.Exit(2)
}

func runGuard(args []string) error {
	fs := flag.NewFlagSet("guard", flag.ExitOnError)
	root := fs.String("root", defaultRoot, "directory holding gen/, confirmed and pending.json")
	sock := fs.String("socket", defaultSocket, "control socket")
	rescue := fs.String("rescue", defaultRescue, "ruleset loaded when there is nothing to go back to")
	_ = fs.Parse(args)

	g := &guard.Guard{
		Root:    *root,
		Applier: guard.NftApplier{RescueRuleset: *rescue},
		Clock:   guard.SystemClock{},
		Log:     log.New(os.Stderr, "", 0), // journald adds the time
	}
	// Resume before listening: a timer that ran out while we were down fires now.
	if err := g.Resume(); err != nil {
		return err
	}
	// The socket's group (set by systemd's RuntimeDirectory) is who may commit.
	l, err := guard.Listen(*sock, 0o660)
	if err != nil {
		return err
	}
	stop := make(chan struct{})
	go func() {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
		<-sig
		// Stopping does not cancel a pending commit: pending.json stays, and
		// the next start resumes it.
		close(stop)
		l.Close()
	}()
	go g.Run(stop)
	return g.Serve(l)
}

func runClient(cmd string, args []string) error {
	sock := os.Getenv("THERMO_GUARD_SOCKET")
	if sock == "" {
		sock = defaultSocket
	}
	var req guard.Request
	switch cmd {
	case "arm":
		if len(args) < 1 || len(args) > 2 {
			usage()
		}
		rev, err := strconv.ParseInt(args[0], 10, 64)
		if err != nil {
			return fmt.Errorf("bad revision %q", args[0])
		}
		secs := int64(60)
		if len(args) == 2 {
			if secs, err = strconv.ParseInt(args[1], 10, 64); err != nil {
				return fmt.Errorf("bad timeout %q", args[1])
			}
		}
		req = guard.Request{Op: "arm", To: rev, TimeoutMs: secs * 1000}
	case "confirm":
		req = guard.Request{Op: "confirm"}
		if len(args) == 1 {
			req.Nonce = args[0]
		}
	case "rollback":
		req = guard.Request{Op: "revert", Reason: "console"}
	case "status":
		req = guard.Request{Op: "status"}
	}
	resp, err := guard.Call(sock, req)
	if err != nil {
		return err
	}
	if cmd == "status" {
		out, _ := json.MarshalIndent(resp, "", "  ")
		fmt.Println(string(out))
	} else {
		printResult(cmd, resp)
	}
	if !resp.OK {
		return fmt.Errorf("%s", resp.Error)
	}
	return nil
}

func printResult(cmd string, r guard.Response) {
	if !r.OK {
		return
	}
	switch cmd {
	case "arm":
		p := r.Pending
		fmt.Printf("generation %d armed; it reverts to %d in %s unless confirmed\nnonce %s\n",
			p.To, p.From, time.Duration(p.RemainingMs)*time.Millisecond, r.Nonce)
	case "confirm":
		fmt.Printf("generation %d confirmed\n", r.Confirmed)
	case "rollback":
		if r.Confirmed == 0 {
			fmt.Println("reverted; nothing was confirmed before, so the rescue ruleset is loaded")
		} else {
			fmt.Printf("reverted to generation %d\n", r.Confirmed)
		}
	}
}
