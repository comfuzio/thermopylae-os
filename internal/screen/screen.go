// Package screen is what the monitor and the serial port show while nobody is
// logged in: the name of the system, how busy it is, its addresses, and the
// login. Anyone at the console sees it, so it shows nothing secret.
// SPDX-License-Identifier: AGPL-3.0-or-later
package screen

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	bold   = "1"
	red    = "1;31"
	green  = "1;32"
	yellow = "1;33"
	blue   = "1;34"
	violet = "1;35"
	cyan   = "1;36"
	alarm  = "1;37;41"
)

// part is text in one colour, "" for the usual one.
type part struct{ colour, text string }
type line []part

func width(s string) int { return utf8.RuneCountInString(s) }

// cut writes the line in at most w columns.
func (l line) cut(w int) string {
	var b strings.Builder
	for _, p := range l {
		r := []rune(p.text)
		if len(r) > w {
			r = r[:w]
		}
		w -= len(r)
		if p.colour == "" || len(r) == 0 {
			b.WriteString(string(r))
		} else {
			b.WriteString("\x1b[" + p.colour + "m" + string(r) + "\x1b[0m")
		}
	}
	return b.String()
}

// parse reads a line of the text that thermo-netd writes for agetty: colours
// stay, and nothing else that could move the cursor.
func parse(s string) (l line) {
	s = strings.ReplaceAll(s, `\\`, `\`)
	colour := ""
	add := func(t string) {
		t = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, t)
		if t != "" {
			l = append(l, part{colour, t})
		}
	}
	for {
		before, after, ok := strings.Cut(s, "\x1b[")
		add(before)
		if !ok {
			return
		}
		i := strings.IndexFunc(after, func(r rune) bool { return r != ';' && (r < '0' || r > '9') })
		if i < 0 {
			return
		}
		if after[i] == 'm' {
			if colour = after[:i]; colour == "0" {
				colour = ""
			}
		}
		s = after[i+1:]
	}
}

func (l line) text() string {
	var b strings.Builder
	for _, p := range l {
		b.WriteString(p.text)
	}
	return b.String()
}

// View is everything on the screen.
type View struct {
	Version string
	Host    string
	Status  string // the text of thermo-netd, with its colours
	Figures Figures
	Input   *Input
}

func (v View) emergency() bool { return strings.Contains(v.Status, "Emergency") }

func label(colour, s string) part { return part{colour, fmt.Sprintf("%-10s", s)} }

// bar shows a share of 100. Its colour only helps the eye: the number follows.
func bar(percent float64, w int) line {
	full := min(max(int(percent*float64(w)/100+0.5), 0), w)
	c := green
	if percent >= 90 {
		c = red
	} else if percent >= 70 {
		c = yellow
	}
	return line{{c, strings.Repeat("█", full)}, {"", strings.Repeat("░", w-full)}}
}

func bytes(n float64) string {
	for _, u := range []string{"B", "KB", "MB", "GB"} {
		if n < 1000 {
			if u == "B" || n >= 100 {
				return fmt.Sprintf("%.0f %s", n, u)
			}
			return fmt.Sprintf("%.1f %s", n, u)
		}
		n /= 1024
	}
	return fmt.Sprintf("%.1f TB", n)
}

func bits(n float64) string {
	n /= 1000
	for _, u := range []string{"kbit/s", "Mbit/s"} {
		if n < 1000 {
			if n >= 100 || n == 0 {
				return fmt.Sprintf("%.0f %s", n, u)
			}
			return fmt.Sprintf("%.1f %s", n, u)
		}
		n /= 1000
	}
	return fmt.Sprintf("%.2f Gbit/s", n)
}

// graph draws the newest values as columns of half blocks.
func graph(values []float64, top float64, w, h int) []string {
	values = values[max(0, len(values)-w):]
	out := make([]string, h)
	for y := range out {
		b := strings.Repeat(" ", w-len(values))
		for _, v := range values {
			n := int(v*float64(2*h)/top + 0.5)
			if v > 0 && n == 0 {
				n = 1
			}
			switch below := 2 * (h - 1 - y); {
			case n >= below+2:
				b += "█"
			case n == below+1:
				b += "▄"
			default:
				b += " "
			}
		}
		out[y] = b
	}
	return out
}

// draw is the whole screen: h lines of less than w columns, and where the
// cursor belongs, both counted from 1.
func draw(v View, w, h int) (rows []string, row, column int) {
	w-- // the last column would make some terminals wrap
	name := "THERMOPYLAE OS"
	if v.Version != "" {
		name += " V" + strings.ToUpper(v.Version)
	}
	head := title(name, w, max(h/4, 5))
	if len(head) == 1 { // a long version: its number is in the line below too
		head = title("THERMOPYLAE OS", w, max(h/4, 5))
	}
	if h < 20 {
		head = []string{name}
	}
	var top []line
	for _, t := range head {
		top = append(top, line{{cyan, t}})
	}

	f := v.Figures
	bw := min(max(w/4, 10), 50)
	stat := func(c, l string, percent float64, rest string) line {
		return append(append(line{label(c, l)}, bar(percent, bw)...), part{"", fmt.Sprintf(" %3.0f %%   %s", percent, rest)})
	}
	var figures []line
	cpu := fmt.Sprintf("%d cores", len(f.Cores))
	if len(f.Cores) == 1 {
		cpu = "1 core"
	}
	if f.Temp != nil {
		cpu += fmt.Sprintf("   %.0f °C", *f.Temp)
	}
	if !f.Measured {
		cpu = "measuring"
	}
	figures = append(figures, stat(green, "CPU", f.CPU, cpu))
	if f.Total > 0 {
		figures = append(figures, stat(green, "Memory", float64(f.Used)*100/float64(f.Total), bytes(float64(f.Used))+" used, "+bytes(float64(f.Total-f.Used))+" free"))
	}
	for _, s := range f.Space {
		if s.Used+s.Free > 0 {
			figures = append(figures, stat(green, short(s.Name), float64(s.Used)*100/float64(s.Used+s.Free), bytes(float64(s.Used))+" used, "+bytes(float64(s.Free))+" free"))
		}
	}
	figures = append(figures, line{label(green, "Disk"), {"", fmt.Sprintf("read %-11s %5.0f IOPS    write %-11s %5.0f IOPS", bytes(f.Read)+"/s", f.ReadIO, bytes(f.Write)+"/s", f.WriteIO)}})
	var ports []line
	for _, p := range f.Ports {
		if p.Up {
			ports = append(ports, line{label(violet, short(p.Name)), {"", fmt.Sprintf("in   %-13s out %s", bits(p.In), bits(p.Out))}})
		} else if strings.HasPrefix(p.Name, "wan") {
			ports = append(ports, line{label(violet, short(p.Name)), {red, "no cable"}})
		}
	}

	var status []line
	for s := range strings.Lines(v.Status) {
		if l := parse(strings.TrimRight(s, "\n")); len(l) > 0 {
			status = append(status, l)
		}
	}
	if len(status) > 0 { // name, version, slot, uptime
		top = append(top, status[0])
		status = status[1:]
	}

	// The end: the emergency key, the login, and one line for the password.
	end := []line{v.Input.hint(v.emergency()), {{"", v.Host + " login: " + v.Input.Name}}, nil}

	// What a small screen has no room for goes in this order: ports after the
	// fourth, then what is least urgent of the status.
	room := h - len(top) - len(figures) - len(end)
	ports = ports[:min(len(ports), max(room/2, min(len(ports), 1), 0))]
	room -= len(ports)
	status = fit(status, max(room, 0))
	room -= len(status)

	body := append(append([]line{}, figures...), ports...)
	gap := func(l []line) []line {
		if room > 0 && len(l) > 0 {
			room--
			return append([]line{nil}, l...)
		}
		return l
	}
	body = gap(body)
	status = gap(status)
	if room >= 8 && f.Measured {
		body = append(body, traffic(f, w, min(room-3, h/4))...)
		room -= min(room-3, h/4) + 2
	}
	for ; room > 0; room-- {
		status = append(status, nil)
	}
	all := append(append(append(top, body...), status...), end...)
	if len(all) > h { // a tiny window: the login matters most
		all = all[len(all)-h:]
	}
	for _, l := range all {
		rows = append(rows, l.cut(w))
	}
	return rows, len(rows) - 1, min(width(end[1].text()), w-1) + 1
}

func short(s string) string {
	if r := []rune(s); len(r) > 9 {
		return string(r[:9])
	}
	return s
}

// traffic is the graph of the internet ports, in and out side by side.
func traffic(f Figures, w, h int) []line {
	each := (w - 3) / 2
	var peak [2]float64
	for i, l := range [][]float64{f.InHistory, f.OutHistory} {
		for _, x := range l[max(0, len(l)-each):] {
			peak[i] = max(peak[i], x)
		}
	}
	in, out := graph(f.InHistory, max(peak[0], 1e5), each, h), graph(f.OutHistory, max(peak[1], 1e5), each, h)
	l := []line{nil, {{blue, fmt.Sprintf("%-*s   ", each, "Internet in, at most "+bits(peak[0]))}, {violet, "Internet out, at most " + bits(peak[1])}}}
	for i := range in {
		l = append(l, line{{blue, in[i]}, {"", "   "}, {violet, out[i]}})
	}
	return l
}

// fit keeps n lines: warnings and the web address before the rest.
func fit(l []line, n int) []line {
	if len(l) <= n {
		return l
	}
	urgent := func(l line) bool {
		switch strings.Fields(l.text() + " .")[0] {
		case "Network", "VPN", "Internet", "Service", "Support", "Update", "Testing":
			return false
		}
		return true
	}
	keep := make([]bool, len(l))
	for _, want := range []bool{true, false} {
		for i := range l {
			if n > 0 && urgent(l[i]) == want {
				keep[i] = true
				n--
			}
		}
	}
	var out []line
	for i := range l {
		if keep[i] {
			out = append(out, l[i])
		}
	}
	return out
}
