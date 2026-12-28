// Package load tells how busy the router is: processor, memory and temperature,
// now, for each minute of the last day, and for each hour before that.
// SPDX-License-Identifier: AGPL-3.0-or-later
package load

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	every = 10 * time.Second
	step  = time.Minute
	keep  = 24 * 60
	// MaxDays is how long the hours are kept at most.
	MaxDays = 365
	// maxValues is about how many values one answer has at most.
	maxValues = 24 * 60
)

// Now is the last measurement. Temp is missing where no sensor tells it, as in
// a virtual machine.
type Now struct {
	CPU      float64  `json:"cpu"` // percent of all cores
	Cores    int      `json:"cores"`
	Used     int64    `json:"memory_used"` // bytes
	Total    int64    `json:"memory_total"`
	Temp     *float64 `json:"temperature,omitempty"` // °C
	Up       int64    `json:"up"`                    // seconds since the router started
	Measured bool     `json:"measured"`              // false in the first seconds
}

// History has one value for each step, the newest last. null: not measured.
type History struct {
	Now    Now        `json:"now"`
	Step   int        `json:"step"` // seconds
	To     int64      `json:"to"`   // Unix time of the newest value
	CPU    []*float64 `json:"cpu"`
	Memory []*float64 `json:"memory"` // percent
	Temp   []*float64 `json:"temperature"`
}

type point struct{ cpu, memory, temp *float64 }

// State is what survives a restart.
type State struct {
	Minutes [][3]*float64 `json:"minutes"`
	Hours   [][3]*float64 `json:"hours"`
	Part    int           `json:"part"` // minutes of the hour that runs
}

type Recorder struct {
	Root string // "" is the real system

	mu     sync.Mutex
	now    Now
	points []point // minutes, the oldest first
	hours  []point
	part   int // minutes since the last of the hours
	cpu    [2]uint64
	// The minute that runs: sums and how many.
	cpuSum, memSum, tempMax float64
	n, temps                int
}

func (r *Recorder) read(name string) string {
	b, _ := os.ReadFile(r.Root + name)
	return strings.TrimSpace(string(b))
}

// Busy reads the first line of /proc/stat: time spent working, and all time.
func Busy(stat string) (work, all uint64) {
	line, _, _ := strings.Cut(stat, "\n")
	f := strings.Fields(line)
	if len(f) < 5 || f[0] != "cpu" {
		return 0, 0
	}
	for i, x := range f[1:min(len(f), 9)] { // the guests' time after that is counted already
		n, _ := strconv.ParseUint(x, 10, 64)
		all += n
		if i != 3 && i != 4 { // idle, and waiting for a disk
			work += n
		}
	}
	return
}

// Memory reads /proc/meminfo. What the kernel would give back at once is free.
func Memory(info string) (used, total int64) {
	var free int64
	for l := range strings.Lines(info) {
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		n, _ := strconv.ParseInt(f[1], 10, 64)
		switch f[0] {
		case "MemTotal:":
			total = n * 1024
		case "MemAvailable:":
			free = n * 1024
		}
	}
	return total - free, total
}

// Temperature is the hottest sensor of the processor now, or nil.
func (r *Recorder) Temperature() *float64 {
	if t := r.temperature(); t != nil {
		return round(*t)
	}
	return nil
}

// temperature returns the hottest sensor of the processor. Others, such as the
// "acpitz" of many PCs, often show a fixed number and are not used.
func (r *Recorder) temperature() *float64 {
	var top *float64
	see := func(file string) {
		n, err := strconv.ParseFloat(r.read(file), 64)
		if n /= 1000; err == nil && n > 0 && n < 150 && (top == nil || n > *top) {
			top = &n
		}
	}
	list := func(pattern string) (out []string) {
		l, _ := filepath.Glob(r.Root + pattern)
		for _, x := range l {
			out = append(out, filepath.ToSlash(x)[len(r.Root):])
		}
		return
	}
	for _, d := range list("/sys/class/hwmon/hwmon*") {
		switch r.read(d + "/name") {
		case "coretemp", "k10temp", "zenpower", "via_cputemp", "cpu_thermal", "soc_thermal":
			for _, f := range list(d + "/temp*_input") {
				see(f)
			}
		}
	}
	if top == nil {
		for _, d := range list("/sys/class/thermal/thermal_zone*") {
			if k := r.read(d + "/type"); k == "x86_pkg_temp" || strings.HasPrefix(k, "cpu") || strings.HasPrefix(k, "soc") {
				see(d + "/temp")
			}
		}
	}
	return top
}

func round(x float64) *float64 { x = math.Round(x*10) / 10; return &x }

func (r *Recorder) sample() {
	work, all := Busy(r.read("/proc/stat"))
	used, total := Memory(r.read("/proc/meminfo"))
	temp := r.temperature()
	up, _ := strconv.ParseFloat(strings.SplitN(r.read("/proc/uptime"), " ", 2)[0], 64)
	r.mu.Lock()
	defer r.mu.Unlock()
	old := r.cpu
	r.cpu = [2]uint64{work, all}
	r.now = Now{CPU: r.now.CPU, Cores: runtime.NumCPU(), Used: used, Total: total, Up: int64(up), Measured: r.now.Measured}
	if temp != nil {
		r.now.Temp = round(*temp)
		r.tempMax = max(r.tempMax, *temp)
		r.temps++
	}
	if old[1] == 0 || all <= old[1] || work < old[0] || total == 0 {
		return
	}
	r.now.CPU, r.now.Measured = *round(float64(work-old[0]) * 100 / float64(all-old[1])), true
	r.cpuSum += r.now.CPU
	r.memSum += float64(used) * 100 / float64(total)
	r.n++
}

