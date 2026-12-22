package suricata

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Run starts Suricata and stays with it: it hands Suricata's own messages to
// the journal, and keeps its alerts in RunDir/status.json, where thermo-netd
// reads them. systemd starts it as a user with only the network capabilities
// that Suricata needs, with the package in place. If Suricata ends, so does
// this, and systemd starts both again.
func Run() error {
	state, run := os.Getenv("STATE_DIRECTORY"), os.Getenv("RUNTIME_DIRECTORY")
	if state == "" || run == "" {
		return fmt.Errorf("only systemd runs this")
	}
	var s Settings
	if !Read(SettingsFile, &s) {
		return fmt.Errorf("%s cannot be read", SettingsFile)
	}
	st := &Status{}
	Read(filepath.Join(run, "status.json"), st) // the alerts from before a restart
	st.State, st.Mode, st.Problem, st.Rules, st.Packets, st.Missed, st.Blocked = "rules", s.Mode, "", nil, 0, 0, 0
	st.Started = time.Now().UTC().Truncate(time.Second)
	if st.Alerts == nil {
		st.Alerts = []Alert{}
	}
	save := func() {
		if err := write(filepath.Join(run, "status.json"), st); err != nil {
			log.Print(err)
		}
	}
	wait := func(problem string) error {
		// thermo-netd restarts us when there is something new.
		st.Problem = problem
		save()
		log.Print(problem)
		signal.Ignore(syscall.SIGHUP)
		c := make(chan os.Signal, 1)
		signal.Notify(c, syscall.SIGTERM, syscall.SIGINT)
		<-c
		return nil
	}
	set, dir := Current(state)
	if set == nil {
		up := Update{}
		Read(filepath.Join(state, "update.json"), &up)
		problem := errNoRules.Error()
		if up.Problem != "" {
			problem += ": " + up.Problem
		}
		return wait(problem)
	}
	st.Rules, st.State = set, "starting"
	if s.Mode != "ips" && len(s.Devices) == 0 {
		return wait("there is no network to watch")
	}
	rules, conf := filepath.Join(state, "run.rules"), filepath.Join(run, "suricata.yaml")
	if err := Prepare(filepath.Join(dir, "all.rules"), rules, s); err != nil {
		return err
	}
	if err := os.WriteFile(conf, []byte(Config(s, rules, dir, run)), 0o640); err != nil {
		return err
	}
	sock := filepath.Join(run, "eve.sock")
	os.Remove(sock)
	eves, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: sock, Net: "unixgram"})
	if err != nil {
		return err
	}
	defer eves.Close()
	eves.SetReadBuffer(1 << 20)
	save()

	args := command(s, conf)
	c := exec.Command(args[0], args[1:]...)
	c.Env = environ()
	out, err := c.StdoutPipe()
	if err != nil {
		return err
	}
	c.Stderr = c.Stdout
	if err := c.Start(); err != nil {
		return err
	}
	var mu sync.Mutex
	dirty := false
	go func() { // Suricata's messages
		r := bufio.NewScanner(out)
		for r.Scan() {
			line := r.Text()
			fmt.Fprintln(os.Stderr, line)
			if strings.Contains(line, "Engine started") {
				mu.Lock()
				st.State, dirty = "on", true
				mu.Unlock()
			}
		}
		io.Copy(io.Discard, out)
	}()
	go func() { // its events
		b := make([]byte, 256<<10)
		for {
			n, err := eves.Read(b)
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if err != nil {
				continue
			}
			mu.Lock()
			if st.Take(b[:n], time.Now()) {
				dirty = true
			}
			mu.Unlock()
		}
	}()
	go func() { // at most every two seconds to the file
		for range time.Tick(2 * time.Second) {
			mu.Lock()
			if dirty {
				save()
				dirty = false
			}
			mu.Unlock()
		}
	}()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	stopping := make(chan bool, 1)
	go func() {
		for x := range sig {
			select {
			case stopping <- true:
			default:
			}
			c.Process.Signal(x)
		}
	}()
	err = c.Wait()
	mu.Lock()
	st.State = "starting"
	save()
	mu.Unlock()
	if len(stopping) > 0 {
		return nil
	}
	if err != nil {
		return fmt.Errorf("Suricata ended: %v", err)
	}
	return nil
}

// Load is for thermo-netd: what Suricata tells about itself, and how the
// last update of its rules went.
func Load() (*Status, *Update) {
	st, up := new(Status), new(Update)
	if !Read(filepath.Join(RunDir, "status.json"), st) {
		st = nil
	}
	Read(filepath.Join(StateDir, "update.json"), up)
	return st, up
}
