package screen

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/load"
)

// Port is a network port, and what passes through it in bits per second.
type Port struct {
	Name    string
	Up      bool
	In, Out float64
}

// Space is how full a file system is, in bytes.
type Space struct {
	Name       string
	Used, Free int64
}

// Figures are what the screen shows of the machine now.
type Figures struct {
	CPU                   float64   // percent of all cores
	Cores                 []float64 // percent of each
	Used, Total           int64     // memory, in bytes
	Temp                  *float64  // °C, nil where no sensor tells it
	Space                 []Space
	Read, Write           float64 // bytes per second, all disks
	ReadIO, WriteIO       float64 // requests per second
	Ports                 []Port
	Measured              bool // false until there are two measurements
	InHistory, OutHistory []float64
}

// most is how many values the graph keeps.
const most = 512

// counters are the kernel's numbers, which only grow.
type counters struct {
	at    time.Time
	cores [][2]uint64 // work and all; the first is the sum
	disk  [4]uint64   // reads, bytes read, writes, bytes written
	ports map[string][2]uint64
}

// Meter measures the machine. It only reads files of the kernel.
type Meter struct {
	Root  string // "" is the real system
	Space func(path string) (used, free int64, device uint64, ok bool)
	last  *counters
	in    []float64
	out   []float64
}

func (m *Meter) read(name string) string {
	b, _ := os.ReadFile(m.Root + name)
	return strings.TrimSpace(string(b))
}

func (m *Meter) names(dir string) (out []string) {
	l, _ := os.ReadDir(m.Root + dir)
	for _, e := range l {
		// Only real hardware has "device": no bridges, loops or mapped disks.
		if _, err := os.Stat(m.Root + dir + "/" + e.Name() + "/device"); err == nil {
			out = append(out, e.Name())
		}
	}
	return
}

func number(s string) uint64 { n, _ := strconv.ParseUint(s, 10, 64); return n }

// Measure reads everything once. Speeds are those since the last call.
func (m *Meter) Measure(now time.Time) Figures {
	var f Figures
	c := counters{at: now, ports: map[string][2]uint64{}}
	for l := range strings.Lines(m.read("/proc/stat")) {
		if !strings.HasPrefix(l, "cpu") {
			break
		}
		name, rest, _ := strings.Cut(l, " ")
		if name != "cpu" { // Busy reads the line of all cores
			l = "cpu " + rest
		}
		work, all := load.Busy(l)
		c.cores = append(c.cores, [2]uint64{work, all})
	}
	f.Used, f.Total = load.Memory(m.read("/proc/meminfo"))
	f.Temp = (&load.Recorder{Root: m.Root}).Temperature()
	for _, d := range m.names("/sys/block") {
		if s := strings.Fields(m.read("/sys/block/" + d + "/stat")); len(s) > 6 {
			c.disk[0] += number(s[0])
			c.disk[1] += number(s[2]) * 512
			c.disk[2] += number(s[4])
			c.disk[3] += number(s[6]) * 512
		}
	}
	for _, p := range m.names("/sys/class/net") {
		d := "/sys/class/net/" + p
		c.ports[p] = [2]uint64{number(m.read(d + "/statistics/rx_bytes")), number(m.read(d + "/statistics/tx_bytes"))}
		f.Ports = append(f.Ports, Port{Name: p, Up: m.read(d+"/carrier") == "1"})
	}
	wan := func(p Port) int {
		if strings.HasPrefix(p.Name, "wan") {
			return 0
		}
		return 1
	}
	slices.SortFunc(f.Ports, func(a, b Port) int { return cmp.Or(wan(a)-wan(b), cmp.Compare(a.Name, b.Name)) })
	m.space(&f)

	if o := m.last; o != nil && now.After(o.at) {
		s := now.Sub(o.at).Seconds()
		// A counter that went back belongs to something that was plugged in anew.
		rate := func(new, old uint64) float64 {
			if new < old {
				return 0
			}
			return float64(new-old) / s
		}
		f.Measured = true
		for i, x := range c.cores {
			var p float64
			if i < len(o.cores) && x[1] > o.cores[i][1] && x[0] >= o.cores[i][0] {
				p = float64(x[0]-o.cores[i][0]) * 100 / float64(x[1]-o.cores[i][1])
			}
			if i == 0 {
				f.CPU = p
			} else {
				f.Cores = append(f.Cores, p)
			}
		}
		f.ReadIO, f.Read, f.WriteIO, f.Write = rate(c.disk[0], o.disk[0]), rate(c.disk[1], o.disk[1]), rate(c.disk[2], o.disk[2]), rate(c.disk[3], o.disk[3])
		var in, out float64
		for i := range f.Ports {
			p := &f.Ports[i]
			old, ok := o.ports[p.Name]
			if !ok {
				continue
			}
			p.In, p.Out = rate(c.ports[p.Name][0], old[0])*8, rate(c.ports[p.Name][1], old[1])*8
			if wan(*p) == 0 {
				in, out = in+p.In, out+p.Out
			}
		}
		m.in, m.out = append(m.in, in), append(m.out, out)
		m.in, m.out = m.in[max(0, len(m.in)-most):], m.out[max(0, len(m.out)-most):]
	}
	m.last = &c
	f.InHistory, f.OutHistory = m.in, m.out
	return f
}

// space is the router's own data, and the extra disks that are mounted.
func (m *Meter) space(f *Figures) {
	if m.Space == nil {
		return
	}
	used, free, own, ok := m.Space("/var")
	if !ok {
		return
	}
	f.Space = append(f.Space, Space{"Storage", used, free})
	l, _ := filepath.Glob(config.DiskDir + "/*")
	for _, d := range l {
		if used, free, dev, ok := m.Space(d); ok && dev != own {
			f.Space = append(f.Space, Space{filepath.Base(d), used, free})
		}
	}
}
