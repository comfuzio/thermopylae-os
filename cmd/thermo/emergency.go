package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/netd"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

const emergencyUsage = "usage: thermo emergency on [-keep ADDRESS | -console], or thermo emergency off"

func emergencyCommand(args []string) error {
	w, err := emergencyWish(args, sshClient)
	if err != nil {
		return err
	}
	if err := rpc.Call(rpc.Netd, "emergency", w, nil, 30*time.Second); err != nil {
		return rootHint(err)
	}
	switch {
	case !w.On:
		fmt.Println("The emergency is over. The router works as configured again.")
	case w.Address != "":
		fmt.Printf("Every connection is cut. Only %s stays connected.\nThis lasts, also through a restart, until: thermo emergency off\n", w.Address)
	default:
		fmt.Print("Every connection is cut. Only this console is left.\nThis lasts, also through a restart, until: thermo emergency off\n")
	}
	return nil
}

// emergencyWish reads the arguments. Whoever is logged in over SSH stays
// connected without having to say so.
func emergencyWish(args []string, ssh func() string) (w netd.EmergencyWish, err error) {
	switch {
	case len(args) == 1 && args[0] == "off":
	case len(args) == 3 && args[0] == "on" && args[1] == "-keep":
		w = netd.EmergencyWish{On: true, Address: args[2]}
	case len(args) == 2 && args[0] == "on" && args[1] == "-console":
		w = netd.EmergencyWish{On: true, Console: true}
	case len(args) == 1 && args[0] == "on":
		if w = (netd.EmergencyWish{On: true, Address: ssh()}); w.Address == "" {
			return w, errors.New("who should stay connected? Say it with -keep ADDRESS, or -console to leave only the console")
		}
	default:
		return w, errors.New(emergencyUsage)
	}
	return w, nil
}

// sshClient is the address this login came from. sudo takes the variable away,
// so it is looked for in the programs that started this one, too.
func sshClient() string {
	for pid := os.Getpid(); pid > 1; {
		env, _ := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
		for v := range strings.SplitSeq(string(env), "\x00") {
			if c, ok := strings.CutPrefix(v, "SSH_CONNECTION="); ok {
				a, _, _ := strings.Cut(c, " ")
				return a
			}
		}
		stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			return ""
		}
		// "pid (name) state parent": a name can have spaces and brackets.
		f := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
		if len(f) < 2 {
			return ""
		}
		pid, _ = strconv.Atoi(f[1])
	}
	return ""
}
