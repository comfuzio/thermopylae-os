// Command thermo is every thermopylae-os daemon and the admin command in one
// program. SPDX-License-Identifier: AGPL-3.0-or-later
package main

import (
	"bufio"
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"maps"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/backup"
	"github.com/comfuzio/thermopylae-os/internal/capture"
	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/crowdsec"
	"github.com/comfuzio/thermopylae-os/internal/dhcp"
	"github.com/comfuzio/thermopylae-os/internal/guard"
	"github.com/comfuzio/thermopylae-os/internal/lists"
	"github.com/comfuzio/thermopylae-os/internal/netd"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
	"github.com/comfuzio/thermopylae-os/internal/speed"
	"github.com/comfuzio/thermopylae-os/internal/store"
	"github.com/comfuzio/thermopylae-os/internal/suricata"
	"github.com/comfuzio/thermopylae-os/internal/terminal"
	"github.com/comfuzio/thermopylae-os/internal/tftp"
	"github.com/comfuzio/thermopylae-os/internal/tools"
	"github.com/comfuzio/thermopylae-os/internal/tv"
)

var (
	version = "dev"
	disk    = store.Store{Dir: "/var/lib/thermopylae"}
)

const slow = 3 * time.Minute // applying waits for the kernel and for systemd

const usage = `thermo: manage this router

  thermo setup                  first setup, with questions
  thermo ssh-key [-user NAME]   who may log in over SSH
  thermo ssh-key add github:NAME
                                let someone in with their public keys, from GitHub,
                                codeberg:NAME, or a pasted key
  thermo status [-json]         ports, internet connections, pending change
  thermo show [-secrets] [N]    print configuration N (default: the running one)
  thermo check FILE             check a configuration without using it
  thermo apply [-t SECONDS] FILE
                                use a configuration; it is undone unless confirmed
  thermo confirm                keep the change
  thermo rollback               undo the change now
  thermo restore [-t SECONDS] N go back to configuration N; needs confirming too
  thermo history                past changes
  thermo alerts [-json]         alert channels and the latest alerts
  thermo alerts test CHANNEL    send a test message to one channel
  thermo export FILE            save the settings, with their passwords and keys,
                                in a file encrypted with a password you choose
  thermo import [-t SECONDS] FILE
                                put the settings of such a file on this router;
                                needs confirming
  thermo report [-all] [FILE]   what helps others to find a fault, without passwords
                                and keys; names and addresses only with -all
  thermo vpn import [-for NETWORK] [-via WAN] NAME FILE
                                add a WireGuard provider file (- reads the keyboard);
                                with -for, that network uses nothing but the VPN
  thermo vpn peer SERVER NAME   the WireGuard file of a device of a server
  thermo package                optional programs, installed or not
  thermo package install [-t SECONDS] NAME [FILE]
                                install or update one, from our server or a file;
                                needs confirming
  thermo package remove [-t SECONDS] NAME
                                remove one, and keep its data; needs confirming
  thermo package wipe NAME      delete the data of a removed one
  thermo tailscale login [-key FILE]
                                join a tailnet, with a link or an auth key
  thermo tailscale logout
  thermo netbird login [-key FILE]
                                join a NetBird network, with a link or a setup key
  thermo netbird logout
  thermo crowdsec block [-h HOURS] ADDRESS
                                block an address or a network by hand (4 hours)
  thermo crowdsec unblock ADDRESS
                                end its block now; who tries again is blocked again
  thermo crowdsec enroll KEY    join the CrowdSec console, with a key from there
  thermo suricata-rules [FILE]  look for new rules for Suricata now, or take them
                                from a file: emerging.rules.tar.gz of ET Open
  thermo lists                  premade address lists for port forwards
  thermo etc diff [PATH]        what you changed in /etc, compared with the image
  thermo etc reset PATH...      at the next start, use the image's version again
  thermo dns                    DNS blocking: lists, what devices asked, what was blocked
  thermo dns pause MINUTES|off  turn blocking off for a while, or on again
  thermo dns update             download the block lists again now
  thermo countries              which countries are refused, and who was
  thermo countries find ADDRESS in which country an address is
  thermo countries update [FILE]
                                look for new data now, or take it from a file:
                                dbip-country-lite of DB-IP
  thermo tv                     which TV channels your networks watch
  thermo zabbix                 the name and the key for your Zabbix server
  thermo tftp                   files for IP phones and other devices, and who asked
  thermo tftp on [MINUTES]|off  give them out for an hour, some minutes, or with 0
                                until you turn it off
  thermo container              the containers on this router, and how they are
  thermo container restart|update|logs NAME
  thermo container unifi NAME   the newest UniFi Network in UniFi OS Server
                                start one again, look for a newer image, or show
                                what it wrote
  thermo compose [-network NAME] FILE
                                print the containers of a compose file, for the
                                configuration
  thermo disk                   the disks in this router
  thermo disk prepare PATH NAME ERASE a disk, and make it ready for the data of
                                containers
  thermo cache                  the game cache: whether it works, and what it saved
  thermo preload                games that are loaded into the cache ahead
  thermo preload choose SERVICE log in to steam or epicgames and choose games
  thermo preload start|stop|forget SERVICE
                                load now, stop, or delete the login
  thermo queues                 the last tests of the delay under load
  thermo queues test [-server URL] WAN
                                measure the delay without and under load, about
                                25 seconds; it loads the line from a speed test server
  thermo service                the parts of the router, and how they are
  thermo service start|stop|restart NAME
                                one that is stopped stays so until you start it,
                                change a setting it needs, or restart the router
  thermo statistics clear       forget the load, traffic, latency and DNS counts so far
  thermo emergency on [-keep ADDRESS | -console]
                                the router is under attack: cut every connection
                                at once, except yours, until you end it
  thermo emergency off          work as configured again
  thermo update                 look for a new version of the system
  thermo update install         install it; it starts at the next restart
  thermo restart                restart the router
  thermo cloud                  the link to the thermopylae-os cloud, which is optional
  thermo cloud link [-no-updates] CODE
                                link this router, with a code from the cloud
  thermo cloud unlink
  thermo cloud updates on|off   whether the cloud may start updates
  thermo version
`

