package guard

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/store"
)

const conf = `{"version":1,
 "ports":[{"name":"wan1","mac":"02:00:00:00:00:01","role":"wan"},{"name":"lan1","mac":"02:00:00:00:00:02","role":"lan","network":"lan"}],
 "networks":[{"name":"lan","vlan":1,"address":"192.168.10.1/24","management":true}],
 "wans":[{"port":"wan1","path":1,"addressing":"dhcp"}]}`

// fake is a data plane whose failures we choose.
type fake struct {
	s        store.Store
	gen      int
	fail     map[int]bool
	restarts int
}

func (f *fake) Apply(n int) error {
	if f.fail[n] {
		return errors.New("broken")
	}
	f.gen = n
	return nil
}
func (f *fake) Running() (int, error) { return f.gen, nil }
func (f *fake) Restart() error        { f.restarts++; f.gen = f.s.Confirmed(); return nil }

// lab returns a guard on a router where generation 1 is confirmed and 2 exists.
func lab(t *testing.T) (*Guard, *fake) {
	s := store.Store{Dir: t.TempDir()}
	c, err := config.Parse([]byte(conf))
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := s.Write(c); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetConfirmed(1); err != nil {
		t.Fatal(err)
	}
	f := &fake{s: s, gen: 1, fail: map[int]bool{}}
	return boot(f, "boot-1"), f
}

func boot(f *fake, id string) *Guard {
	start := time.Now()
	return &Guard{Store: f.s, Net: f, BootID: id, Uptime: func() float64 { return 1000 + time.Since(start).Seconds() }}
}

func expect(t *testing.T, f *fake, running, confirmed int, result string) {
	t.Helper()
	p, err := f.s.Pending()
	if p != nil || err != nil {
		t.Errorf("a change is still pending: %v %v", p, err)
	}
	if f.gen != running || f.s.Confirmed() != confirmed {
		t.Errorf("running %d, confirmed %d; want %d, %d", f.gen, f.s.Confirmed(), running, confirmed)
	}
	if h := f.s.History(); len(h) == 0 || h[len(h)-1].Result != result {
		t.Errorf("history %v, want %s last", h, result)
	}
}

func TestConfirmed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, f := lab(t)
		p, err := g.Commit(Request{Gen: 2, Seconds: 60})
		if err != nil || f.gen != 2 || f.s.Confirmed() != 1 {
			t.Fatal(err, f.gen)
		}
		if _, err := g.Commit(Request{Gen: 1, Seconds: 60}); err == nil {
			t.Error("a second change was accepted")
		}
		if again, err := g.Commit(Request{Gen: 1, Seconds: 600, Nonce: p.Nonce}); err != nil || again.To != 2 || again.Deadline != p.Deadline {
			t.Error("the same request again must get the same answer:", again, err)
		}
		if _, err := g.Confirm("wrong"); err == nil {
			t.Error("a wrong nonce was accepted")
		}
		time.Sleep(59 * time.Second)
		if _, err := g.Confirm(p.Nonce); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Hour)
		expect(t, f, 2, 2, "confirmed")
	})
}

func TestNobodyConfirms(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, f := lab(t)
		if _, err := g.Commit(Request{Gen: 2, Seconds: 60}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(61 * time.Second)
		synctest.Wait()
		expect(t, f, 1, 1, "reverted")
		if _, err := g.Confirm(""); err == nil {
			t.Error("confirmed after the rollback")
		}
	})
}

func TestApplyFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, f := lab(t)
		f.fail[2] = true
		if _, err := g.Commit(Request{Gen: 2, Seconds: 60}); err == nil {
			t.Fatal("no error")
		}
		expect(t, f, 1, 1, "reverted")
	})
}

func TestRevertFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, f := lab(t)
		g.Commit(Request{Gen: 2, Seconds: 60})
		f.fail[1] = true
		if err := g.Revert(); err != nil || f.restarts != 1 {
			t.Fatal(err, f.restarts)
		}
		expect(t, f, 1, 1, "reverted")
	})
}

func TestNetdCrashedBeforeConfirm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, f := lab(t)
		g.Commit(Request{Gen: 2, Seconds: 60})
		f.Restart() // loads the confirmed generation
		if _, err := g.Confirm(""); err == nil {
			t.Error("confirmed something that does not run")
		}
		expect(t, f, 1, 1, "reverted")
	})
}

func TestGuardRestarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, f := lab(t)
		g.Commit(Request{Gen: 2, Seconds: 60})
		time.Sleep(50 * time.Second)
		g.stop() // killed
		again := &Guard{Store: f.s, Net: f, BootID: g.BootID, Uptime: g.Uptime}
		again.Resume()
		time.Sleep(9 * time.Second)
		if f.gen != 2 {
			t.Error("reverted too early")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		expect(t, f, 1, 1, "reverted")
	})
}

func TestPowerLoss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, f := lab(t)
		g.Commit(Request{Gen: 2, Seconds: 60})
		g.stop()
		f.Restart()
		boot(f, "boot-2").Resume()
		expect(t, f, 1, 1, "reverted")
	})
}

func TestPowerLossWhileConfirming(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, f := lab(t)
		g.Commit(Request{Gen: 2, Seconds: 60})
		g.stop()
		f.s.SetConfirmed(2) // and then the power fails
		f.Restart()
		boot(f, "boot-2").Resume()
		expect(t, f, 2, 2, "confirmed")
	})
}

func TestDamagedRecord(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, f := lab(t)
		g.Commit(Request{Gen: 2, Seconds: 60})
		g.stop()
		os.WriteFile(filepath.Join(f.s.Dir, "pending.json"), []byte(`{"fr`), 0o600)
		boot(f, "boot-1").Resume()
		expect(t, f, 1, 1, "reverted")
	})
}

func TestDamagedGeneration(t *testing.T) {
	g, f := lab(t)
	os.WriteFile(filepath.Join(f.s.Dir, "gen/2/ruleset.nft"), []byte("flush ruleset"), 0o600)
	if _, err := g.Commit(Request{Gen: 2, Seconds: 60}); err == nil || f.gen != 1 {
		t.Error("a damaged generation was applied")
	}
}
