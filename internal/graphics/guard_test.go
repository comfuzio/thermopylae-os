package graphics

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestGuard(t *testing.T) {
	g := &Guard{Limits: Usual}
	now := time.Unix(1_800_000_000, 0)
	// look gives one temperature for a time, and returns the states it went through.
	look := func(temp float64, d time.Duration) string {
		var seen []string
		for end := now.Add(d); now.Before(end); now = now.Add(Every) {
			var p *float64
			if temp > 0 {
				p = &temp
			}
			if g.Look(now, p) {
				seen = append(seen, string(g.State))
			}
		}
		return strings.Join(seen, " ")
	}
	for i, x := range []struct {
		temp float64
		d    time.Duration
		want string
	}{
		{84.9, time.Hour, ""},               // warm, but allowed
		{99, 2 * Every, ""},                 // a moment
		{60, Every, ""},                     //
		{99, 2 * Every, ""},                 // it counts from the start again
		{84, Every, ""},                     //
		{85, 3 * Every, "slow"},             //
		{94.9, time.Hour, ""},               // slow is enough
		{75, time.Hour, ""},                 // not cool enough for full speed
		{74, 59 * time.Second, ""},          //
		{74, 4 * time.Second, "normal"},     //
		{95, 3 * Every, "stopped"},          // at once, without the step between
		{74, 4 * time.Minute, ""},           //
		{76, Every, ""},                     // the time starts again
		{74, 5 * time.Minute, ""},           //
		{74, Every, "slow"},                 // it may start again, slowly
		{74, time.Minute + Every, "normal"}, //
		{0, 2 * Every, ""},                  // the sensor is gone
		{0, Every, "stopped"},               //
		{0, time.Hour, ""},                  // and never back without one
	} {
		if got := look(x.temp, x.d); got != x.want {
			t.Errorf("%d: %.1f °C for %v: %q, want %q", i, x.temp, x.d, got, x.want)
		}
	}
	if !g.Blind {
		t.Error("it does not say that the sensor is gone")
	}
}

func TestLimits(t *testing.T) {
	for in, want := range map[string]Limits{
		"":                            Usual,
		"mhz=300\nslow=80\nstop=90\n": {300, 80, 90, 75, 5 * time.Minute},
		"stop=120\nslow=110\n":        {450, 95, 95, 75, 5 * time.Minute}, // never above 95
		"mhz=x\nback=-3\nslow=0\n":    Usual,
		"slow=70\nback=20\n":          {450, 70, 95, 70, 20 * time.Second},
	} {
		root := t.TempDir()
		os.MkdirAll(root+"/usr/share/thermopylae", 0o755)
		os.WriteFile(root+"/usr/share/thermopylae/graphics", []byte("module=i915\n"+in), 0o644)
		if d := Supported(root); d.Limits != want || d.Module != "i915" || d.Name != "i915" {
			t.Errorf("%q: %+v, want %+v", in, d, want)
		}
	}
}

func TestSpeed(t *testing.T) {
	root, d := t.TempDir(), Supported(t.TempDir())
	if _, err := SetSpeed(root, d, 450); !errors.Is(err, ErrSpeed) {
		t.Error(err)
	}
	gt := filepath.Join(root, "sys/class/drm/card1/gt/gt0")
	put := func(name string, n int) {
		os.WriteFile(gt+"/rps_"+name+"_freq_mhz", []byte(strconv.Itoa(n)+"\n"), 0o644)
	}
	is := func(want string) {
		t.Helper()
		got := ""
		for _, n := range []string{"min", "boost", "max"} {
			b, _ := os.ReadFile(gt + "/rps_" + n + "_freq_mhz")
			got += strings.TrimSpace(string(b)) + " "
		}
		if strings.TrimSpace(got) != want {
			t.Errorf("%s, want %s", got, want)
		}
	}
	chip(t, root, "card1", "i915")
	os.MkdirAll(gt, 0o755)
	put("RPn", 100)
	put("RP0", 750)
	put("min", 300)
	put("max", 750)
	put("boost", 750)
	for _, x := range []struct {
		ask, get int
		now      string
	}{{450, 450, "100 450 450"}, {0, 100, "100 100 100"}, {2000, 750, "100 750 750"}} {
		if n, err := SetSpeed(root, d, x.ask); n != x.get || err != nil {
			t.Errorf("%d: %d %v", x.ask, n, err)
		}
		is(x.now)
	}
	// Another chip is left alone.
	if _, err := SetSpeed(root, Driver{Name: "nouveau"}, 450); !errors.Is(err, ErrSpeed) {
		t.Error(err)
	}
	is("100 750 750")
}