func main() {
	log.SetFlags(0) // the journal adds the time
	args := os.Args[1:]
	if len(args) == 0 {
		fmt.Print(usage)
		os.Exit(2)
	}
	cmds := map[string]func([]string) error{
		"netd": runNetd, "guard": runGuard, "alertd": runAlerts, "alerts": showAlerts, "dhcp-event": dhcpEvent, "dhcp6-event": dhcp6Event, "ppp-event": pppEvent, "health": health,
		"lists-update": listsUpdate, "lists": showLists, "dns": dnsCommand, "dns-ended": func([]string) error { return netd.DNSEnded(os.Getenv("SERVICE_RESULT")) }, "blocklists-update": blocklistsUpdate, "countries": countriesCommand, "countries-update": countriesUpdate, "vpn": vpn, "etc": etc, "tftp": tftpCommand, "zabbix": zabbixCommand, "tftp-run": func([]string) error { return tftp.Run() }, "tv": showTV, "tv-run": runTV, "capture-run": func([]string) error { return capture.Run() },
		"dhcp-prepare": func([]string) error { return dhcp.Run() },
		"tools-run":    func([]string) error { return tools.Run() }, "speed-run": func([]string) error { return speed.Run() },
		"package": pkg, "package-unit": packageUnit, "tailscale": tailscale, "netbird": netbird, "crowdsec": crowdsecCommand,
		"crowdsec-run": func([]string) error { return crowdsec.Run() },
		"suricata-run": func([]string) error { return suricata.Run() }, "suricata-rules-run": func([]string) error { return suricata.RunRules() },
		"suricata-rules": suricataRules,
		"container":      containerCommand, "container-run": containerRun, "container-update-run": containerUpdateRun, "container-setup": containerSetup, "unifi-network-run": unifiNetworkRun, "unifi-version-run": unifiVersionRun, "compose": composeCommand,
		"disk": diskCommand, "disk-mount": oneName(netd.MountDisk), "disk-unmount": oneName(netd.UnmountDisk), "disk-prepare-run": func([]string) error { return netd.RunPrepare() },
		"cache": cacheCommand, "preload": preloadCommand, "preload-run": preloadRun, "cache-trim": func([]string) error { return netd.TrimCacheLogs() },
		"update": update, "queues": queues, "service": serviceCommand, "statistics": statisticsCommand, "emergency": emergencyCommand, "restart": restart, "cloud": cloudCommand, "cloud-run": runCloud, "assistant-run": runAssistant,
		"api": runAPI, "auth": auth, "terminal-run": runTerminal,
		"setup": setup, "login-screen": loginScreen, "ssh-key": sshKeys, "status": status, "show": show, "check": check, "apply": apply,
		"confirm": confirm, "rollback": rollback, "restore": restore, "history": history,
		"export": exportSettings, "import": importSettings, "report": makeReport,
		"version": func([]string) error { fmt.Println(version); return nil },
		"help":    func([]string) error { fmt.Print(usage); return nil },
	}
	f := cmds[args[0]]
	if f == nil {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err := f(args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "thermo:", err)
		os.Exit(1)
	}
}

// ---- daemons

func ready() {
	if c, err := net.Dial("unixgram", os.Getenv("NOTIFY_SOCKET")); err == nil {
		c.Write([]byte("READY=1"))
		c.Close()
	}
}

type leaseEvent struct {
	Port  string     `json:"port"`
	Lease netd.Lease `json:"lease"`
}

type pppReport struct {
	Port string `json:"port"`
	Exit string `json:"exit"` // how pppd ended, or empty
}

