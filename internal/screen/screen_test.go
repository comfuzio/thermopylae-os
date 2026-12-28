package screen

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var ansi = regexp.MustCompile("\x1b\\[[0-9;]*m")

const status = "\x1b[1mthermopylae-os 0.2.1\x1b[0m (slot A), up 2 days\n" +
	"\x1b[1;33mTesting\x1b[0m   early access: not for production, keep another router ready\n" +
	"\x1b[1;36mInternet\x1b[0m  wan1   198.51.100.2/24      \x1b[1;32mup\x1b[0m\n" +
	"\x1b[1;34mNetwork\x1b[0m   home   10.0.10.1/24         DHCP 12 devices\n" +
	"\x1b[1;34mNetwork\x1b[0m   iot    10.0.20.1/24         DHCP 3 devices\n" +
	"\x1b[1;34mNetwork\x1b[0m   guest  10.0.30.1/24         DHCP 1 device\n" +
	"\x1b[1;32mWeb\x1b[0m       https://10.0.10.1\n" +
	"\x1b[1;33mWarning\x1b[0m   wan2 is down: no answer to DHCP \\\\ requests\n"

func view(in *Input) View {
	t := 55.0
	f := Figures{CPU: 23, Cores: []float64{20, 30, 22, 20}, Used: 1100 << 20, Total: 7700 << 20, Temp: &t, Measured: true,
		Space: []Space{{"Storage", 4 << 30, 107 << 30}}, Read: 1.3e6, ReadIO: 35, Write: 4e5, WriteIO: 12,
		Ports: []Port{{"wan1", true, 1.23e8, 9.1e6}, {"wan2", false, 0, 0}, {"lan1", true, 9e6, 1.2e8}, {"lan2", true, 1e4, 0}, {"lan3", false, 0, 0}}}
	for i := range 200 {
		f.InHistory, f.OutHistory = append(f.InHistory, float64(i%37)*3e6), append(f.OutHistory, float64(i%11)*1e6)
	}
	return View{Version: "0.2.1", Host: "gate", Status: status, Figures: f, Input: in}
}

func TestDraw(t *testing.T) {
	for _, s := range [][2]int{{80, 24}, {80, 25}, {100, 37}, {128, 48}, {160, 50}, {240, 67}, {60, 15}, {40, 10}, {20, 5}, {8, 3}} {
		w, h := s[0], s[1]
		rows, row, col := draw(view(&Input{Name: "admin"}), w, h)
		if os.Getenv("SHOW") != "" {
			fmt.Printf("--- %dx%d\n%s\n", w, h, strings.Join(rows, "\n"))
		}
		if len(rows) != h && h > 3 || row < 1 || row > h || col < 1 || col > w {
			t.Fatalf("%dx%d: %d rows, cursor %d,%d", w, h, len(rows), row, col)
		}
		for i, r := range rows {
			if p := ansi.ReplaceAllString(r, ""); width(p) >= w || strings.ContainsRune(p, 0x1b) {
				t.Errorf("%dx%d row %d is %d wide: %q", w, h, i+1, width(p), p)
			}
		}
		all := ansi.ReplaceAllString(strings.Join(rows, "\n"), "")
		if w >= 40 && !strings.HasPrefix(ansi.ReplaceAllString(rows[row-1], ""), "gate login: admin") {
			t.Errorf("%dx%d: no login: %q", w, h, rows[row-1])
		}
		if w >= 80 {
			for _, x := range []string{"█", "slot A), up 2 days", "23 %   4 cores   55 °C", "Memory", "1.1 GB used, 6.4 GB free", "107 GB free", "35 IOPS", "12 IOPS",
				"in   123 Mbit/s    out 9.1 Mbit/s", "no cable", "https://10.0.10.1", `no answer to DHCP \ requests`, "F9  Under attack?"} {
				if !strings.Contains(all, x) {
					t.Errorf("%dx%d: %q is missing in\n%s", w, h, x, all)
				}
			}
			if strings.Contains(all, "lan3") {
				t.Error("an empty port is shown")
			}
		}
	}
}

// The large letters take about a quarter of the screen.
func TestTitle(t *testing.T) {
	for _, x := range []struct{ w, h, rows int }{{79, 24, 5}, {159, 50, 10}, {127, 48, 7}, {239, 67, 15}, {70, 24, 1}} {
		if got := title("THERMOPYLAE OS V0.2.1", x.w, max(x.h/4, 5)); len(got) != x.rows {
			t.Errorf("%dx%d: %d rows, want %d", x.w, x.h, len(got), x.rows)
		}
	}
	for _, r := range "THERMOPYLAE OS V0123456789." {
		for _, f := range []map[rune][]string{small, large} {
			for _, g := range f[r] {
				if len(f[r]) != len(f[' ']) || len(g) != len(f[r][0]) {
					t.Errorf("%c is not even", r)
				}
			}
			if f[r] == nil {
				t.Errorf("%c is missing", r)
			}
		}
	}
	rows, _, _ := draw(View{Version: "0.2.0.12", Host: "gate", Status: status, Input: &Input{}}, 80, 24)
	if !strings.Contains(rows[0], "█") {
		t.Error("a long version leaves no large letters")
	}
}

