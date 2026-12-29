package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/netd"
	"github.com/comfuzio/thermopylae-os/internal/packages"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
	"github.com/comfuzio/thermopylae-os/internal/suricata"
)

func init() {
	packages.Start = func(unit string) error { return exec.Command("systemctl", "start", unit).Run() }
}

// servePackages answers what both the console and the web interface may ask.
func servePackages(d *netd.Daemon, op string, decode func(any) error) (any, error) {
	var arg string
	switch op {
	case "packages":
		return d.Packages(), nil
	case "tailscale-logout":
		return nil, d.TailscaleLogout()
	case "netbird-logout":
		return nil, d.NetBirdLogout()
	case "suricata-rules":
		return nil, d.SuricataRules()
	case "update":
		return d.Update(), nil
	case "cloud":
		return d.Cloud(), nil
	case "cloud-updates":
		var on bool
		if err := decode(&on); err != nil {
			return nil, err
		}
		return nil, d.CloudUpdates(on)
	case "queue-tests":
		return d.QueueTests(), nil
	case "queue-test":
		var a netd.QueueTestArgs
		if err := decode(&a); err != nil {
			return nil, err
		}
		return d.TestQueues(a)
	case "update-check":
		return nil, d.CheckUpdate()
	case "update-install":
		return nil, d.InstallUpdate()
	case "restart":
		return nil, d.RestartRouter()
	case "crowdsec-block":
		var q CrowdSecBlock
		if err := decode(&q); err != nil {
			return nil, err
		}
		return nil, d.CrowdSecBlock(q.Address, q.Hours)
	case "package-fetch", "package-wipe", "tailscale-login", "netbird-login", "crowdsec-unblock", "crowdsec-enroll":
		if err := decode(&arg); err != nil {
			return nil, err
		}
	}
	switch op {
	case "package-fetch":
		return nil, d.FetchPackage(arg)
	case "package-wipe":
		return nil, d.WipePackage(arg)
	case "tailscale-login":
		return nil, d.TailscaleLogin(arg)
	case "netbird-login":
		return nil, d.NetBirdLogin(arg)
	case "crowdsec-unblock":
		return nil, d.CrowdSecUnblock(arg)
	case "crowdsec-enroll":
		return nil, d.CrowdSecEnroll(arg)
	}
	return serveContainers(d, op, decode)
}

// CrowdSecBlock is an address or a network to block by hand, and for how long.
type CrowdSecBlock struct {
	Address string `json:"address"`
	Hours   int    `json:"hours"`
}

// ---- run by systemd, see the units thermo-package-*

func packageUnit(args []string) error {
	if len(args) != 2 || (packages.Find(args[1]) == nil && !slices.Contains([]string{"index", packages.System, packages.SystemInstall}, args[1])) {
		return errors.New("only systemd runs this")
	}
	name := args[1]
	switch args[0] {
	case "fetch":
		return packages.Fetch(name, os.Getenv("CACHE_DIRECTORY"), os.Getenv("RUNTIME_DIRECTORY"))
	case "accept":
		err := packages.Accept(name)
		if err != nil {
			packages.Report(name, packages.Progress{Busy: true, Error: err.Error()})
		} else if packages.Find(name) != nil {
			keepPackages(name)
		}
		return err
	case "install":
		if name == packages.System {
			return packages.InstallSystem(version)
		}
	case "tidy":
		if name == packages.System {
			packages.TidySystem(version)
			return nil
		}
	case "done":
		packages.Done(name, os.Getenv("SERVICE_RESULT") == "success")
		return nil
	case "check":
		return packages.Check(name, os.Stdout)
	case "wipe":
		if p := packages.Find(name); p != nil {
			return os.RemoveAll(p.State)
		}
	}
	return errors.New("only systemd runs this")
}

// keepPackages deletes old versions that no stored configuration names.
func keepPackages(name string) {
	first := disk.Confirmed()
	gens := append([]int{first}, disk.Older(first)...)
	if p, _ := disk.Pending(); p != nil {
		gens = append(gens, p.To, p.From)
	}
	var keep []string
	for _, g := range gens {
		if c, _, err := disk.Load(g); err == nil {
			keep = append(keep, c.Package(name))
		}
	}
	packages.Prune(name, keep...)
}

// ---- commands