func runNetd([]string) error {
	d := netd.New(disk)
	if err := terminal.System.NewKey(); err != nil {
		log.Printf("no terminal in the web interface: %v", err)
	}
	l, err := rpc.Listen(rpc.Netd)
	if err != nil {
		return err
	}
	d.OpenPings()
	go d.ServeDNSTap()
	d.Boot()
	d.Updates()
	d.Console()
	// In order, and without keeping the DHCP or PPPoE client waiting: we may be
	// waiting for it.
	events := make(chan func() error, 64)
	go func() {
		for e := range events {
			if err := e(); err != nil {
				log.Print(err)
			}
		}
	}()
	go func() {
		for range time.Tick(5 * time.Second) {
			d.Reconcile()
			d.Updates()
			d.Console()
		}
	}()
	go func() { // apart from the others: it waits for an answer of the cache
		for range time.Tick(5 * time.Second) {
			d.WatchCache()
			d.WatchDisks()
			d.WatchPreload()
		}
	}()
	go func() { // apart from the others: a controller that starts lets it wait
		for range time.Tick(10 * time.Second) {
			d.WatchControllers()
		}
	}()
	go func() { // apart from the others: making a disk ready takes a while
		for range time.Tick(5 * time.Second) {
			d.WatchNewDisks()
		}
	}()
	d.Measure()
	go netd.TidyCaptures()
	go d.WatchMoves()
	go netd.TidyTools()
	ready()
	serve := func(op string, decode func(any) error) (any, error) {
		switch op {
		case "status":
			return d.Status()
		case "check", "prepare":
			var raw json.RawMessage
			if err := decode(&raw); err != nil {
				return nil, err
			}
			c, err := d.Check(raw)
			if err != nil || op == "check" {
				return 0, err
			}
			return d.Store.Write(c)
		case "apply":
			var gen int
			if err := decode(&gen); err != nil {
				return nil, err
			}
			return nil, d.Apply(gen)
		case "dhcp":
			var e leaseEvent
			if err := decode(&e); err != nil {
				return nil, err
			}
			events <- func() error { return d.DHCP(e.Port, e.Lease) }
			return nil, nil
		case "dhcp6":
			var e netd.Event6
			if err := decode(&e); err != nil {
				return nil, err
			}
			events <- func() error { return d.DHCP6(e) }
			return nil, nil
		case "peer-file":
			var q netd.PeerName
			if err := decode(&q); err != nil {
				return nil, err
			}
			return d.PeerFile(q.Server, q.Peer)
		case "statistics-clear":
			return nil, d.ClearStatistics()
		case "emergency":
			var w netd.EmergencyWish
			if err := decode(&w); err != nil {
				return nil, err
			}
			return nil, d.Emergency(w)
		case "services":
			return d.Services(), nil
		case "service":
			var w netd.ServiceWish
			if err := decode(&w); err != nil {
				return nil, err
			}
			return nil, d.Service(w)
		case "dns":
			return d.DNS(), nil
		case "dns-pause":
			var minutes int
			if err := decode(&minutes); err != nil {
				return nil, err
			}
			return nil, d.Pause(minutes)
		case "dns-update":
			return nil, d.UpdateLists()
		case "countries":
			return d.Countries(), nil
		case "subnets":
			return d.Subnets(), nil
		case "country":
			var address string
			if err := decode(&address); err != nil {
				return nil, err
			}
			return d.Country(address)
		case "countries-update":
			return nil, d.UpdateCountries()
		case "speed-server":
			return d.SpeedServer(), nil
		case "speed-server-set":
			var w netd.SpeedWish
			if err := decode(&w); err != nil {
				return nil, err
			}
			return nil, d.SetSpeedServer(w)
		case "tftp":
			return d.TFTP(), nil
		case "dhcp-clear":
			var w netd.DHCPWish
			if err := decode(&w); err != nil {
				return nil, err
			}
			return d.ClearDHCP(w)
		case "tftp-set":
			var w netd.TFTPWish
			if err := decode(&w); err != nil {
				return nil, err
			}
			return nil, d.SetTFTP(w)
		case "ppp":
			var e pppReport
			if err := decode(&e); err != nil {
				return nil, err
			}
			events <- func() error { return d.PPP(e.Port, e.Exit) }
			return nil, nil
		case "terminal":
			var user string
			if err := decode(&user); err != nil {
				return nil, err
			}
			return nil, d.Terminal(user)
		}
		return servePackages(d, op, decode)
	}
	rpc.ServeAPI(rpc.NetdView, func(op string, decode func(any) error) (any, error) {
		if op != "status" {
			return nil, fmt.Errorf("only the status can be read here")
		}
		s, err := d.Status()
		if err != nil {
			return nil, err
		}
		return s.WithoutSecrets(), nil
	})
	rpc.ServeAPI(rpc.NetdAPI, func(op string, decode func(any) error) (any, error) {
		switch op {
		case "status", "check", "prepare", "peer-file", "services", "service", "statistics-clear", "emergency", "dns", "dns-pause", "dns-update", "countries", "country", "countries-update", "subnets", "tftp", "tftp-set", "speed-server", "speed-server-set", "dhcp-clear":
			return serve(op, decode)
		case "config":
			var gen int
			if err := decode(&gen); err != nil {
				return nil, err
			}
			return d.Configuration(gen)
		case "lists":
			return d.Lists(), nil
		case "load":
			var hours int
			if err := decode(&hours); err != nil {
				return nil, err
			}
			return d.Load(hours)
		case "usage":
			var hours int
			if err := decode(&hours); err != nil {
				return nil, err
			}
			return d.Usage(hours)
		case "vpn-devices":
			return d.VPNDevices(), nil
		case "export", "open":
			var q netd.SettingsRequest
			if err := decode(&q); err != nil {
				return nil, err
			}
			if op == "export" {
				f, err := netd.Export(d.Store, q.Password)
				return string(f), err
			}
			return netd.OpenSettings([]byte(q.File), q.Password)
		case "outside":
			var wan string
			if err := decode(&wan); err != nil {
				return nil, err
			}
			return d.Outside(wan)
		case "queue-test":
			var a netd.QueueTestArgs
			if err := decode(&a); err != nil {
				return nil, err
			}
			a.Server = "" // only root chooses what this process connects to
			return d.TestQueues(a)
		case "ping":
			var span string
			if err := decode(&span); err != nil {
				return nil, err
			}
			return d.PingHistory(span)
		case "events":
			var after int64
			if err := decode(&after); err != nil {
				return nil, err
			}
			return d.Events(after), nil
		case "captures":
			return d.Captures(), nil
		case "capture":
			var w capture.Wish
			if err := decode(&w); err != nil {
				return nil, err
			}
			return nil, d.Capture(w)
		case "capture-stop":
			return nil, d.StopCapture()
		case "capture-delete":
			var id string
			if err := decode(&id); err != nil {
				return nil, err
			}
			return nil, d.DeleteCapture(id)
		case "tools":
			return d.Tools(), nil
		case "tool":
			var w tools.Wish
			if err := decode(&w); err != nil {
				return nil, err
			}
			return nil, d.Tool(w)
		case "tool-stop":
			return nil, d.StopTool()
		case "report":
			var hide bool
			if err := decode(&hide); err != nil {
				return nil, err
			}
			return netd.MakeReport(d.Store, d.Status, hide)
		}
		return servePackages(d, op, decode)
	})
	rpc.ServeAPI(rpc.NetdCloud, serveCloud(d))
	return rpc.Serve(l, serve)
}