func TestNothingMovesTheCursor(t *testing.T) {
	l := parse("a\x1b[2Jb\x1b[1;1Hc\x07\x1b]0;x\x1b[1;31mred\x1b[0m\x1b[")
	if s := l.cut(99); strings.Contains(s, "\x1b[2J") || strings.Contains(s, "H") || strings.Contains(s, "\x07") || !strings.Contains(s, "\x1b[1;31mred\x1b[0m") {
		t.Errorf("%q", s)
	}
}

func TestKeys(t *testing.T) {
	now := time.Now()
	type step struct {
		typed string
		want  Action
	}
	for name, x := range map[string]struct {
		steps []step
		left  string
	}{
		"login":              {[]step{{"adm", None}, {"inx\x7f\r", Login}}, "admin"},
		"an option":          {[]step{{"-froot\r", None}}, ""},
		"spaces are dropped": {[]step{{"a b\r", Login}}, "ab"},
		"nothing":            {[]step{{"\r\r", None}}, ""},
		"arrows":             {[]step{{"a\x1b[A\x1bOB\x1b[[Ab\r", Login}}, "ab"},
		"clear":              {[]step{{"abc\x15d", None}}, "d"},
		"emergency":          {[]step{{"\x1b[20~", None}, {"y", Emergency}}, ""},
		"held down":          {[]step{{"\x1b[20~\x1b[20~\x1b[20~", None}, {"\x1b[20~", None}, {"Y", Emergency}}, ""},
		"in pieces":          {[]step{{"\x1b", None}, {"[2", None}, {"0~", None}, {"y", Emergency}}, ""},
		"no":                 {[]step{{"\x1b[20~n", None}, {"y", None}}, "y"},
		"enter is no":        {[]step{{"\x1b[20~\r", None}}, ""},
		"other keys":         {[]step{{"\x1b[19~\x1b[21~y", None}}, "y"},
		"the size":           {[]step{{"\x1b[52;170R", None}}, ""},
	} {
		i := &Input{}
		for n, s := range x.steps {
			if got := i.Type(s.typed, now, false); got != s.want {
				t.Errorf("%s, step %d: %v", name, n, got)
			}
		}
		if i.Name != x.left {
			t.Errorf("%s: %q is left", name, i.Name)
		}
		if name == "the size" && (i.Rows != 52 || i.Cols != 170) {
			t.Error("the size was not read")
		}
	}

	i := &Input{}
	i.Type("\x1b[20~", now, false)
	if !strings.Contains(i.hint(false).text(), "Y = yes") {
		t.Error("it does not ask")
	}
	if i.Type("y", now.Add(16*time.Second), false) != None {
		t.Error("an old question was answered")
	}
	i = &Input{}
	if i.Type("\x1b[20~y", now, true) != None || !strings.Contains(i.hint(true).text(), "emergency off") && i.note == "" {
		t.Error("an emergency was started twice")
	}
}

func TestMeter(t *testing.T) {
	root := t.TempDir()
	put := func(name, text string) {
		p := filepath.Join(root, name)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("proc/meminfo", "MemTotal: 1000 kB\nMemAvailable: 400 kB")
	put("proc/stat", "cpu  0 0 0 0 0 0 0 0\ncpu0 0 0 0 0 0 0 0 0\ncpu1 0 0 0 0 0 0 0 0\nintr 5")
	for _, d := range []string{"block/sda", "net/wan1", "net/lan1"} {
		put("sys/"+d[:strings.Index(d, "/")]+"/"+filepath.Base(d)+"/device", "")
		_ = d
	}
	put("sys/class/net/wan1/device", "")
	put("sys/class/net/lan1/device", "")
	put("sys/class/net/br0/statistics/rx_bytes", "5")
	set := func(stat, wan, lan string) {
		put("sys/block/sda/stat", stat)
		put("sys/class/net/wan1/statistics/rx_bytes", wan)
		put("sys/class/net/lan1/statistics/tx_bytes", lan)
	}
	put("sys/class/net/wan1/carrier", "1")
	set("10 0 100 0 20 0 200 0", "1000", "5000")
	m := Meter{Root: root}
	now := time.Now()
	if f := m.Measure(now); f.Measured || f.Used != 600<<10 || len(f.Ports) != 2 || f.Ports[0].Name != "wan1" || !f.Ports[0].Up || f.Ports[1].Up {
		t.Fatalf("%+v", f)
	}
	put("proc/stat", "cpu  50 0 0 150 0 0 0 0\ncpu0 50 0 0 50 0 0 0 0\ncpu1 0 0 0 100 0 0 0 0")
	set("30 0 104 0 24 0 208 0", "3000", "10") // the port lan1 was plugged in anew
	f := m.Measure(now.Add(2 * time.Second))
	if !f.Measured || f.CPU != 25 || len(f.Cores) != 2 || f.Cores[0] != 50 || f.ReadIO != 10 || f.Read != 1024 || f.WriteIO != 2 || f.Write != 2048 {
		t.Errorf("%+v", f)
	}
	if f.Ports[0].In != 8000 || f.Ports[1].Out != 0 || f.InHistory[0] != 8000 {
		t.Errorf("%+v", f.Ports)
	}
}
