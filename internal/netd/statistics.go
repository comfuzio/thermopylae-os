package netd

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/load"
	"github.com/comfuzio/thermopylae-os/internal/traffic"
)

// The load and the traffic of devices are counted in memory and written now and
// then, so a power cut costs a few minutes of them and the disk is not worn. The
// latency has files of its own, see pings.go. What devices ask the DNS server
// stays in memory: the names say much more about people than sums do.

const saveEvery = 15 * time.Minute

// largest is the most that is read back, unpacked. A year of many devices is
// far below.
const largest = 256 << 20

type statistics struct {
	Saved      time.Time     `json:"saved"`
	Load       load.State    `json:"load"`
	Traffic    traffic.State `json:"traffic"`
	Interfaces ifState       `json:"interfaces"`
}

func (d *Daemon) statisticsFile() string { return filepath.Join(d.Store.Dir, "statistics.json.gz") }

// statisticsDays is how much may stay. While a change is not confirmed, nothing
// is dropped: it could be undone. Nor during a change, which a restart of the
// router must not wait for.
func (d *Daemon) statisticsDays() int {
	if !d.mu.TryLock() {
		return config.MaxStatisticsDays
	}
	defer d.mu.Unlock()
	if d.cfg == nil || d.state.Mode != "normal" || d.state.Gen != d.Store.Confirmed() {
		return config.MaxStatisticsDays
	}
	return d.cfg.KeepStatistics()
}

// readStatistics continues what was stored. A damaged file costs its contents.
func (d *Daemon) readStatistics() {
	d.stats.Lock()
	defer d.stats.Unlock()
	s, err := loadStatistics(d.statisticsFile())
	if err == nil {
		// A clock that is behind, as without a battery, makes the pause look shorter.
		ago := max(0, time.Since(s.Saved))
		d.load.Restore(s.Load, ago)
		d.traffic.Restore(s.Traffic, ago)
		if d.iface != nil {
			d.iface.Restore(s.Interfaces)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		log.Printf("statistics begin again: %v", err)
	}
	d.measures = true
}

func loadStatistics(file string) (*statistics, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	// The whole file, so that its checksum is looked at.
	b, err := io.ReadAll(io.LimitReader(z, largest))
	if err != nil {
		return nil, err
	}
	var s statistics
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

func (d *Daemon) saveStatistics() {
	d.stats.Lock()
	defer d.stats.Unlock()
	if err := d.writeStatistics(); err != nil {
		log.Printf("statistics: %v", err)
	}
}

// writeStatistics replaces the file. The caller holds stats.
func (d *Daemon) writeStatistics() error {
	if !d.measures {
		return nil // or a stop during the start would store nothing over everything
	}
	days := d.statisticsDays()
	var ifs ifState
	if d.iface != nil {
		ifs = d.iface.State()
	}
	return storeStatistics(d.statisticsFile(), &statistics{time.Now().Round(0), d.load.State(days), d.traffic.State(days), ifs})
}

func storeStatistics(file string, s *statistics) error {
	tmp := file + ".new"
	os.Remove(tmp) // one that is there would keep its mode
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	z := gzip.NewWriter(f)
	if err := errors.Join(json.NewEncoder(z).Encode(s), z.Close(), f.Sync(), f.Close()); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, file)
}

// ClearStatistics forgets the load, the traffic, the latency and the counts of
// DNS questions, in memory and on disk.
func (d *Daemon) ClearStatistics() error {
	d.stats.Lock()
	defer d.stats.Unlock()
	d.load.Clear()
	d.traffic.Clear()
	if d.iface != nil {
		d.iface.Clear()
	}
	d.counts.clear()
	log.Print("the statistics were cleared, asked by hand")
	return errors.Join(d.Pings.Clear(), d.writeStatistics())
}