// dataplane reaches thermo-netd on behalf of the guard.
type dataplane struct{}

func (dataplane) Apply(gen int) error { return rpc.Call(rpc.Netd, "apply", gen, nil, slow) }

func (dataplane) Running() (int, error) {
	var s netd.Status
	err := rpc.Call(rpc.Netd, "status", nil, &s, 30*time.Second)
	return s.Gen, err
}

func (dataplane) Restart() error {
	return exec.Command("systemctl", "restart", "thermo-netd.service").Run()
}

func runGuard([]string) error {
	id, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return err
	}
	g := &guard.Guard{Store: disk, Net: dataplane{}, Uptime: guard.SystemUptime, BootID: strings.TrimSpace(string(id))}
	g.Resume()
	l, err := rpc.Listen(rpc.Guard)
	if err != nil {
		return err
	}
	ready()
	serve := func(op string, decode func(any) error) (any, error) {
		switch op {
		case "commit":
			var a guard.Request
			if err := decode(&a); err != nil {
				return nil, err
			}
			return g.Commit(a)
		case "confirm":
			var nonce string
			if err := decode(&nonce); err != nil {
				return nil, err
			}
			return g.Confirm(nonce)
		case "revert":
			return nil, g.Revert()
		case "status":
			return g.Status()
		}
		return nil, fmt.Errorf("unknown operation %q", op)
	}
	rpc.ServeAPI(rpc.GuardView, func(op string, decode func(any) error) (any, error) {
		if op != "status" {
			return nil, fmt.Errorf("only the status can be read here")
		}
		s, err := g.Status()
		if s.Pending != nil {
			s.Pending.Nonce = "" // only its author knows it
		}
		return s, err
	})
	rpc.ServeAPI(rpc.GuardAPI, func(op string, decode func(any) error) (any, error) {
		switch op {
		case "commit", "revert":
			return serve(op, decode)
		case "confirm":
			var nonce string
			if err := decode(&nonce); err != nil {
				return nil, err
			}
			if nonce == "" { // would mean the console
				return nil, errors.New("the nonce of the change is needed")
			}
			return g.Confirm(nonce)
		case "status":
			s, err := g.Status()
			if s.Pending != nil {
				s.Pending.Nonce = "" // only its author knows it
			}
			return s, err
		case "history":
			h := disk.History()
			slices.Reverse(h)
			return append([]store.Event{}, h[:min(len(h), 100)]...), nil
		}
		return nil, fmt.Errorf("unknown operation %q", op)
	})
	return rpc.Serve(l, serve)
}

// dhcpEvent is called by dhcpcd for each change on a WAN.
func dhcpEvent([]string) error {
	e := leaseEvent{Port: os.Getenv("interface")}
	switch os.Getenv("reason") {
	case "BOUND", "RENEW", "REBIND", "REBOOT", "INFORM":
		var err error
		if e.Lease.Address, err = netip.ParsePrefix(os.Getenv("new_ip_address") + "/" + os.Getenv("new_subnet_cidr")); err != nil {
			return err
		}
		gw, _, _ := strings.Cut(os.Getenv("new_routers"), " ")
		gw, e.Lease.Routes = netd.ClasslessRoutes(gw, os.Getenv("new_classless_static_routes"), os.Getenv("new_ms_classless_static_routes"))
		e.Lease.DNS = os.Getenv("new_domain_name_servers")
		if e.Lease.Gateway, err = netip.ParseAddr(gw); err != nil {
			return fmt.Errorf("the provider sent no gateway: %w", err)
		}
	case "EXPIRE", "NAK", "FAIL", "NOCARRIER", "TIMEOUT":
	default: // STOP comes from us, the others do not matter
		return nil
	}
	// dhcpcd tells each change once. While the daemon restarts, wait for it, or
	// the news would be lost until the next renewal.
	for try := 0; ; try++ {
		err := rpc.Call(rpc.Netd, "dhcp", e, nil, 10*time.Second)
		if away := new(net.OpError); !errors.As(err, &away) || away.Op != "dial" || try == 20 {
			return err
		}
		time.Sleep(time.Second)
	}
}

