package main

// Disks for the data of containers, and the game cache: the commands, and what
// their services run. SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"bufio"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/gamecache"
	"github.com/comfuzio/thermopylae-os/internal/netd"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

func gb(n int64) string {
	if n < 1e9 {
		return fmt.Sprintf("%.0f MB", float64(n)/1e6)
	}
	return fmt.Sprintf("%.1f GB", float64(n)/1e9)
}

func diskCommand(args []string) error {
	var all []netd.DiskInfo
	if err := rpc.Call(rpc.Netd, "disks", nil, &all, 30*time.Second); err != nil {
		return rootHint(err)
	}
	switch {
	case len(args) == 0:
		for _, x := range all {
			what := "holds " + strings.Join(x.Holds, ", ")
			switch {
			case x.System:
				what = "the router's own, or in use"
			case x.Name != "":
				what = "your disk " + x.Name
			case x.Ready != "":
				what = fmt.Sprintf("made ready before, as %s: uuid %s", x.Label, x.Ready)
			case x.Data:
				what = "has no partitions, but something is written on it"
			case x.Empty:
				what = "empty"
			case len(x.Holds) == 0:
				what = "has partitions"
			}
			fmt.Printf("  %-14s %10s  %-28s %s\n", x.Path, gb(x.Size), x.Model, what)
		}
		var s netd.Status
		if err := rpc.Call(rpc.Netd, "status", nil, &s, 30*time.Second); err != nil {
			return rootHint(err)
		}
		if len(s.Disks) > 0 {
			fmt.Println("\nIn the configuration")
		}
		for _, k := range s.Disks {
			fmt.Printf("  %-14s %-9s %s of %s free\n", k.Name, k.State, gb(k.Free), gb(k.Size))
		}
		return nil
	case len(args) == 3 && args[0] == "prepare":
		i := slices.IndexFunc(all, func(x netd.DiskInfo) bool { return x.Path == args[1] })
		if i < 0 {
			return fmt.Errorf("there is no disk %s: thermo disk lists them", args[1])
		}
		x := all[i]
		fmt.Printf("%s, %s, %s: everything on it will be ERASED for good.\nType its new name, %s, to go on: ", x.Path, gb(x.Size), x.Model, args[2])
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if strings.TrimSpace(line) != args[2] {
			return errors.New("nothing was changed")
		}
		var k config.Disk
		if err := rpc.Call(rpc.Netd, "disk-prepare", netd.DiskWish{Path: x.Path, Serial: x.Serial, Size: x.Size, Name: args[2]}, &k, 3*time.Minute); err != nil {
			return rootHint(err)
		}
		fmt.Printf("It is ready. Add it to \"disks\" in the configuration:\n  {\"name\": %q, \"uuid\": %q}\n", k.Name, k.UUID)
		return nil
	}
	return errors.New("usage: thermo disk [prepare PATH NAME]")
}

// oneName is for the services thermo-disk@NAME.
func oneName(f func(string) error) func([]string) error {
	return func(args []string) error {
		if len(args) != 1 || !config.DiskName(args[0]) {
			return errors.New("the name of a disk is missing")
		}
		return f(args[0])
	}
}

func cacheCommand([]string) error {
	var s netd.Status
	if err := rpc.Call(rpc.Netd, "status", nil, &s, 30*time.Second); err != nil {
		return rootHint(err)
	}
	g := s.GameCache
	if g == nil {
		fmt.Println("There is no game cache. Set it up in the web interface, on the page Game cache.")
		return nil
	}
	switch {
	case g.Working:
		fmt.Println("The game cache works.")
	case g.Problem == "disk":
		fmt.Println("Its disk is missing. Games come from the internet.")
	case g.Problem == "names":
		fmt.Println("The names of the game services are not downloaded yet. Games come from the internet.")
	default:
		fmt.Println("Its container does not answer. Games come from the internet.")
	}
	for _, name := range slices.Sorted(maps.Keys(g.Traffic)) {
		title := "Other"
		if s := gamecache.Find(name); s != nil {
			title = s.Title
		}
		t := g.Traffic[name]
		fmt.Printf("  %-24s %10s from the cache, %10s from the internet\n", title, gb(t.Hit), gb(t.Miss))
	}
	return nil
}

// waitForDisks lets a container start only with its disks. Without one, its data
// would go to the router's memory.
func waitForDisks(args []string) error {
	for _, a := range args {
		v, ok := strings.CutPrefix(a, "--volume="+config.DiskDir+"/")
		if !ok {
			continue
		}
		name, _, _ := strings.Cut(v, "/")
		for i := 0; !netd.DiskMounted(name); i++ {
			if i == 20 {
				return fmt.Errorf("its disk %s is not there", name)
			}
			time.Sleep(time.Second)
		}
	}
	return nil
}
