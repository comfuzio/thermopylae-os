package load

import (
	"os"
	"path/filepath"
	"testing"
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
	if n := r.History().Now; n.Measured || n.Used != 1000*1024 || n.Total != 4000*1024 || n.Up != 93 || n.Temp == nil || *n.Temp != 51.5 {
		t.Errorf("%+v", n)
	}
	// 100 more, 25 of them busy. Waiting for the disk is not.
	write(t, r.Root, map[string]string{"proc/stat": "cpu  115 0 110 765 110 0 0 0 0 0"})
	r.sample()
	if n := r.History().Now; !n.Measured || n.CPU != 25 {
		t.Errorf("%+v", n)
	}
	r.minute(0)
	r.minute(2) // two minutes lost, and nothing measured in this one
	h := r.History()
	if len(h.CPU) != 4 || *h.CPU[0] != 25 || *h.Memory[0] != 25 || *h.Temp[0] != 51.5 || h.CPU[1] != nil || h.CPU[3] != nil || h.Step != 60 {
		t.Errorf("%+v", h)
	}
	r.minute(5000)
	if h = r.History(); len(h.CPU) != keep {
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