// dhcp6Event is called by the IPv6 client of a WAN, dhcpcd -6, for router
// advertisements and for DHCPv6.
func dhcp6Event([]string) error {
	env := os.Getenv
	e := netd.Event6{Dev: env("interface")}
	switch env("reason") {
	case "ROUTERADVERT":
		e.What = "ra"
		gw, err := netip.ParseAddr(env("nd1_from"))
		if err != nil || env("nd1_lifetime") == "0" { // the router no longer routes
			e.Lost = true
			break
		}
		e.Gateway = gw
		if a, err := netip.ParsePrefix(env("nd1_addr1")); err == nil {
			e.Address = a
		}
	case "BOUND6", "RENEW6", "REBIND6", "REBOOT6":
		e.What = "dhcp6"
		e.Prefix, e.Valid, e.Preferred = delegated(env)
		e.Lost = !e.Prefix.IsValid() // an address, but no prefix
		if a, err := netip.ParseAddr(env("new_dhcp6_ia_na1_ia_addr1")); err == nil {
			e.Address = netip.PrefixFrom(a, 128)
		}
	case "EXPIRE6", "RELEASE6", "STOP6":
		e.What, e.Lost = "dhcp6", true
	case "NOCARRIER", "DEPARTED", "STOPPED":
		e.What = "down"
	default:
		return nil
	}
	return rpc.Call(rpc.Netd, "dhcp6", e, nil, 10*time.Second)
}

// delegated reads the prefix from what dhcpcd reports. A provider takes a prefix
// back by sending it once more with a valid lifetime of 0, and may send the new
// one next to it: the first prefix that is still valid counts.
func delegated(env func(string) string) (p netip.Prefix, valid, preferred int) {
	for i := 1; ; i++ {
		name := fmt.Sprintf("new_dhcp6_ia_pd1_prefix%d", i)
		if env(name) == "" {
			return netip.Prefix{}, 0, 0
		}
		a, err1 := netip.ParseAddr(env(name))
		bits, err2 := strconv.Atoi(env(name + "_length"))
		valid, _ = strconv.Atoi(env(name + "_vltime"))
		if err1 != nil || err2 != nil || !a.Is6() || valid <= 0 {
			continue
		}
		preferred, _ = strconv.Atoi(env(name + "_pltime"))
		return netip.PrefixFrom(a, bits), valid, preferred
	}
}

// pppEvent is called by pppd when a connection comes up or goes down, and by
// systemd after pppd ended.
func pppEvent(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: thermo ppp-event PORT")
	}
	return rpc.Call(rpc.Netd, "ppp", pppReport{args[0], os.Getenv("EXIT_STATUS")}, nil, 10*time.Second)
}

// listsUpdate refreshes the premade lists this router uses, or the given ones.
func listsUpdate(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: thermo lists-update DIR [NAME...]")
	}
	names := args[1:]
	if len(names) == 0 {
		b, err := os.ReadFile("/run/thermopylae/lists")
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		names = strings.Fields(string(b))
	}
	var errs []error
	for _, n := range names {
		if p := lists.Find(n); p != nil {
			errs = append(errs, lists.Update(args[0], *p))
		}
	}
	return errors.Join(errs...)
}

// health fails if this OS version could not run the confirmed configuration.
func health([]string) error {
	var s netd.Status
	if err := rpc.Call(rpc.Netd, "status", nil, &s, 30*time.Second); err != nil {
		return err
	}
	if s.Mode != "normal" && s.Mode != "factory" {
		return fmt.Errorf("the configuration is not running, mode is %s", s.Mode)
	}
	if err := rpc.Call(rpc.Guard, "status", nil, nil, 10*time.Second); err != nil {
		return err
	}
	return apiHealth()
}

// ---- commands