func pkg(args []string) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	switch args[0] {
	case "list":
		return packageList()
	case "install":
		return packageInstall(args[1:])
	case "remove":
		return packageRemove(args[1:])
	case "wipe":
		if len(args) == 2 {
			if err := rpc.Call(rpc.Netd, "package-wipe", args[1], nil, time.Minute); err != nil {
				return rootHint(err)
			}
			fmt.Printf("The data of %s is deleted.\n", args[1])
			return nil
		}
	}
	return errors.New("usage: thermo package [list | install [-t SECONDS] NAME [FILE] | remove [-t SECONDS] NAME | wipe NAME]")
}

// fetched waits for a download that systemd runs.
func fetched(name string) error {
	if err := rpc.Call(rpc.Netd, "package-fetch", name, nil, time.Minute); err != nil {
		return rootHint(err)
	}
	shown := ""
	for {
		p := packages.Current(name)
		if p.Size > 0 {
			if s := fmt.Sprintf("%d of %d MB", p.Done>>20, p.Size>>20); s != shown {
				shown = s
				fmt.Printf("\r  %s ", s)
			}
		}
		if !p.Busy {
			if shown != "" {
				fmt.Println()
			}
			if p.Error != "" {
				return errors.New(p.Error)
			}
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func packageList() error {
	if os.Geteuid() != 0 {
		return rootHint(os.ErrPermission)
	}
	if err := fetched("index"); err != nil {
		fmt.Fprintf(os.Stderr, "no news from the update server: %v\n", err)
	}
	var s netd.PackagesStatus
	if err := rpc.Call(rpc.Netd, "packages", nil, &s, 30*time.Second); err != nil {
		return rootHint(err)
	}
	for _, p := range s.Packages {
		state := "not installed"
		switch {
		case p.Version != "" && p.Latest != "" && packages.Compare(p.Latest, p.Version) > 0:
			state = "installed, " + p.Version + ", update to " + p.Latest
		case p.Version != "":
			state = "installed, " + p.Version
		case p.Latest != "":
			state = "not installed, " + p.Latest + " available"
		}
		fmt.Printf("%s: %s\n  %s\n  Talks to: %s\n  Licence: %s. Download: %d MB. Memory: about %d MB, %d MB are free.\n",
			p.Name, state, p.About, p.Service, p.License, p.Size>>20, p.MemoryMB, s.FreeMB)
		if slices.Contains(p.Unsafe, p.Version) {
			fmt.Println("  WARNING: this version has a known security problem. Please update it.")
		}
		if p.Problem != "" {
			fmt.Println("  It does not run: " + p.Problem)
		}
		if p.Version == "" && p.Data {
			fmt.Printf("  Its data is still here. To delete it: thermo package wipe %s\n", p.Name)
		}
	}
	return nil
}

func packageInstall(args []string) error {
	f := flag.NewFlagSet("package install", flag.ContinueOnError)
	seconds := f.Int("t", 60, "seconds to confirm, 30 to 600")
	if err := f.Parse(args); err != nil {
		return err
	}
	name, version := f.Arg(0), ""
	if f.NArg() < 1 || f.NArg() > 2 || packages.Find(name) == nil {
		var names []string
		for _, p := range packages.Known {
			names = append(names, p.Name)
		}
		return fmt.Errorf("usage: thermo package install [-t SECONDS] NAME [FILE]; names: %s", strings.Join(names, ", "))
	}
	if os.Geteuid() != 0 {
		return rootHint(os.ErrPermission)
	}
	if f.NArg() == 2 {
		v, err := packages.Add(name, f.Arg(1))
		if err != nil {
			return err
		}
		version = v
	} else {
		if err := fetched(name); err != nil {
			return err
		}
		e := packages.Cached().Find(name)
		if e == nil {
			return fmt.Errorf("%s is not offered", name)
		}
		version = e.Version
	}
	index := packages.Cached()
	if index.IsUnsafe(name, version) {
		return fmt.Errorf("%s %s has a known security problem, so it is not installed", name, version)
	}
	c, _, err := disk.Load(disk.Confirmed())
	if err != nil {
		return errors.New("this router is not set up yet: run thermo setup")
	}
	newest := c.Package(name)
	if e := index.Find(name); e != nil && packages.Compare(e.Version, newest) > 0 {
		newest = e.Version
	}
	if newest != "" && packages.Compare(version, newest) < 0 {
		fmt.Printf("Note: %s is older than %s.\n", version, newest)
	}
	if c.Package(name) == version {
		fmt.Printf("%s %s is installed already.\n", name, version)
		return nil
	}
	old := c.Package(name)
	c.SetPackage(name, version)
	var gen int
	if err := rpc.Call(rpc.Netd, "prepare", c, &gen, slow); err != nil {
		return err
	}
	if err := commit(gen, *seconds); err != nil {
		return err
	}
	if old != "" { // it is set up already
		return nil
	}
	switch name {
	case "tailscale":
		fmt.Println("Then join your tailnet with: thermo tailscale login")
	case "netbird":
		fmt.Println("Then join your NetBird network with: thermo netbird login")
	case "zerotier":
		fmt.Println("Then add your ZeroTier networks under VPN in the web interface, or to \"zerotier\" in the configuration")
	case "zabbix":
		fmt.Println("Then name your Zabbix server under Settings, Packages in the web interface, or in \"zabbix\" in the configuration")
	case "beszel":
		fmt.Println("Then name your Beszel hub under Settings, Packages in the web interface, or in \"beszel\" in the configuration")
	}
	return nil
}

func packageRemove(args []string) error {
	seconds, name, err := timed("package remove", args)
	if err != nil {
		return err
	}
	c, _, err := disk.Load(disk.Confirmed())
	if err != nil {
		return rootHint(err)
	}
	if c.Package(name) == "" {
		return fmt.Errorf("%s is not installed", name)
	}
	for i, p := range c.Packages {
		if p.Name == name {
			c.Packages = slices.Delete(c.Packages, i, i+1)
			break
		}
	}
	switch name {
	case "tailscale":
		c.Tailscale = nil
	case "netbird":
		c.NetBird = nil
	case "zerotier":
		c.ZeroTier = nil
	case "crowdsec":
		c.CrowdSec = nil
	case "suricata":
		c.Suricata = nil
	case "zabbix":
		c.Zabbix = nil
	case "beszel":
		c.Beszel = nil
	}
	var gen int
	if err := rpc.Call(rpc.Netd, "prepare", c, &gen, slow); err != nil {
		return err
	}
	if err := commit(gen, seconds); err != nil {
		return err
	}
	fmt.Printf("Its data stays, in case you install it again. To delete it: thermo package wipe %s\n", name)
	return nil
}

func tailscale(args []string) error {
	usage := errors.New("usage: thermo tailscale login [-key FILE] | logout")
	if len(args) == 0 {
		return usage
	}
	switch args[0] {
	case "logout":
		if err := rpc.Call(rpc.Netd, "tailscale-logout", nil, nil, time.Minute); err != nil {
			return rootHint(err)
		}
		return nil
	case "login":
	default:
		return usage
	}
	f := flag.NewFlagSet("tailscale login", flag.ContinueOnError)
	file := f.String("key", "", "file with an auth key, or - for the keyboard")
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	var key []byte
	var err error
	switch *file {
	case "":
	case "-":
		key, err = io.ReadAll(io.LimitReader(os.Stdin, 4096))
	default:
		key, err = os.ReadFile(*file)
	}
	if err != nil {
		return err
	}
	if err := rpc.Call(rpc.Netd, "tailscale-login", string(key), nil, time.Minute); err != nil {
		return rootHint(err)
	}
	shown := ""
	for end := time.Now().Add(10 * time.Minute); time.Now().Before(end); time.Sleep(time.Second) {
		var s netd.Status
		if err := rpc.Call(rpc.Netd, "status", nil, &s, 30*time.Second); err != nil {
			return err
		}
		t := s.Tailscale
		switch {
		case t == nil:
			return errors.New("Tailscale does not run")
		case t.State == "up":
			fmt.Printf("Connected as %s, %s\n", t.Name, strings.Join(t.Address, " "))
			return nil
		case t.State == "approval":
			fmt.Println("Logged in. An administrator of the tailnet still has to approve this router.")
			return nil
		case t.LoginURL != "" && t.LoginURL != shown:
			shown = t.LoginURL
			fmt.Printf("Open this link and log in:\n\n  %s\n\n", shown)
		}
	}
	return errors.New("nobody logged in")
}

func crowdsecCommand(args []string) error {
	usage := errors.New("usage: thermo crowdsec block [-h HOURS] ADDRESS | unblock ADDRESS | enroll KEY")
	if len(args) == 0 {
		return usage
	}
	var err error
	switch args[0] {
	case "block":
		f := flag.NewFlagSet("block", flag.ContinueOnError)
		hours := f.Int("h", 4, "how many hours")
		if f.Parse(args[1:]) != nil || f.NArg() != 1 {
			return usage
		}
		err = rpc.Call(rpc.Netd, "crowdsec-block", CrowdSecBlock{f.Arg(0), *hours}, nil, time.Minute)
	case "unblock", "enroll":
		if len(args) != 2 {
			return usage
		}
		err = rpc.Call(rpc.Netd, "crowdsec-"+args[0], args[1], nil, 3*time.Minute)
	default:
		return usage
	}
	if err != nil {
		return rootHint(err)
	}
	fmt.Println(map[string]string{"block": "Blocked.", "unblock": "No longer blocked.", "enroll": "The router joined the CrowdSec console. Accept it there."}[args[0]])
	return nil
}

func netbird(args []string) error {
	usage := errors.New("usage: thermo netbird login [-key FILE] | logout")
	if len(args) == 0 {
		return usage
	}
	switch args[0] {
	case "logout":
		if err := rpc.Call(rpc.Netd, "netbird-logout", nil, nil, time.Minute); err != nil {
			return rootHint(err)
		}
		return nil
	case "login":
	default:
		return usage
	}
	f := flag.NewFlagSet("netbird login", flag.ContinueOnError)
	file := f.String("key", "", "file with a setup key, or - for the keyboard")
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	var key []byte
	var err error
	switch *file {
	case "":
	case "-":
		key, err = io.ReadAll(io.LimitReader(os.Stdin, 4096))
	default:
		key, err = os.ReadFile(*file)
	}
	if err != nil {
		return err
	}
	if err := rpc.Call(rpc.Netd, "netbird-login", string(key), nil, 2*time.Minute); err != nil {
		return rootHint(err)
	}
	shown := ""
	for end := time.Now().Add(15 * time.Minute); time.Now().Before(end); time.Sleep(time.Second) {
		var s netd.Status
		if err := rpc.Call(rpc.Netd, "status", nil, &s, 30*time.Second); err != nil {
			return err
		}
		b := s.NetBird
		switch {
		case b == nil:
			return errors.New("NetBird does not run")
		case b.State == "stopped":
			return errors.New("NetBird was stopped: " + b.Problem)
		case b.State == "up":
			fmt.Printf("Connected as %s, %s\n", b.Name, b.Address)
			return nil
		case b.LoginURL != "" && b.LoginURL != shown:
			shown = b.LoginURL
			fmt.Printf("Open this link and log in:\n\n  %s\n\n", shown)
		}
	}
	return errors.New("nobody logged in")
}

// suricataRules starts the update of Suricata's rules and waits for it. With a
// file, the update takes that instead of the download.
func suricataRules(args []string) error {
	if len(args) > 1 {
		return errors.New("usage: thermo suricata-rules [FILE]")
	}
	before := suricata.Update{}
	suricata.Read(suricata.StateDir+"/update.json", &before)
	if len(args) == 1 {
		b, err := os.ReadFile(args[0])
		if err != nil {
			return err
		}
		u, err := user.Lookup("thermo-suricata")
		if err != nil {
			return errors.New("Suricata is not installed")
		}
		uid, _ := strconv.Atoi(u.Uid)
		gid, _ := strconv.Atoi(u.Gid)
		tmp := suricata.Import + ".new"
		// The folder belongs to Suricata's user, so root must not follow a link there.
		os.Remove(tmp)
		f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return rootHint(err)
		}
		_, err = f.Write(b)
		if err := errors.Join(err, f.Chown(uid, gid), f.Close(), os.Rename(tmp, suricata.Import)); err != nil {
			os.Remove(tmp)
			return err
		}
	}
	fmt.Println("Getting the rules, and checking that Suricata reads them. This takes a minute or two.")
	// If an update ran already, systemctl waits for it, and the file is taken by the next.
	for range 2 {
		if out, err := exec.Command("systemctl", "start", suricata.RulesUnit).CombinedOutput(); err != nil {
			return fmt.Errorf("%s", strings.TrimSpace(string(out)))
		}
		if _, err := os.Stat(suricata.Import); err != nil {
			break
		}
	}
	var u suricata.Update
	if !suricata.Read(suricata.StateDir+"/update.json", &u) || !u.Checked.After(before.Checked) {
		return errors.New("the update did not run")
	}
	if u.Problem != "" {
		return fmt.Errorf("%s; Suricata goes on with the rules it has", u.Problem)
	}
	if c := u.Current; c != nil {
		fmt.Printf("Suricata has %d rules, of %s (ET Open version %s). It restarts with them in a few seconds.\n", c.Rules, c.Date.Local().Format("2006-01-02 15:04"), c.Version)
	}
	return nil
}
