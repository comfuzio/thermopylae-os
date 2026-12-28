package netd

import (
	"cmp"
	"encoding/csv"
	"fmt"
	"io"
	"log"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

// The screen before login on the console, on the monitor and the serial port:
// what someone standing at the router needs. Anyone at the console sees it, so
// it holds nothing secret, and no device names or client addresses. "thermo
// login-screen" shows it below the live figures; agetty, if that fails,
// shows it from /run/issue.d, where tmpfiles.d links to this file.
const consoleFile = runDir + "/console.issue"

// ConsoleFile is for the program that shows it.
const ConsoleFile = consoleFile

// consoleState is everything the screen shows, gathered by Console.
type consoleState struct {
	Version, Slot string
	Up            time.Duration
	Status        *Status
	Config        *config.Config // nil before setup
	Devices       map[string]int // devices with a DHCP lease, by network
	Pending       *time.Time     // when an unconfirmed change will be undone
}

// The 16 basic colours, which the Linux console, xterm.js and serial terminals
// all have. They only help the eye: the words say everything without them.
const (
	bold    = "1"
	red     = "1;31"
	green   = "1;32"
	yellow  = "1;33"
	blue    = "1;34"
	magenta = "1;35"
	cyan    = "1;36"
)

// painted is text with a colour around it. Only paint makes it: plain strings
// on the screen lose their control characters, so no data can colour anything.
type painted string

func paint(colour, s string) painted { return painted("\x1b[" + colour + "m" + plain(s) + "\x1b[0m") }

func plain(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

// upDown is a state in its colour, and spaces up to a width after it.
func upDown(up bool, width int) painted {
	s, c := "down", red
	if up {
		s, c = "up", green
	}
	return paint(c, s) + painted(strings.Repeat(" ", width-len(s)))
}

// consoleText renders the screen. agetty reads backslashes as escapes, so
// none may come from the data.
func consoleText(s consoleState) string {
	var b strings.Builder
	line := func(colour, label, format string, a ...any) {
		for i, x := range a {
			if s, ok := x.(string); ok {
				a[i] = plain(s)
			}
		}
		text := strings.ReplaceAll(fmt.Sprintf(format, a...), `\`, `\\`)
		fmt.Fprintf(&b, "%s%s%s\n", paint(colour, label), strings.Repeat(" ", 10-len(label)), strings.TrimRight(text, " "))
	}
	head := "thermopylae-os " + cmp.Or(s.Version, "(version unknown)")
	if s.Slot != "" {
		head += " (slot " + s.Slot + ")"
	}
	b.WriteString(strings.ReplaceAll(string(paint(bold, head))+", up "+uptime(s.Up), `\`, `\\`) + "\n")

	if early(s.Version) {
		line(yellow, "Testing", "early access: not for production, keep another router ready")
	}
	if s.Config == nil {
		line(yellow, "Setup", "not done yet: log in here and run thermo setup")
		return b.String()
	}
	for _, w := range s.Status.WANs {
		line(cyan, map[bool]string{false: "Internet", true: "Service"}[w.Service], "%-6s %-20s %s %s", w.Name, cmp.Or(w.Address, "no address"), upDown(w.Up, 5), cmp.Or(w.Prefix6, w.Address6))
	}
	for _, v := range s.Status.VPNs {
		line(magenta, "VPN", "%-6s %-20s %s", v.Name, v.Address, upDown(v.Up, 4))
	}
	var web []string
	for _, n := range s.Config.Networks {
		dhcp := "no DHCP"
		if n.DHCP != nil {
			dhcp = "DHCP " + devices(s.Devices[n.Name])
		}
		var v6 string
		for _, st := range s.Status.Networks {
			if st.Name == n.Name && len(st.IPv6) > 0 {
				v6 = st.IPv6[0]
			}
		}
		line(blue, "Network", "%-6s %-20s %-16s %s", n.Name, n.Address.String(), dhcp, v6)
		if n.Management {
			web = append(web, "https://"+n.Address.Addr().String())
		}
	}
	if e := s.Status.Emergency; e != nil {
		who := "only the console stays"
		if e.Keeps.IsValid() {
			who = "one device stays"
		}
		line(red, "Emergency", "since %s every connection is cut, %s. End: thermo emergency off", e.Since.Local().Format("15:04"), who)
	}
	if len(web) > 0 {
		line(green, "Web", "%s", paint(bold, strings.Join(web, "  ")))
	}
	if s.Pending != nil {
		line(yellow, "Pending", "a change waits for confirmation, and is undone at %s", s.Pending.Format("15:04:05"))
	}
	switch s.Status.Mode {
	case "recovery":
		line(yellow, "Warning", "the newest configuration did not start; an older one runs")
	case "rescue":
		line(red, "Warning", "safe mode: no configuration started, only the networks run")
	}
	for _, w := range s.Status.WANs {
		if !w.Up {
			line(yellow, "Warning", "%s is down: %s", w.Name, cmp.Or(w.Problem, "no answer from the internet"))
		}
	}
	if u := s.Status.System; u != nil {
		switch u.Support {
		case "soon":
			line(yellow, "Support", "this early version is supported until %s, please update", u.SupportEnd)
		case "ended":
			line(red, "Warning", "support for this early version ended on %s, please update", u.SupportEnd)
		}
		for _, w := range u.Keys {
			line(yellow, "Keys", "%s", w)
		}
		if u.Failed != "" {
			line(yellow, "Warning", "version %s did not start, so this one runs again", u.Failed)
		}
		if u.Ready != "" {
			line(green, "Update", "version %s is installed and starts with: thermo restart", u.Ready)
		} else if u.Update != "" {
			line(green, "Update", "version %s is available: thermo update", u.Update)
		}
	}
	return b.String()
}

// uptime is coarse on purpose: the screen is redrawn whenever its text changes.
func uptime(d time.Duration) string {
	switch {
	case d < time.Hour:
		return "less than an hour"
	case d < 2*time.Hour:
		return "1 hour"
	case d < 48*time.Hour:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	}
	return fmt.Sprintf("%d days", int(d.Hours()/24))
}

func devices(n int) string {
	if n == 1 {
		return "1 device"
	}
	return fmt.Sprintf("%d devices", n)
}

// Console rewrites the screen when its text has changed, and has agetty show
// it again. Called after booting and then every few seconds.
func (d *Daemon) Console() {
	s, err := d.Status()
	if err != nil {
		log.Printf("console screen: %v", err)
		return
	}
	d.mu.Lock()
	c := d.cfg
	d.mu.Unlock()
	up := readUptime()
	cs := consoleState{Version: osVersion(), Slot: slot(), Up: up, Status: s}
	if s.Mode != "factory" {
		cs.Config = c
	}
	if c != nil {
		cs.Devices = leaseCounts(c, time.Now())
	}
	if p, err := d.Store.Pending(); err == nil && p != nil && p.BootID == bootID() {
		at := time.Now().Add(time.Duration((p.Deadline - up.Seconds()) * float64(time.Second))).Round(time.Second)
		cs.Pending = &at
	}
	text := consoleText(cs)
	if old, err := os.ReadFile(consoleFile); err == nil && string(old) == text {
		return
	}
	tmp := consoleFile + ".new"
	if err := os.WriteFile(tmp, []byte(text), 0o644); err != nil {
		log.Printf("console screen: %v", err)
		return
	}
	if err := os.Rename(tmp, consoleFile); err != nil {
		log.Printf("console screen: %v", err)
		return
	}
	if _, err := os.Stat("/usr/bin/agetty"); err != nil {
		return // no console here, as in the Docker edition
	}
	if out, err := exec.Command("/usr/bin/agetty", "--reload").CombinedOutput(); err != nil {
		log.Printf("agetty --reload: %v: %s", err, strings.TrimSpace(string(out)))
	}
}

func readUptime() time.Duration {
	b, _ := os.ReadFile("/proc/uptime")
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0
	}
	s, _ := strconv.ParseFloat(f[0], 64)
	return time.Duration(s * float64(time.Second))
}

func bootID() string {
	b, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(b))
}

// Version is that of the running system.
func Version() string { return osVersion() }

func osVersion() string { return osRelease("IMAGE_VERSION") }

func osRelease(field string) string {
	b, _ := os.ReadFile("/etc/os-release")
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, field+"="); ok {
			return strings.Trim(v, `"'`)
		}
	}
	return ""
}

// slot says which of the two root partitions runs: A is the first pair
// (partitions 2 and 3), B the second (4 and 5).
func slot() string {
	dms, _ := filepath.Glob("/sys/class/block/dm-*")
	for _, dm := range dms {
		if name, _ := os.ReadFile(dm + "/dm/name"); strings.TrimSpace(string(name)) != "root" {
			continue
		}
		parts, _ := os.ReadDir(dm + "/slaves")
		low := 0
		for _, p := range parts {
			b, _ := os.ReadFile("/sys/class/block/" + p.Name() + "/partition")
			if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && (low == 0 || n < low) {
				low = n
			}
		}
		switch low {
		case 2:
			return "A"
		case 4:
			return "B"
		}
	}
	return ""
}

// leaseCounts counts the devices with a current DHCP lease in each network.
func leaseCounts(c *config.Config, now time.Time) map[string]int {
	seen := map[netip.Addr]bool{}
	for _, f := range []string{"/var/lib/kea/kea-leases4.csv.2", "/var/lib/kea/kea-leases4.csv"} {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for a, live := range activeLeases(string(b), now) {
			seen[a] = live // the newer file has the last word
		}
	}
	out := map[string]int{}
	for a, live := range seen {
		if !live {
			continue
		}
		for _, n := range c.Networks {
			if n.Address.Masked().Contains(a) {
				out[n.Name]++
			}
		}
	}
	return out
}

// activeLeases reads a Kea lease file: each address, and whether its last
// record makes it a current lease.
func activeLeases(text string, now time.Time) map[netip.Addr]bool {
	out := map[netip.Addr]bool{}
	r := csv.NewReader(strings.NewReader(text))
	r.FieldsPerRecord = -1
	col := map[string]int{}
	for {
		f, err := r.Read()
		if err == io.EOF {
			return out
		}
		if err != nil {
			continue // a line Kea is still writing
		}
		if len(f) > 0 && f[0] == "address" {
			for i, n := range f {
				col[n] = i
			}
			continue
		}
		get := func(n string) string {
			if i, ok := col[n]; ok && i < len(f) {
				return f[i]
			}
			return ""
		}
		a, err := netip.ParseAddr(get("address"))
		if err != nil {
			continue
		}
		end, _ := strconv.ParseInt(get("expire"), 10, 64)
		out[a] = get("state") == "0" && end > now.Unix()
	}
}
