package ping

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func clock(t0 time.Time) (func() time.Time, func(time.Duration)) {
	now := t0
	return func() time.Time { return now }, func(d time.Duration) { now = now.Add(d) }
}

func open(t *testing.T, dir string) *Store {
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

var start = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

func TestAddRead(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	now, tick := clock(start)
	s.now = now
	k := Key{"wan1", "9.9.9.9"}
	// Ten minutes: 10 ms and 30 ms in turn, every fifth ping lost.
	for i := range 300 {
		rtt := 10.0
		if i%2 == 1 {
			rtt = 30
		}
		s.Add(Sample{Key: k, RTT: rtt, Lost: i%5 == 4})
		tick(2 * time.Second)
	}
	h, err := s.Read("1h", []Want{{k, "wan"}, {Key{"wan1", "gateway"}, "wan"}})
	if err != nil {
		t.Fatal(err)
	}
	if h.Step != 6 || len(h.Series) != 2 || len(h.Series[1].Points) != 0 {
		t.Fatalf("step %d, series %+v", h.Step, h.Series)
	}
	sent, lost := 0, 0
	for _, p := range h.Series[0].Points {
		sent, lost = sent+p.Sent, lost+p.Lost
		if p.Max != 30 && p.Max != 10 {
			t.Fatalf("max %v", p.Max)
		}
	}
	if sent != 300 || lost != 60 {
		t.Fatalf("sent %d lost %d", sent, lost)
	}
	// The day's view uses minutes: 30 pings each, the jitter is 20 ms.
	h, _ = s.Read("1d", []Want{{k, "wan"}})
	p := h.Series[0].Points
	if h.Step != 120 || len(p) != 5 || p[0].Sent != 60 || p[0].Lost != 12 || p[0].Jitter != 20 || p[0].RTT < 10 || p[0].RTT > 30 {
		t.Fatalf("step %d points %+v", h.Step, p)
	}
	if h, _ := s.Read("1y", []Want{{k, "wan"}}); h.Step != 44100 || len(h.Series[0].Points) != 1 || h.Series[0].Points[0].Sent != 300 {
		t.Fatalf("year %+v", h)
	}
	if _, err := s.Read("2h", nil); err == nil {
		t.Fatal("an unknown range was taken")
	}
}

func TestRestart(t *testing.T) {
	dir := t.TempDir()
	now, tick := clock(start)
	k := Key{"vpn0", "86.54.11.100"}
	for range 3 {
		s := open(t, dir)
		s.now = now
		for range 10 {
			s.Add(Sample{Key: k, RTT: 5})
			tick(2 * time.Second)
		}
		s.Close()
	}
	s := open(t, dir)
	s.now = now
	h, _ := s.Read("1d", []Want{{k, "vpn"}})
	sent := 0
	for _, p := range h.Series[0].Points {
		sent += p.Sent
	}
	if sent != 30 {
		t.Fatalf("after restarts %d pings, want 30", sent)
	}
	fi, _ := os.Stat(filepath.Join(dir, k.file()))
	if fi.Size() != FileSize {
		t.Fatalf("size %d", fi.Size())
	}
}

func TestClear(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	s.now, _ = clock(start)
	k := Key{"wan1", "gateway"}
	add := func() int {
		s.Add(Sample{Key: k, RTT: 5})
		h, err := s.Read("1h", []Want{{k, "wan"}})
		if err != nil || len(h.Series[0].Points) != 1 {
			t.Fatalf("%+v, %v", h, err)
		}
		return h.Series[0].Points[0].Sent
	}
	os.WriteFile(filepath.Join(dir, "old~gateway.ring"), []byte("of a connection that is gone"), 0o600)
	add()
	if n := add(); n != 2 {
		t.Errorf("%d pings", n)
	}
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	if l, _ := filepath.Glob(filepath.Join(dir, "*")); len(l) != 0 {
		t.Errorf("still there: %v", l)
	}
	if n := add(); n != 1 {
		t.Errorf("%d pings after clearing", n)
	}
}

func TestWrapAround(t *testing.T) {
	s := open(t, t.TempDir())
	now, tick := clock(start)
	s.now = now
	k := Key{"wan1", "gateway"}
	s.Add(Sample{Key: k, RTT: 99})
	tick(time.Hour) // the same slot of the 2 s ring, an hour later
	s.Add(Sample{Key: k, RTT: 1})
	h, _ := s.Read("1h", []Want{{k, "wan"}})
	if p := h.Series[0].Points; len(p) != 1 || p[0].RTT != 1 {
		t.Fatalf("an hour old ping is still in the hour: %+v", p)
	}
}

// The health check adds pings while the history is saved to a slow disk.
func TestSlowDisk(t *testing.T) {
	s := open(t, t.TempDir())
	now, tick := clock(start)
	s.now = now
	k := Key{"wan1", "9.9.9.9"}
	s.Add(Sample{Key: k, RTT: 10})
	saving, end := make(chan bool), make(chan bool)
	toDisk = func(f *os.File) error { saving <- true; <-end; return nil }
	defer func() { toDisk = (*os.File).Sync }()
	saved := make(chan error)
	go func() { saved <- s.Flush() }()
	<-saving
	tick(2 * time.Second)
	added := make(chan bool)
	go func() { s.Add(Sample{Key: k, RTT: 20}); close(added) }()
	select {
	case <-added:
	case <-time.After(5 * time.Second):
		t.Error("the health check waits for the disk")
	}
	close(end)
	if err := <-saved; err != nil {
		t.Error(err)
	}
	toDisk = (*os.File).Sync
	h, err := s.Read("1h", []Want{{Key: k}})
	if err != nil {
		t.Fatal(err)
	}
	sent := 0
	for _, p := range h.Series[0].Points {
		sent += p.Sent
	}
	if sent != 2 {
		t.Errorf("%d of 2 pings are kept", sent)
	}
}

func TestLimit(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	s.now, _ = clock(start)
	for i := range MaxSeries + 3 {
		s.Add(Sample{Key: Key{"wan1", fmt.Sprintf("10.0.0.%d", i)}, RTT: 1})
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.ring"))
	if len(files) != MaxSeries {
		t.Fatalf("%d files, the limit is %d", len(files), MaxSeries)
	}
	s.Close()
	// Open files never give way; closed files do, the oldest first.
	if _, err := os.Stat(filepath.Join(dir, Key{"wan1", "10.0.0.0"}.file())); err != nil {
		t.Fatal(err)
	}
	s = open(t, dir)
	s.now, _ = clock(start)
	s.Add(Sample{Key: Key{"wan2", "gateway"}, RTT: 1})
	files, _ = filepath.Glob(filepath.Join(dir, "*.ring"))
	if _, err := os.Stat(filepath.Join(dir, Key{"wan2", "gateway"}.file())); err != nil || len(files) != MaxSeries {
		t.Fatalf("%d files: %v", len(files), err)
	}
	// Names that could leave the directory are refused.
	s.Add(Sample{Key: Key{"../x", "gateway"}, RTT: 1})
	if _, err := os.Stat(filepath.Join(dir, "..", "x~gateway.ring")); err == nil {
		t.Fatal("wrote outside the directory")
	}
}

func TestDamaged(t *testing.T) {
	dir := t.TempDir()
	k := Key{"wan1", "gateway"}
	os.WriteFile(filepath.Join(dir, k.file()), []byte("garbage"), 0o600)
	s := open(t, dir)
	s.now, _ = clock(start)
	s.Add(Sample{Key: k, RTT: 3})
	if h, _ := s.Read("1h", []Want{{k, "wan"}}); len(h.Series[0].Points) != 1 {
		t.Fatalf("%+v", h.Series)
	}
}

func TestClockNotSet(t *testing.T) {
	s := open(t, t.TempDir())
	s.now, _ = clock(time.Unix(1000, 0))
	s.Add(Sample{Key: Key{"wan1", "gateway"}, RTT: 3})
	if len(s.all) != 0 {
		t.Fatal("recorded with a clock in 1970")
	}
}

func TestCSV(t *testing.T) {
	h := &History{Series: []Series{{Key: Key{"wan1", "9.9.9.9"}, Kind: "wan", Points: []Point{
		{Time: start.Unix(), Sent: 4, Lost: 1, RTT: 12.5, Jitter: 1.25, Max: 20},
		{Time: start.Unix() + 6, Sent: 3, Lost: 3},
	}}}}
	var b bytes.Buffer
	h.CSV(&b)
	want := "time,path,kind,target,sent,lost,loss_percent,latency_ms,jitter_ms,max_ms\n" +
		"2026-12-22T10:00:00Z,wan1,wan,9.9.9.9,4,1,25,12.5,1.25,20\n" +
		"2026-12-22T10:00:06Z,wan1,wan,9.9.9.9,3,3,100,,,\n"
	if b.String() != want {
		t.Fatalf("got\n%s", b.String())
	}
}

func TestNil(t *testing.T) {
	var s *Store
	s.Add(Sample{})
	if h, err := s.Read("7d", []Want{{Key{"a", "b"}, "wan"}}); err != nil || h.Step != 840 || len(h.Series) != 0 {
		t.Fatalf("%+v %v", h, err)
	}
}