func status(args []string) error {
	var s struct {
		netd.Status
		Pending *store.Pending `json:"pending"`
		Left    float64        `json:"left"`
	}
	// Without root, through the sockets for the group thermo-view.
	netdSock, guardSock := rpc.Netd, rpc.Guard
	if os.Geteuid() != 0 {
		netdSock, guardSock = rpc.NetdView, rpc.GuardView
	}
	if err := rpc.Call(netdSock, "status", nil, &s.Status, 30*time.Second); err != nil {
		return viewHint(err)
	}
	var g guard.Status
	if err := rpc.Call(guardSock, "status", nil, &g, 10*time.Second); err != nil {
		return viewHint(err)
	}
	s.Pending, s.Left = g.Pending, g.Left
	if len(args) > 0 && args[0] == "-json" {
		return json.NewEncoder(os.Stdout).Encode(s)
	}
	fmt.Printf("Configuration %d (%s)\n", s.Gen, s.Mode)
	if e := s.Emergency; e != nil {
		who := "nobody"
		if e.Keeps.IsValid() {
			who = "only " + e.Keeps.String()
		}
		fmt.Printf("EMERGENCY since %s: %s stays connected. End it with: thermo emergency off\n", e.Since.Local().Format("15:04, 2 January"), who)
	}
	if s.Pending != nil {
		fmt.Printf("NOT CONFIRMED: goes back to %d in %.0f s. Keep it with: thermo confirm\n", s.Pending.From, s.Left)
	}
	if u := s.System; u != nil {
		printSupport(*u, false)
		if u.Failed != "" {
			fmt.Printf("Version %s of the system did not start, so %s runs again\n", u.Failed, u.Version)
		}
		if u.Ready != "" {
			fmt.Printf("Version %s of the system is installed and starts with: thermo restart\n", u.Ready)
		} else if u.Update != "" {
			fmt.Printf("Version %s of the system is available: thermo update\n", u.Update)
		}
	}
	fmt.Println("\nPorts")
	for _, p := range s.Ports {
		role := p.Role
		if role == "" {
			role = "not configured"
		}
		fmt.Printf("  %-12s %-18s %-15s %s\n", p.Name, p.MAC, role, strings.ToLower(p.State))
		if p.Loop != nil {
			fmt.Printf("  %-12s makes a loop with %s, blocked here: %s\n", "", p.Loop.With, strings.Join(p.Loop.Networks, ", "))
		}
	}
	for i, w := range s.WANs {
		if i == 0 {
			fmt.Println("\nInternet")
		}
		state := "down"
		if w.Up {
			state = "up"
		}
		if w.Address == "" {
			w.Address = "no address"
		}
		if w.Problem != "" {
			state += ": " + w.Problem
		}
		fmt.Printf("  %-12s %-18s %s\n", w.Name, w.Address, state)
		if w.Address6 != "" || w.Prefix6 != "" {
			fmt.Printf("  %-12s IPv6 %s, prefix %s\n", "", cmp.Or(w.Address6, "no address"), cmp.Or(w.Prefix6, "none"))
		}
	}
	shown := false
	for _, n := range s.Networks {
		if n.NoIPv6 == "IPv6 is off for this network" || (len(n.IPv6) == 0 && n.NoIPv6 == "") {
			continue
		}
		if !shown {
			fmt.Println("\nIPv6 in the networks")
			shown = true
		}
		if len(n.IPv6) > 0 {
			fmt.Printf("  %-12s %s\n", n.Name, strings.Join(n.IPv6, ", "))
		} else if n.NoIPv6 == "the provider gave an address but no prefix" {
			fmt.Printf("  %-12s none: %s. If this router is behind another router, turn on prefix delegation (DHCPv6-PD) there.\n", n.Name, n.NoIPv6)
		} else {
			fmt.Printf("  %-12s none: %s\n", n.Name, n.NoIPv6)
		}
	}
	if t := s.Tailscale; t != nil {
		fmt.Println("\nTailscale")
		switch t.State {
		case "up":
			fmt.Printf("  up, as %s, %s, other devices online: %d\n", t.Name, strings.Join(t.Address, " "), t.Devices)
		case "login":
			fmt.Println("  not logged in: thermo tailscale login")
		case "approval":
			fmt.Println("  waiting until an administrator of the tailnet approves this router")
		default:
			fmt.Println("  " + t.State)
		}
		if t.Health != "" {
			fmt.Println("  " + t.Health)
		}
		if t.Problem != "" {
			fmt.Println("  " + t.Problem)
		}
	}
	if b := s.NetBird; b != nil {
		fmt.Println("\nNetBird")
		switch b.State {
		case "up":
			fmt.Printf("  up, as %s, %s, other peers connected: %d\n", b.Name, b.Address, b.Devices)
		case "login":
			fmt.Println("  not logged in: thermo netbird login")
		case "stopped":
			fmt.Println("  stopped: " + b.Problem)
		default:
			fmt.Println("  " + b.State)
		}
		if b.Problem != "" && b.State != "stopped" {
			fmt.Println("  " + b.Problem)
		}
	}
	if z := s.ZeroTier; z != nil {
		fmt.Println("\nZeroTier")
		if z.Node != "" {
			fmt.Printf("  node ID %s: approve this in the controller of each network\n", z.Node)
		}
		if z.State != "up" {
			fmt.Println("  " + z.State)
		}
		for _, n := range z.Networks {
			line := map[string]string{"up": "up, as " + n.Address, "approval": "waiting until its controller approves this router", "joining": "joining", "left": "left"}[n.State]
			fmt.Printf("  %s (%s): %s\n", n.Name, n.ID, line)
			if n.Problem != "" {
				fmt.Println("    " + n.Problem)
			}
		}
	}
	if x := s.Containers; x != nil && len(x.List) > 0 {
		fmt.Println("\nContainers")
		for _, c := range x.List {
			fmt.Printf("  %-16s %-9s %4d MB", c.Name, c.State, c.Memory>>20)
			if c.Restarts > 0 {
				fmt.Printf(", restarted %d times", c.Restarts)
			}
			fmt.Println()
		}
	}
	if g := s.CrowdSec; g != nil {
		fmt.Println("\nCrowdSec")
		if g.State != "on" {
			fmt.Println("  starting")
		}
		if g.Problem != "" {
			fmt.Println("  " + g.Problem)
		}
		fmt.Printf("  blocked: %d noticed by this router, %d from the shared list; refused packets: %d\n", len(g.Noticed), g.Community, g.Refused)
		for _, b := range g.Noticed[:min(len(g.Noticed), 10)] {
			by := ""
			if b.Reason == crowdsec.Manual {
				by = ", by hand"
			}
			fmt.Printf("  %-40s until %s%s\n", b.Address, b.Until.Local().Format("Jan 2 15:04"), by)
		}
		if g.Console != "" {
			fmt.Println("  in the CrowdSec console")
		}
	}
	if x := s.Suricata; x != nil {
		fmt.Println("\nSuricata")
		fmt.Printf("  %s, %s mode", map[string]string{"on": "watching", "rules": "waiting for its rules", "starting": "starting"}[x.State], x.Mode)
		if x.Rules != nil {
			fmt.Printf(", %d rules from %s", x.Rules.Rules, x.Rules.Date.Local().Format("2006-01-02"))
		}
		fmt.Printf("\n  packets: %d looked at, %d missed, %d blocked\n", x.Packets, x.Missed, x.Blocked)
		for _, p := range []string{x.Problem, x.Update} {
			if p != "" {
				fmt.Println("  " + p)
			}
		}
		for _, a := range x.Alerts[:min(len(x.Alerts), 10)] {
			fmt.Printf("  %s  %dx  %s\n", a.Time.Local().Format("01-02 15:04"), a.Count, a.Describe())
		}
	}
	for i, v := range s.VPNs {
		if i == 0 {
			fmt.Println("\nVPN")
		}
		state := "down, blocking its traffic"
		if v.Up {
			state = "up"
		}
		fmt.Printf("  %-12s %-28s %s\n", v.Name, v.Endpoint, state)
	}
	return nil
}

