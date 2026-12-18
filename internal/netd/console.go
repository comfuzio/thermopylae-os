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
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

// The screen before login on the console, on the monitor and the serial port:
// what someone standing at the router needs. Anyone at the console sees it, so
// it holds nothing secret, and no device names or client addresses. agetty
// shows it from /run/issue.d, where tmpfiles.d links to this file.
const consoleFile = runDir + "/console.issue"

// consoleState is everything the screen shows, gathered by Console.
type consoleState struct {
	Version, Slot string
	Up            time.Duration
	Status        *Status
	Config        *config.Config // nil before setup
	Devices       map[string]int // devices with a DHCP lease, by network
	Pending       *time.Time     // when an unconfirmed change will be undone
	FailedUpdate  string         // a newer version that did not start
}

// consoleText renders the screen. agetty reads backslashes as escapes, so
// none may come from the data.
func consoleText(s consoleState) string {
	var b strings.Builder
	line := func(label, format string, a ...any) {
		text := strings.ReplaceAll(fmt.Sprintf(format, a...), `\`, `\\`)
		fmt.Fprintf(&b, "%-10s%s\n", label, strings.TrimRight(text, " "))
	}
	head := "thermopylae-os " + cmp.Or(s.Version, "(version unknown)")
	if s.Slot != "" {
		head += " (slot " + s.Slot + ")"
	}
	b.WriteString(strings.ReplaceAll(head+", up "+uptime(s.Up), `\`, `\\`) + "\n")

	if s.Config == nil {
		line("Setup", "not done yet: log in here and run thermo setup")
		return b.String()
	}
	for _, w := range s.Status.WANs {
		state := "down"
		if w.Up {
			state = "up"
		}
		line("Internet", "%-6s %-20s %-5s %s", w.Port, cmp.Or(w.Address, "no address"), state, cmp.Or(w.Prefix6, w.Address6))
	}
	for _, v := range s.Status.VPNs {
		state := "down"
		if v.Up {
			state = "up"
		}
		line("VPN", "%-6s %-20s %s", v.Name, v.Address, state)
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
		line("Network", "%-6s %-20s %-16s %s", n.Name, n.Address.String(), dhcp, v6)
		if n.Management {
			web = append(web, "https://"+n.Address.Addr().String())
		}
	}
	if len(web) > 0 {
		line("Web", "%s", strings.Join(web, "  "))
	}
	if s.Pending != nil {
		line("Pending", "a change waits for confirmation, and is undone at %s", s.Pending.Format("15:04:05"))
	}
	switch s.Status.Mode {
	case "recovery":
		line("Warning", "the newest configuration did not start; an older one runs")
	case "rescue":
		line("Warning", "safe mode: no configuration started, only the networks run")
	}
	for _, w := range s.Status.WANs {
		if !w.Up {
			line("Warning", "%s is down: %s", w.Port, cmp.Or(w.Problem, "no answer from the internet"))
		}
	}
	if s.FailedUpdate != "" {
		line("Warning", "version %s did not start, so this one runs again", s.FailedUpdate)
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
	cs := consoleState{Version: osVersion(), Slot: slot(), Up: up, Status: s, FailedUpdate: failedUpdate(osVersion())}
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

func osVersion() string {
	b, _ := os.ReadFile("/etc/os-release")
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "IMAGE_VERSION="); ok {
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

var badEntry = regexp.MustCompile(`^thermopylae-os_(.+)\+0(-\d+)?\.efi$`)

// failedUpdate names a version whose boot entry has used up its tries, if it
// is not the one running: an update that did not start.
func failedUpdate(running string) string {
	entries, _ := os.ReadDir("/boot/EFI/Linux")
	for _, e := range entries {
		if m := badEntry.FindStringSubmatch(e.Name()); m != nil && m[1] != running {
			return m[1]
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
