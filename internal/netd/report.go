package netd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/report"
	"github.com/comfuzio/thermopylae-os/internal/store"
)

// Report is what helps others to find a fault. It stays on the router until
// someone saves it.
type Report struct {
	Made     time.Time        `json:"made"`
	Version  string           `json:"version"`
	Hardware string           `json:"hardware"`
	Hidden   bool             `json:"hidden"` // names and addresses, too
	Sections []report.Section `json:"sections"`
}

const mostText = 300 << 10 // of one section

// Logs of services, but not those of logins (auth, authpriv): some people type
// their password where the name belongs.
const facilities = "--facility=kern,user,daemon,syslog,cron,local0,local1,local2,local3,local4,local5,local6,local7"

// MakeReport collects it. It works without the daemon, too: status may fail.
func MakeReport(s store.Store, status func() (*Status, error), hide bool) (*Report, error) {
	var all []*config.Config
	for _, n := range s.Generations() {
		if c, _, err := s.Load(n); c != nil {
			all = append(all, c) // also one that is not valid any more: its secrets still are
		} else if err != nil {
			continue
		}
	}
	clean := report.New(hide, all...)
	if h, err := os.Hostname(); err == nil {
		clean.Name(h)
	}
	var own []string // what the VPN services call this router
	if hide {
		clean.Name(line("/etc/machine-id"))
		names, err := deviceNames("/var/lib/kea/kea-leases4.csv")
		if err != nil { // better no report than one that promises too much
			return nil, fmt.Errorf("the names of the devices cannot be read, so they cannot be hidden: %w", err)
		}
		clean.Name(names...)
	}
	do := func(name string, args ...string) string {
		out, err := run("", name, args...)
		if err != nil {
			return string(out) + "\n(" + err.Error() + ")"
		}
		return string(out)
	}
	// What containers write is not about the router, and may be anything.
	journalArgs := []string{"--no-pager", "--no-hostname", "-o", "short-iso", facilities}
	for _, c := range all {
		for _, x := range c.Containers {
			if arg := "--exclude-identifier=" + x.Name; !slices.Contains(journalArgs, arg) {
				journalArgs = append(journalArgs, arg)
			}
		}
	}
	journal := func(args ...string) func() string {
		return func() string {
			return do("journalctl", append(slices.Clone(journalArgs), args...)...)
		}
	}
	parts := []struct {
		name string
		text func() string
	}{
		{"system", func() string { return systemFacts(do) }},
		{"status", func() string {
			st, err := status()
			if err != nil {
				return "The network daemon does not answer: " + err.Error()
			}
			if t := st.Tailscale; t != nil {
				own = append(own, t.Name, t.Tailnet)
			}
			if b := st.NetBird; b != nil {
				own = append(own, b.Name)
			}
			return pretty(st.WithoutSecrets())
		}},
		{"config", func() string {
			n := s.Confirmed()
			c, _, err := s.Load(n)
			if c == nil {
				return fmt.Sprintf("There is no configuration: %v", err)
			}
			return fmt.Sprintf("Configuration %d\n%s", n, report.Config(c).JSON())
		}},
		{"history", func() string {
			h := s.History()
			return pretty(h[max(0, len(h)-30):])
		}},
		{"network", func() string {
			return do("ip", "-s", "addr") + "\n" + do("ip", "rule") + do("ip", "-6", "rule") + "\n" + do("ip", "route", "show", "table", "all") + do("ip", "-6", "route", "show", "table", "all")
		}},
		{"firewall", func() string { return do("nft", "--terse", "list", "ruleset") }},
		{"services", func() string {
			return do("systemctl", "list-units", "--no-pager", "--plain", "--all", "thermo-*", "unbound*", "kea*")
		}},
		{"warnings", journal("-b", "-p", "warning", "-n", "300")},
		{"log", journal("-b", "-u", "thermo-*", "-n", "1000")},
		{"kernel", func() string {
			// The start tells about the hardware, the end about the fault.
			return joinLog(journal("-b", "-k", "-n", "+1000")(), journal("-b", "-k", "-n", "500")())
		}},
		{"before", func() string {
			if _, err := run("", "journalctl", "-q", "-b", "-1", "-n", "1"); err != nil {
				return "(no earlier start is in the log)"
			}
			return journal("-b", "-1", "-p", "warning", "-n", "200")()
		}},
	}
	r := &Report{Made: time.Now().UTC(), Version: osVersion(), Hardware: clean.Clean(hardware()), Hidden: hide, Sections: make([]report.Section, len(parts))}
	texts := make([]string, len(parts))
	var wait sync.WaitGroup
	for i, p := range parts {
		wait.Go(func() { texts[i] = p.text() })
	}
	wait.Wait()
	clean.Name(own...)
	for i, p := range parts { // one after the other, so that numbers come in order
		t := strings.TrimSpace(clean.Clean(texts[i]))
		if len(t) > mostText { // the end of a log counts most
			t = "(the start is left out)\n" + strings.ToValidUTF8(t[len(t)-mostText:], "")
		}
		if t == "" {
			t = "(nothing)"
		}
		r.Sections[i] = report.Section{Name: p.name, Text: t}
	}
	return r, nil
}

