package load

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func write(t *testing.T, root string, files map[string]string) {
	for name, text := range files {
		p := filepath.Join(root, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRecorder(t *testing.T) {
	r := &Recorder{Root: filepath.ToSlash(t.TempDir())}
	write(t, r.Root, map[string]string{
		"proc/stat":                          "cpu  100 0 100 700 100 0 0 0 0 0\ncpu0 1 1 1 1",
		"proc/meminfo":                       "MemTotal:        4000 kB\nMemFree:          100 kB\nMemAvailable:    3000 kB",
		"proc/uptime":                        "93.50 100.00",
		"sys/class/hwmon/hwmon0/name":        "acpitz",
		"sys/class/hwmon/hwmon0/temp1_input": "99000",
		"sys/class/hwmon/hwmon1/name":        "coretemp",
		"sys/class/hwmon/hwmon1/temp1_input": "48000",
		"sys/class/hwmon/hwmon1/temp2_input": "51500",
	})
	r.sample()
	if n := r.History(1).Now; n.Measured || n.Used != 1000*1024 || n.Total != 4000*1024 || n.Up != 93 || n.Temp == nil || *n.Temp != 51.5 {
		t.Errorf("%+v", n)
	}
	// 100 more, 25 of them busy. Waiting for the disk is not.
	write(t, r.Root, map[string]string{"proc/stat": "cpu  115 0 110 765 110 0 0 0 0 0"})
	r.sample()
	if n := r.History(1).Now; !n.Measured || n.CPU != 25 {
		t.Errorf("%+v", n)
	}
	r.minute(0)
	r.minute(2) // two minutes lost, and nothing measured in this one
	h := r.History(1)
	if len(h.CPU) != 4 || *h.CPU[0] != 25 || *h.Memory[0] != 25 || *h.Temp[0] != 51.5 || h.CPU[1] != nil || h.CPU[3] != nil || h.Step != 60 {
		t.Errorf("%+v", h)
	}
	r.minute(5000)
	if h = r.History(1); len(h.CPU) != keep {
		t.Errorf("%d minutes kept", len(h.CPU))
	}
}

func TestTemperature(t *testing.T) {
	r := &Recorder{Root: filepath.ToSlash(t.TempDir())}
	if x := r.temperature(); x != nil {
		t.Errorf("a virtual machine: %v", *x)
	}
	write(t, r.Root, map[string]string{"sys/class/thermal/thermal_zone0/type": "acpitz", "sys/class/thermal/thermal_zone0/temp": "27800"})
	if x := r.temperature(); x != nil {
		t.Errorf("not of the processor: %v", *x)
	}
	write(t, r.Root, map[string]string{"sys/class/thermal/thermal_zone1/type": "cpu-thermal", "sys/class/thermal/thermal_zone1/temp": "62277"})
	if x := r.temperature(); x == nil || *x != 62.277 {
		t.Errorf("a small board: %v", x)
	}
}

func TestDays(t *testing.T) {
	r := &Recorder{}
	hour := func(cpu, temp float64) {
		for i := range 60 {
			v := cpu + float64(i%2)*10 // average cpu+5
			r.add(point{&v, &cpu, &temp})
		}
	}
	for i := range 48 {
		hour(float64(i), 40+float64(i%3))
	}
	h := r.History(7)
	if h.Step != 3600 || len(h.CPU) != 48 || *h.CPU[47] != 52 || *h.Memory[0] != 0 || *h.Temp[47] != 42 {
		t.Fatalf("%+v", h)
	}
	if h = r.History(1); h.Step != 60 || len(h.CPU) != keep {
		t.Errorf("a day has its minutes: %d, %d", h.Step, len(h.CPU))
	}

	// Through a file, after 90 minutes without power.
	r.add(point{})
	b, _ := json.Marshal(r.State(1000))
	var s State
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	r = &Recorder{}
	r.Restore(s, 90*time.Minute)
	h, long := r.History(1), r.History(7)
	if n := len(h.CPU); n != keep || h.CPU[n-90] != nil || h.CPU[n-91] != nil || h.CPU[n-92] == nil {
		t.Errorf("the pause is not empty: %d", n)
	}
	if len(long.CPU) != 49 || long.CPU[48] != nil || *long.CPU[47] != 52 || time.Now().Unix()-long.To < 31*60-1 || time.Now().Unix()-long.To > 31*60+1 {
		t.Errorf("%d hours, to %d", len(long.CPU), long.To)
	}

	if s = r.State(1); len(s.Hours) != 0 || len(r.History(7).CPU) != 0 {
		t.Error("one day needs no hours")
	}
	for range 365 * 24 {
		hour(20, 50)
	}
	if h = r.History(365); len(h.CPU) == 0 || len(h.CPU) > maxValues || h.Step != 7*3600 || *h.CPU[0] != 25 {
		t.Errorf("a year: %d values of %d s", len(h.CPU), h.Step)
	}
	if s = r.State(2); len(s.Hours) != 48 {
		t.Errorf("%d hours for 2 days", len(s.Hours))
	}
	if r.Clear(); len(r.History(1).CPU)+len(r.History(9).CPU) != 0 {
		t.Error("not cleared")
	}
	r.Restore(State{Part: -5}, 100*365*24*time.Hour) // nonsense
	if len(r.hours) > (MaxDays+30)*24 {
		t.Error("too long")
	}
}
