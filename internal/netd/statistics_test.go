package netd

import (
	"os"
	"testing"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/load"
	"github.com/comfuzio/thermopylae-os/internal/store"
	"github.com/comfuzio/thermopylae-os/internal/traffic"
)

func TestStatistics(t *testing.T) {
	dir, v := t.TempDir(), 12.5
	begin := func() *Daemon {
		d := New(store.Store{Dir: dir})
		d.traffic = traffic.New()
		return d
	}
	stored := &statistics{Saved: time.Now().Add(-10 * time.Minute), Load: load.State{Minutes: [][3]*float64{{&v, &v, nil}}},
		Traffic: traffic.State{Seconds: 3600, Days: map[int64]map[string][2]uint64{0: {"02:00:00:00:00:05": {9, 1}}}}}
	d := begin()
	if err := storeStatistics(d.statisticsFile(), stored); err != nil {
		t.Fatal(err)
	}
	d.saveStatistics() // stopped before it has read them
	d.readStatistics()
	d.saveStatistics()
	d = begin()
	d.readStatistics()
	h, err := d.Load(0)
	if err != nil || len(h.CPU) != 11 || *h.CPU[0] != 12.5 || h.CPU[10] != nil {
		t.Errorf("%+v, %v", h, err)
	}
	if u, err := d.Usage(7 * 24); err != nil || len(u.Devices) != 1 || u.Devices[0].Down != 9 || time.Since(u.Since).Round(time.Minute) != 70*time.Minute {
		t.Errorf("%+v, %v", u, err)
	}
	for _, hours := range []int{-24, 2, 25, 366 * 24} {
		if _, err := d.Load(hours); err == nil {
			t.Errorf("load of %d hours", hours)
		}
		if _, err := d.Usage(hours); err == nil {
			t.Errorf("usage of %d hours", hours)
		}
	}
	if err := d.ClearStatistics(); err != nil {
		t.Fatal(err)
	}
	d = begin()
	d.readStatistics()
	h, _ = d.Load(24)
	if u, _ := d.Usage(24 * 7); len(h.CPU) != 0 || len(u.Devices) != 0 {
		t.Errorf("cleared, and still there: %+v %+v", h, u)
	}
	os.WriteFile(d.statisticsFile(), []byte("damaged"), 0o600)
	if d.readStatistics(); !d.measures {
		t.Error("a damaged file stops the statistics")
	}
}

func TestStatisticsDays(t *testing.T) {
	d := New(store.Store{Dir: t.TempDir()})
	d.cfg = &config.Config{StatisticsDays: 7}
	d.state.Mode, d.state.Gen = "normal", 5
	if n := d.statisticsDays(); n != config.MaxStatisticsDays {
		t.Errorf("not confirmed, and only %d days stay", n)
	}
	d.state.Gen = d.Store.Confirmed()
	if n := d.statisticsDays(); n != 7 {
		t.Errorf("%d days", n)
	}
	if d.cfg.StatisticsDays = 0; d.statisticsDays() != 30 {
		t.Error("30 days if nothing is chosen")
	}
}
