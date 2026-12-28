package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/foreign"
	"github.com/comfuzio/thermopylae-os/internal/netd"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
	"github.com/comfuzio/thermopylae-os/internal/tftp"
)

// tftpCommand shows and switches the files for devices.
func tftpCommand(args []string) error {
	w, show, err := tftpWish(args)
	if err != nil {
		return err
	}
	if !show {
		if err := rpc.Call(rpc.Netd, "tftp-set", w, nil, time.Minute); err != nil {
			return rootHint(err)
		}
	}
	var s netd.TFTPStatus
	if err := rpc.Call(rpc.Netd, "tftp", nil, &s, time.Minute); err != nil {
		return rootHint(err)
	}
	switch {
	case len(s.Networks) == 0:
		fmt.Println("No network may fetch files. Choose one on the page Files for devices.")
	case !s.On:
		fmt.Println("Off. Turn it on for an hour: thermo tftp on")
	case !s.Running:
		fmt.Println("On, but it does not run. See: journalctl -u " + tftp.Unit)
	case s.Until.IsZero():
		fmt.Printf("On for %s, until you turn it off.\n", strings.Join(s.Networks, ", "))
	default:
		fmt.Printf("On for %s, until %s.\n", strings.Join(s.Networks, ", "), s.Until.Local().Format("15:04, 2 January"))
	}
	if !show {
		return nil
	}
	files, err := (&tftp.Store{Dir: tftp.Dir}).List()
	if err != nil {
		return rootHint(err)
	}
	fmt.Println("\nFiles:")
	for _, f := range files {
		fmt.Printf("  %10d  %s\n", f.Size, f.Name)
	}
	var asked []tftp.Request
	foreign.ReadJSON(tftp.LogFile, &asked)
	fmt.Println("\nWho asked, the newest last:")
	for _, r := range asked {
		more := ""
		if r.Other != "" {
			more = ", but there is " + r.Other
		}
		if r.Count > 1 {
			more += fmt.Sprintf(" (%d times)", r.Count)
		}
		fmt.Printf("  %s  %-15s  %-8s  %s%s\n", r.Time.Local().Format("02 Jan 15:04:05"), r.Address, r.Result, r.File, more)
	}
	return nil
}

func tftpWish(args []string) (w netd.TFTPWish, show bool, err error) {
	switch {
	case len(args) == 0:
		return w, true, nil
	case len(args) == 1 && args[0] == "off":
		return w, false, nil
	case len(args) == 1 && args[0] == "on":
		return netd.TFTPWish{On: true, Minutes: 60}, false, nil
	case len(args) == 2 && args[0] == "on":
		if n, err := strconv.Atoi(args[1]); err == nil && n >= 0 {
			return netd.TFTPWish{On: true, Minutes: n}, false, nil
		}
	}
	return w, false, errors.New("usage: thermo tftp, thermo tftp on [MINUTES], or thermo tftp off")
}