func vpn(args []string) error {
	f := flag.NewFlagSet("vpn import", flag.ContinueOnError)
	seconds := f.Int("t", 60, "seconds to confirm, 30 to 600")
	network := f.String("for", "", "network that uses nothing but this VPN")
	via := f.String("via", "", "WAN that carries the tunnel")
	if len(args) == 3 && args[0] == "peer" {
		var p netd.PeerFile
		if err := rpc.Call(rpc.Netd, "peer-file", netd.PeerName{Server: args[1], Peer: args[2]}, &p, 30*time.Second); err != nil {
			return rootHint(err)
		}
		if p.Note != "" {
			fmt.Fprintln(os.Stderr, p.Note)
		}
		fmt.Print(p.Text)
		return nil
	}
	if len(args) == 0 || args[0] != "import" {
		return errors.New("usage: thermo vpn import [-for NETWORK] [-via WAN] NAME FILE, or thermo vpn peer SERVER NAME")
	}
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if f.NArg() != 2 {
		return errors.New("usage: thermo vpn import [-for NETWORK] [-via WAN] NAME FILE")
	}
	c, _, err := disk.Load(disk.Confirmed())
	if err != nil {
		return rootHint(err)
	}
	file := f.Arg(1)
	if file == "-" {
		file = "/dev/stdin"
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	v, notes, err := config.ImportWireGuard(f.Arg(0), string(raw))
	for _, n := range notes {
		fmt.Println("  " + n)
	}
	if err != nil {
		return err
	}
	v.Via = *via
	if err := c.AddVPN(v, *network); err != nil {
		return err
	}
	var gen int
	if err := rpc.Call(rpc.Netd, "prepare", c, &gen, slow); err != nil {
		return err
	}
	if err := commit(gen, *seconds); err != nil {
		return err
	}
	if *network == "" {
		fmt.Printf("Nothing uses %s yet: add a rule with \"via\": \"%s\", or import with -for NETWORK.\n", v.Name, v.Name)
	}
	return nil
}

func viewHint(err error) error {
	if errors.Is(err, os.ErrPermission) {
		return errors.New("this needs root, or membership in the group thermo-view: usermod -aG thermo-view NAME")
	}
	return err
}

func rootHint(err error) error {
	if errors.Is(err, os.ErrPermission) {
		return errors.New("this needs root: use sudo thermo")
	}
	return err
}

func show(args []string) error {
	n := disk.Confirmed()
	if p, _ := disk.Pending(); p != nil {
		n = p.To
	}
	secrets := len(args) > 0 && args[0] == "-secrets"
	if secrets {
		args = args[1:]
	}
	if len(args) > 0 {
		var err error
		if n, err = strconv.Atoi(args[0]); err != nil {
			return err
		}
	}
	if n == 0 {
		return errors.New("this router is not set up yet: run thermo setup")
	}
	c, _, err := disk.Load(n)
	if err != nil {
		return rootHint(err)
	}
	if !secrets {
		c = c.WithoutSecrets()
	}
	_, err = os.Stdout.Write(c.JSON())
	return err
}

// send passes a configuration file to thermo-netd, to "check" or to "prepare".
func send(op, file string) (gen int, err error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return 0, err
	}
	if !json.Valid(raw) {
		return 0, fmt.Errorf("%s is not valid JSON", file)
	}
	return sendRaw(op, raw)
}

func sendRaw(op string, raw []byte) (gen int, err error) {
	err = rpc.Call(rpc.Netd, op, json.RawMessage(raw), &gen, slow)
	return gen, rootHint(err)
}

func exportSettings(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: thermo export FILE")
	}
	if os.Geteuid() != 0 {
		return errors.New("this needs root: use sudo thermo")
	}
	fmt.Println("The file holds the passwords of your internet connections and the keys of your VPNs.\nIt is encrypted with a password of your choice. Without it, nobody can read the file, not even us.")
	pw, err := hidden(fmt.Sprintf("Password for the file, at least %d characters", backup.MinLength))
	if err != nil {
		return err
	}
	if err := backup.CheckPassword(pw); err != nil {
		return err
	}
	if again, err := hidden("The same password again"); err != nil || again != pw {
		return errors.New("the passwords are not the same")
	}
	f, err := netd.Export(disk, pw)
	if err != nil {
		return err
	}
	if err := os.WriteFile(args[0], f, 0o600); err != nil {
		return err
	}
	fmt.Printf("Saved in %s. Keep it, and its password, somewhere other than this router.\n", args[0])
	return nil
}

