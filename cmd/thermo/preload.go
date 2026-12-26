package main

// Loading games ahead: the commands, and what thermo-preload@SERVICE.service
// runs. SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/foreign"
	"github.com/comfuzio/thermopylae-os/internal/gamecache"
	"github.com/comfuzio/thermopylae-os/internal/netd"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

const preloadUsage = "usage: thermo preload [choose|start|stop|forget SERVICE]"

func servePreload(d *netd.Daemon, op string, decode func(any) error) (any, error) {
	if op == "preload" {
		return d.Preloads(), nil
	}
	var w netd.PreloadWish
	if err := decode(&w); err != nil {
		return nil, err
	}
	switch op {
	case "preload-games":
		return nil, d.ChooseGames(w)
	case "preload-start":
		return nil, d.Preload(w)
	case "preload-stop":
		return nil, d.StopPreload(w.Service)
	}
	return nil, fmt.Errorf("unknown operation %q", op)
}

func preloadCommand(args []string) error {
	var all []netd.PreloadStatus
	if err := rpc.Call(rpc.Netd, "preload", nil, &all, 30*time.Second); err != nil {
		return rootHint(err)
	}
	if len(args) == 0 {
		if len(all) == 0 {
			fmt.Println("Loading games ahead is off. Turn it on in the web interface, on the page Game cache.")
		}
		for _, s := range all {
			fmt.Printf("  %-12s %-8s %d games chosen", s.Service, s.State, len(s.Games))
			if s.Login && !s.SignedIn {
				fmt.Printf("  log in with: sudo thermo preload choose %s", s.Service)
			}
			if s.Progress != "" {
				fmt.Print("  " + s.Progress)
			}
			if l := s.Last; l != nil {
				fmt.Print("  last: " + l.Time.Local().Format("2006-01-02 15:04") + " ")
				switch {
				case l.Stopped:
					fmt.Print("stopped")
				case l.Run != nil:
					fmt.Printf("%d games, %s, %d failed", l.Run.Games, l.Run.Size, l.Run.Failed)
				default:
					fmt.Print(l.Problem)
				}
			}
			fmt.Println()
		}
		return nil
	}
	if len(args) != 2 {
		return errors.New(preloadUsage)
	}
	i := slices.IndexFunc(all, func(s netd.PreloadStatus) bool { return s.Service == args[1] })
	if i < 0 {
		return fmt.Errorf("loading games ahead is not turned on for %q", args[1])
	}
	s, p := &all[i], gamecache.FindPreloader(args[1])
	tell := func(op string, w netd.PreloadWish) error {
		w.Service = s.Service
		return rootHint(rpc.Call(rpc.Netd, op, w, nil, 30*time.Second))
	}
	switch args[0] {
	case "start":
		return tell("preload-start", netd.PreloadWish{})
	case "stop":
		return tell("preload-stop", netd.PreloadWish{})
	}
	if os.Geteuid() != 0 {
		return errors.New("this needs root: use sudo thermo")
	}
	if s.State != "idle" {
		return errors.New("it is loading games now: wait, or stop it first")
	}
	dir := filepath.Join(netd.PreloadDir, p.Name)
	switch args[0] {
	case "forget":
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
		no := false
		return tell("preload-games", netd.PreloadWish{SignedIn: &no})
	case "choose":
		if err := preloadFolder(p, s.Games); err != nil {
			return err
		}
		fmt.Printf("This is the program of tpill90 for %s. What you type goes to it, not to thermopylae-os.\n\n", gamecache.Find(p.Name).Title)
		cmd := exec.Command("podman", preloadArgs(p, s.Cache, true, "select-apps")...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		runErr := cmd.Run()
		b, _ := foreign.ReadFile(filepath.Join(dir, gamecache.SelectedFile))
		in := p.Account == ""
		if !in {
			f, err := foreign.Open(filepath.Join(dir, p.Account))
			if err == nil {
				if st, err := f.Stat(); err == nil {
					in = st.Size() > 0
				}
				f.Close()
			}
		}
		games := p.ReadSelected(b)
		if err := tell("preload-games", netd.PreloadWish{Games: games, SignedIn: &in}); err != nil {
			return err
		}
		if runErr != nil {
			return fmt.Errorf("the program ended with an error: %w", runErr)
		}
		fmt.Printf("\n%d games are chosen.\n", len(games))
		return nil
	}
	return errors.New(preloadUsage)
}

// preloadFolder makes the folder of a program, with the chosen games in it.
func preloadFolder(p *gamecache.Preloader, games []gamecache.Game) error {
	// Only root gets in: there is a login in it.
	if err := os.MkdirAll(netd.PreloadDir, 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(netd.PreloadDir, p.Name), 0o700); err != nil {
		return err
	}
	// The program can write there: never follow a link that it made.
	root, err := os.OpenRoot(filepath.Join(netd.PreloadDir, p.Name))
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Remove(gamecache.SelectedFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := root.OpenFile(gamecache.SelectedFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(p.Selected(games))
	return errors.Join(err, f.Close())
}

// preloadArgs is for Podman. The program shares the network of the cache, which
// it finds at 127.0.0.1, and nothing else.
func preloadArgs(p *gamecache.Preloader, cache string, terminal bool, args ...string) []string {
	name, mode := "thermo-preload-"+p.Name, "--cgroups=split"
	a := []string{"run", "--rm", "--replace", "--quiet", "--pull=newer", "--network=container:" + cache,
		"--userns=auto", "--memory=1g", "--memory-swap=1g", "--cpus=2", "--pids-limit=512",
		"--cap-drop=all", "--security-opt=no-new-privileges", "--security-opt=seccomp=" + config.ContainerCalls,
		"--label=thermopylae=1", "--volume=" + filepath.Join(netd.PreloadDir, p.Name) + ":" + p.Folder + ":U"}
	if terminal {
		name, mode = "thermo-choose-"+p.Name, "--interactive"
		a = append(a, "--tty")
	} else {
		a = append(a, "--log-driver=none")
	}
	return append(append(a, mode, "--name="+name, "--", p.Image), args...)
}

// preloadRun loads games ahead, for thermo-preload@SERVICE.service.
func preloadRun(args []string) error {
	if len(args) != 1 || gamecache.FindPreloader(args[0]) == nil {
		return errors.New("the service is missing")
	}
	p := gamecache.FindPreloader(args[0])
	o, err := netd.ReadPreloadOrder(p.Name)
	if err != nil {
		return err
	}
	var r netd.PreloadResult
	if err = preloadFolder(p, o.Games); err == nil {
		words := []string{"prefill", "--no-ansi"}
		if x := p.What[o.What]; x != "" {
			words = append(words, x)
		}
		cmd := exec.Command("podman", preloadArgs(p, o.Cache, false, words...)...)
		var end tail
		cmd.Stdout = io.MultiWriter(os.Stdout, &end)
		cmd.Stderr = cmd.Stdout
		err = cmd.Run()
		if r.Run = gamecache.Summary(end.String()); r.Run == nil {
			r.Problem = end.last()
		}
	}
	if err != nil && r.Problem == "" {
		r.Problem = err.Error()
	}
	return errors.Join(err, netd.PreloadEnded(p.Name, r))
}

// tail keeps the end of what a program writes.
type tail struct{ b []byte }

func (t *tail) Write(p []byte) (int, error) {
	if t.b = append(t.b, p...); len(t.b) > 16<<10 {
		t.b = bytes.Clone(t.b[len(t.b)-8<<10:])
	}
	return len(p), nil
}
func (t *tail) String() string { return string(t.b) }

// last is the last line with letters in it.
func (t *tail) last() string {
	l := strings.Split(string(t.b), "\n")
	for _, s := range slices.Backward(l) {
		if s = strings.TrimSpace(s); strings.ContainsAny(s, "aeiou") {
			return s[:min(len(s), 300)]
		}
	}
	return ""
}