// minute ends a minute, and puts empty ones for those the machine slept through.
func (r *Recorder) minute(missed int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.gap(missed)
	var p point
	if r.n > 0 {
		p.cpu, p.memory = round(r.cpuSum/float64(r.n)), round(r.memSum/float64(r.n))
	}
	if r.temps > 0 {
		p.temp = round(r.tempMax)
	}
	r.add(p)
	r.cpuSum, r.memSum, r.tempMax, r.n, r.temps = 0, 0, 0, 0, 0
}

// gap adds minutes without a measurement. The caller holds the lock.
func (r *Recorder) gap(minutes int) {
	for range min(minutes, MaxDays*24*60) {
		r.add(point{})
	}
}

// add ends a minute and, with every 60th, an hour. The caller holds the lock.
func (r *Recorder) add(p point) {
	r.points = append(r.points, p)
	if r.part++; r.part >= 60 {
		r.part = 0
		r.hours = append(r.hours, together(r.points[max(0, len(r.points)-60):]))
		if len(r.hours) > (MaxDays+30)*24 { // not with every hour
			r.hours = append([]point(nil), r.hours[len(r.hours)-MaxDays*24:]...)
		}
	}
	if len(r.points) > 2*keep {
		r.points = append([]point(nil), r.points[len(r.points)-keep:]...)
	}
}

// together makes one point of several: the average, and the highest temperature.
func together(l []point) (out point) {
	mean := func(of func(point) *float64) *float64 {
		sum, n := 0.0, 0
		for _, p := range l {
			if v := of(p); v != nil {
				sum += *v
				n++
			}
		}
		if n == 0 {
			return nil
		}
		return round(sum / float64(n))
	}
	out.cpu, out.memory = mean(func(p point) *float64 { return p.cpu }), mean(func(p point) *float64 { return p.memory })
	for _, p := range l {
		if p.temp != nil && (out.temp == nil || *p.temp > *out.temp) {
			out.temp = p.temp
		}
	}
	return out
}

func last(l []point, n int) []point { return l[max(0, len(l)-n):] }

// State returns the history to store, with the hours of so many days. A day
// needs none: it has its minutes.
func (r *Recorder) State(days int) State {
	r.mu.Lock()
	defer r.mu.Unlock()
	if days <= 1 {
		r.hours = nil
	}
	r.hours = append([]point(nil), last(r.hours, days*24)...)
	out := State{Part: r.part}
	for _, p := range last(r.points, keep) {
		out.Minutes = append(out.Minutes, [3]*float64{p.cpu, p.memory, p.temp})
	}
	for _, p := range r.hours {
		out.Hours = append(out.Hours, [3]*float64{p.cpu, p.memory, p.temp})
	}
	return out
}

// Restore continues a stored history, which ended this long ago.
func (r *Recorder) Restore(s State, ago time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.points, r.hours, r.part = nil, nil, min(max(0, s.Part), 59)
	for _, v := range s.Minutes[max(0, len(s.Minutes)-keep):] {
		r.points = append(r.points, point{v[0], v[1], v[2]})
	}
	for _, v := range s.Hours[max(0, len(s.Hours)-MaxDays*24):] {
		r.hours = append(r.hours, point{v[0], v[1], v[2]})
	}
	r.gap(int(ago / step))
}

// Clear forgets the history.
func (r *Recorder) Clear() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.points, r.hours, r.part = nil, nil, 0
}

// Run measures until ctx ends.
func (r *Recorder) Run(ctx context.Context) {
	r.sample()
	tick := time.NewTicker(every)
	defer tick.Stop()
	end := time.Now().Add(step)
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		r.sample()
		if late := time.Since(end); late >= 0 {
			r.minute(int(late / step))
			end = end.Add((late/step + 1) * step)
		}
	}
}

// History returns the minutes of the last day or, for more days, longer steps.
func (r *Recorder) History(days int) History {
	r.mu.Lock()
	defer r.mu.Unlock()
	h := History{Now: r.now, Step: int(step / time.Second), To: time.Now().Unix(), CPU: []*float64{}, Memory: []*float64{}, Temp: []*float64{}}
	l := last(r.points, keep)
	if days > 1 {
		l = last(r.hours, days*24)
		h.Step = 3600
		h.To -= int64(r.part) * 60 // the hour that runs is not in it
		if n := (len(l) + maxValues - 1) / maxValues; n > 1 {
			var less []point
			for i := len(l) % n; i < len(l); i += n { // whole steps, up to the newest
				less = append(less, together(l[i:i+n]))
			}
			l = less
			h.Step *= n
		}
	}
	for _, p := range l {
		h.CPU, h.Memory, h.Temp = append(h.CPU, p.cpu), append(h.Memory, p.memory), append(h.Temp, p.temp)
	}
	return h
}