// makeReport works without the daemon, too: that may be what is broken.
func makeReport(args []string) error {
	all := len(args) > 0 && args[0] == "-all"
	if all {
		args = args[1:]
	}
	if len(args) > 1 {
		return errors.New("usage: thermo report [-all] [FILE]")
	}
	if os.Geteuid() != 0 {
		return errors.New("this needs root: use sudo thermo")
	}
	r, err := netd.MakeReport(disk, func() (*netd.Status, error) {
		s := new(netd.Status)
		return s, rpc.Call(rpc.Netd, "status", nil, s, 30*time.Second)
	}, !all)
	if err != nil {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Problem report of thermopylae-os %s, made on %s\n", r.Version, r.Made.Format("2006-01-02 15:04 MST"))
	for _, s := range r.Sections {
		fmt.Fprintf(&b, "\n===== %s =====\n%s\n", s.Name, s.Text)
	}
	if len(args) == 0 {
		_, err := os.Stdout.WriteString(b.String())
		return err
	}
	if err := os.WriteFile(args[0], []byte(b.String()), 0o600); err != nil {
		return err
	}
	fmt.Printf("Saved in %s. Nothing was sent. Read it before you give it to someone.\n", args[0])
	return nil
}

func importSettings(args []string) error {
	seconds, file, err := timed("import", args)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	h, err := backup.Read(data)
	if err != nil {
		return err
	}
	fmt.Printf("Settings of %s, configuration %d, saved on %s by version %s.\n", printable(h.Router), h.Gen, h.Made.Local().Format("2006-01-02 15:04"), printable(h.System))
	pw, err := hidden("Password of the file")
	if err != nil {
		return err
	}
	o, err := netd.OpenSettings(data, pw)
	if err != nil {
		return err
	}
	gen, err := sendRaw("prepare", o.Config)
	if err != nil {
		return err
	}
	return commit(gen, seconds)
}

func check(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: thermo check FILE")
	}
	if _, err := send("check", args[0]); err != nil {
		return err
	}
	fmt.Println("The configuration is valid.")
	return nil
}

func commit(gen, seconds int) error {
	var p store.Pending
	if err := rpc.Call(rpc.Guard, "commit", guard.Request{Gen: gen, Seconds: seconds}, &p, 2*slow); err != nil {
		return rootHint(err)
	}
	fmt.Printf("Configuration %d is running. It is undone in %d seconds unless you run: thermo confirm\n", gen, seconds)
	return nil
}

func timed(name string, args []string) (seconds int, rest string, err error) {
	f := flag.NewFlagSet(name, flag.ContinueOnError)
	f.IntVar(&seconds, "t", 60, "seconds to confirm, 30 to 600")
	if err = f.Parse(args); err == nil && f.NArg() != 1 {
		err = fmt.Errorf("thermo %s needs exactly one argument", name)
	}
	return seconds, f.Arg(0), err
}

func apply(args []string) error {
	seconds, file, err := timed("apply", args)
	if err != nil {
		return err
	}
	gen, err := send("prepare", file)
	if err != nil {
		return err
	}
	return commit(gen, seconds)
}

func restore(args []string) error {
	seconds, n, err := timed("restore", args)
	if err != nil {
		return err
	}
	gen, err := strconv.Atoi(n)
	if err != nil {
		return err
	}
	return commit(gen, seconds)
}

func showLists([]string) error {
	for _, p := range lists.Presets {
		fmt.Printf("  %-12s %-20s %4d ranges  %s\n", p.Name, p.Title, len(lists.Current(lists.Dir, p.Name)), p.URL)
	}
	return nil
}

func confirm([]string) error {
	var s netd.Status
	known := rpc.Call(rpc.Netd, "status", nil, &s, slow) == nil
	before := s.Confirmed
	var gen int
	if err := rpc.Call(rpc.Guard, "confirm", "", &gen, slow); err != nil {
		return rootHint(err)
	}
	fmt.Printf("Configuration %d is now permanent.\n", gen)
	// A login at the provider takes some seconds. Say so if nothing works after them.
	internet := func(l netd.Line) bool { return l.Role == "internet" }
	for try := 0; known && slices.ContainsFunc(s.Lines, internet); try++ {
		if slices.ContainsFunc(s.Lines, func(l netd.Line) bool { return internet(l) && l.State == "up" }) {
			break
		}
		if try == 10 {
			fmt.Printf("Warning: no internet connection works now. To go back: thermo restore %d\n", before)
			break
		}
		time.Sleep(time.Second)
		known = rpc.Call(rpc.Netd, "status", nil, &s, slow) == nil
	}
	return nil
}

func rollback([]string) error {
	if err := rpc.Call(rpc.Guard, "revert", nil, nil, slow); err != nil {
		return rootHint(err)
	}
	fmt.Println("The previous configuration is back.")
	return nil
}

func history([]string) error {
	w := bufio.NewWriter(os.Stdout)
	for _, e := range disk.History() {
		fmt.Fprintf(w, "%s  %d -> %d  %s", e.Time.Local().Format("2006-01-02 15:04:05"), e.From, e.To, e.Result)
		if e.Reason != "" {
			fmt.Fprintf(w, ": %s", e.Reason)
		}
		fmt.Fprintln(w)
	}
	return w.Flush()
}

// runTV is thermo-tv.service: TV streams of a provider for your own networks.
func runTV([]string) error {
	c, err := tv.Load("/run/thermopylae/services/tv.json")
	if err != nil {
		return err
	}
	return tv.Run(c)
}

func showTV([]string) error {
	var s tv.Status
	b, err := os.ReadFile(tv.StatusFile)
	if err != nil {
		fmt.Println("No TV for your networks: no WAN has \"tv\", or it is not connected.")
		return nil
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	fmt.Printf("TV comes in on %s.\n", s.Upstream)
	if len(s.Groups) == 0 {
		fmt.Println("Nobody watches now.")
	}
	groups := slices.Sorted(maps.Keys(s.Groups))
	for _, g := range groups {
		fmt.Printf("  %-16s watched in %s\n", g, strings.Join(s.Groups[g], ", "))
	}
	for _, x := range s.Streams {
		fmt.Printf("  stream %s\n", x)
	}
	return nil
}