// joinLog puts the start and the end of a log together. Where they overlap, the
// lines are there once.
func joinLog(start, end string) string {
	last := start[strings.LastIndex(strings.TrimRight(start, "\n"), "\n")+1:]
	if last == "" {
		return end
	}
	if i := strings.LastIndex("\n"+end, "\n"+last); i >= 0 {
		return start + end[i+len(last):]
	}
	return start + "(lines are left out here)\n" + end
}

// deviceNames are the names that devices gave themselves over DHCP.
func deviceNames(leases string) (names []string, err error) {
	files, _ := filepath.Glob(leases + "*")
	for _, f := range files {
		b, err := os.ReadFile(f)
		if errors.Is(err, fs.ErrNotExist) {
			continue // Kea is tidying up
		} else if err != nil {
			return nil, err
		}
		at := -1
		for l := range strings.Lines(string(b)) {
			x := strings.Split(strings.TrimSpace(l), ",")
			if at < 0 {
				for i, h := range x {
					if h == "hostname" {
						at = i
					}
				}
				if at < 0 {
					break
				}
			} else if at < len(x) && len(names) < 5000 {
				names = append(names, strings.TrimSuffix(strings.ReplaceAll(x[at], "&#x2c", ","), "."))
			}
		}
	}
	return names, nil
}

func pretty(v any) string {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err.Error()
	}
	return string(b)
}

func line(path string) string {
	b, _ := os.ReadFile(path)
	return strings.TrimSpace(string(b))
}

// hardware names the machine. Serial numbers are never read.
func hardware() string {
	dmi := func(f string) string { return line("/sys/class/dmi/id/" + f) }
	s := strings.Join(strings.Fields(dmi("sys_vendor")+" "+dmi("product_name")), " ")
	if s == "" {
		s = strings.Trim(line("/sys/firmware/devicetree/base/model"), "\x00")
	}
	if s == "" {
		return "unknown"
	}
	return s
}

func systemFacts(do func(string, ...string) string) string {
	var b strings.Builder
	p := func(name, value string) { fmt.Fprintf(&b, "%-10s %s\n", name, strings.TrimSpace(value)) }
	dmi := func(f string) string { return line("/sys/class/dmi/id/" + f) }
	p("Version", osVersion())
	p("Kernel", line("/proc/sys/kernel/osrelease")+" "+runtime.GOARCH)
	p("Hardware", hardware())
	if board := strings.TrimSpace(dmi("board_vendor") + " " + dmi("board_name")); board != "" {
		p("Board", board)
	}
	if v := dmi("bios_version"); v != "" {
		p("Firmware", v+" of "+dmi("bios_date"))
	}
	virt, _ := run("", "systemd-detect-virt") // says "none", and fails, on real hardware
	p("Virtual", string(virt))
	for l := range strings.Lines(line("/proc/cpuinfo")) {
		if k, v, ok := strings.Cut(l, ":"); ok && strings.TrimSpace(k) == "model name" {
			p("Processor", v)
			break
		}
	}
	p("Cores", fmt.Sprint(runtime.NumCPU()))
	p("Uptime", do("uptime"))
	b.WriteString("\nMemory\n" + do("free", "-m") + "\nDisks\n" + do("lsblk", "-o", "NAME,SIZE,TYPE,MODEL,FSTYPE") + "\n" + do("df", "-h", "-x", "tmpfs", "-x", "devtmpfs") + "\nNetwork cards\n")
	cards, _ := filepath.Glob("/sys/class/net/*/device")
	for _, c := range cards {
		dir := filepath.Dir(c)
		driver, _ := os.Readlink(filepath.Join(c, "driver"))
		fmt.Fprintf(&b, "%-10s %s %s:%s, %s", filepath.Base(dir), filepath.Base(driver), line(filepath.Join(c, "vendor")), line(filepath.Join(c, "device")), line(filepath.Join(dir, "operstate")))
		if v := line(filepath.Join(dir, "speed")); v != "" && v != "-1" {
			b.WriteString(", " + v + " Mbit/s")
		}
		b.WriteString("\n")
	}
	b.WriteString("\nServices that failed\n" + do("systemctl", "--failed", "--no-pager", "--plain", "--no-legend"))
	return b.String()
}
