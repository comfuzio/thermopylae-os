package guard

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/gen"
)

type fakeClock struct {
	mu     sync.Mutex
	start  time.Time
	offset time.Duration
	boot   string
}

func newClock() *fakeClock { return &fakeClock{start: time.Now(), offset: time.Hour, boot: "boot-1"} }

func (c *fakeClock) Uptime() (time.Duration, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Since(c.start) + c.offset, nil
}
func (c *fakeClock) BootID() (string, error) { c.mu.Lock(); defer c.mu.Unlock(); return c.boot, nil }
func (c *fakeClock) skip(d time.Duration)    { c.mu.Lock(); c.offset += d; c.mu.Unlock() }
func (c *fakeClock) reboot()                 { c.mu.Lock(); c.boot += "'"; c.mu.Unlock() }

type fakeApplier struct {
	mu        sync.Mutex
	applied   []string // generation dir base names, or "rescue"
	failApply bool
}

func (a *fakeApplier) Apply(dir string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.failApply {
		return errors.New("boom")
	}
	a.applied = append(a.applied, filepath.Base(dir))
	return nil
}
func (a *fakeApplier) Rescue() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.applied = append(a.applied, "rescue")
	return nil
}
func (a *fakeApplier) log() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return strings.Join(a.applied, ",")
}

type env struct {
	t     *testing.T
	root  string
	clock *fakeClock
	app   *fakeApplier
	g     *Guard
	stop  chan struct{}
	done  chan struct{}
}

// newEnv makes a root with generations 1..n, confirmed pointing at confirmed (0: none).
func newEnv(t *testing.T, n int64, confirmed int64) *env {
	t.Helper()
	e := &env{t: t, root: t.TempDir(), clock: newClock(), app: &fakeApplier{}}
	for rev := int64(1); rev <= n; rev++ {
		if err := gen.Write(e.root, rev, map[string][]byte{"ruleset.nft": []byte("rev")}); err != nil {
			t.Fatal(err)
		}
	}
	if confirmed > 0 {
		if err := gen.SetConfirmed(e.root, confirmed); err != nil {
			t.Fatal(err)
		}
	}
	e.start()
	return e
}

func (e *env) start() {
	e.t.Helper()
	e.g = &Guard{Root: e.root, Applier: e.app, Clock: e.clock, MinTimeout: time.Millisecond}
	if err := e.g.Resume(); err != nil {
		e.t.Fatal(err)
	}
	e.stop, e.done = make(chan struct{}), make(chan struct{})
	go func() { e.g.Run(e.stop); close(e.done) }()
	e.t.Cleanup(e.halt)
}

// halt stops the guard the way a crash or restart would: pending.json stays.
func (e *env) halt() {
	select {
	case <-e.stop:
	default:
		close(e.stop)
		<-e.done
	}
}

func (e *env) do(r Request) Response { return e.g.Do(r, false) }

func (e *env) arm(to int64, timeout time.Duration) string {
	e.t.Helper()
	r := e.do(Request{Op: "arm", To: to, TimeoutMs: timeout.Milliseconds()})
	if !r.OK {
		e.t.Fatalf("arm %d: %s", to, r.Error)
	}
	return r.Nonce
}

func (e *env) last() Result {
	e.t.Helper()
	raw, err := os.ReadFile(filepath.Join(e.root, "last.json"))
	if err != nil {
		e.t.Fatal(err)
	}
	var r Result
	if err := json.Unmarshal(raw, &r); err != nil {
		e.t.Fatal(err)
	}
	return r
}

func (e *env) confirmed() int64 {
	rev, err := gen.Confirmed(e.root)
	if errors.Is(err, gen.ErrNoConfirmed) {
		return 0
	}
	if err != nil {
		e.t.Fatal(err)
	}
	return rev
}

func (e *env) hasPending() bool {
	_, err := os.Stat(filepath.Join(e.root, "pending.json"))
	return err == nil
}

// waitIdle waits until no commit is in flight.
func (e *env) waitIdle() {
	e.t.Helper()
	for i := 0; i < 500; i++ {
		if e.do(Request{Op: "status"}).Pending == nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	e.t.Fatal("commit still pending")
}

func TestConfirmKeepsChange(t *testing.T) {
	e := newEnv(t, 2, 1)
	nonce := e.arm(2, time.Minute)
	if !e.hasPending() {
		t.Fatal("pending.json not written before returning")
	}
	if r := e.do(Request{Op: "confirm", Nonce: "nope"}); r.OK {
		t.Fatal("wrong nonce accepted")
	}
	if r := e.do(Request{Op: "confirm"}); r.OK {
		t.Fatal("empty nonce accepted from a non-root caller")
	}
	if r := e.do(Request{Op: "confirm", Nonce: nonce}); !r.OK || r.Confirmed != 2 {
		t.Fatalf("confirm: %+v", r)
	}
	if e.confirmed() != 2 || e.hasPending() {
		t.Fatal("state on disk not updated")
	}
	if l := e.last(); l.Outcome != Confirmed || l.From != 1 || l.To != 2 {
		t.Fatalf("last = %+v", l)
	}
	if e.app.log() != "" {
		t.Fatalf("confirm applied something: %s", e.app.log())
	}
}

func TestRootConfirmsWithoutNonce(t *testing.T) {
	e := newEnv(t, 2, 1)
	e.arm(2, time.Minute)
	if r := e.g.Do(Request{Op: "confirm"}, true); !r.OK {
		t.Fatalf("console confirm: %s", r.Error)
	}
	if e.confirmed() != 2 {
		t.Fatal("not confirmed")
	}
}

func TestTimeoutReverts(t *testing.T) {
	e := newEnv(t, 2, 1)
	e.arm(2, 30*time.Millisecond)
	e.waitIdle()
	if e.app.log() != "1" {
		t.Fatalf("applied %q, want generation 1", e.app.log())
	}
	if l := e.last(); l.Outcome != Reverted || l.Reason != "timeout" {
		t.Fatalf("last = %+v", l)
	}
	if e.confirmed() != 1 || e.hasPending() {
		t.Fatal("state on disk wrong after revert")
	}
}

func TestRollbackNow(t *testing.T) {
	e := newEnv(t, 2, 1)
	e.arm(2, time.Minute)
	if r := e.do(Request{Op: "revert", Reason: "console"}); !r.OK {
		t.Fatal(r.Error)
	}
	if l := e.last(); l.Outcome != Reverted || l.Reason != "console" || e.app.log() != "1" {
		t.Fatalf("last = %+v, applied %q", l, e.app.log())
	}
	if r := e.do(Request{Op: "revert"}); r.OK {
		t.Fatal("revert with nothing pending succeeded")
	}
}

func TestOneCommitAtATime(t *testing.T) {
	e := newEnv(t, 3, 1)
	e.arm(2, time.Minute)
	if r := e.do(Request{Op: "arm", To: 3, TimeoutMs: 60000}); r.OK {
		t.Fatal("second commit armed while one is open")
	}
}

func TestArmChecks(t *testing.T) {
	e := newEnv(t, 2, 1)
	e.g.MinTimeout, e.g.MaxTimeout = 30*time.Second, 600*time.Second
	bad := map[string]Request{
		"too short":      {Op: "arm", To: 2, TimeoutMs: 1000},
		"too long":       {Op: "arm", To: 2, TimeoutMs: 601000},
		"same as now":    {Op: "arm", To: 1, TimeoutMs: 60000},
		"does not exist": {Op: "arm", To: 9, TimeoutMs: 60000},
	}
	for name, r := range bad {
		if resp := e.do(r); resp.OK {
			t.Errorf("%s: armed", name)
		}
	}
	os.WriteFile(filepath.Join(gen.Dir(e.root, 2), "ruleset.nft"), []byte("tampered"), 0o644)
	if r := e.do(Request{Op: "arm", To: 2, TimeoutMs: 60000}); r.OK {
		t.Error("tampered generation armed")
	}
	if e.hasPending() {
		t.Error("a refused arm left pending.json")
	}
}

func TestRefusesToArmWithDamagedFallback(t *testing.T) {
	e := newEnv(t, 2, 1)
	os.WriteFile(filepath.Join(gen.Dir(e.root, 1), "ruleset.nft"), []byte("tampered"), 0o644)
	if r := e.do(Request{Op: "arm", To: 2, TimeoutMs: 60000}); r.OK {
		t.Fatal("armed with nothing sound to go back to")
	}
}

func TestFirstCommitRevertsToRescue(t *testing.T) {
	e := newEnv(t, 1, 0)
	e.arm(1, 20*time.Millisecond)
	e.waitIdle()
	if e.app.log() != "rescue" || e.last().Outcome != Reverted {
		t.Fatalf("applied %q, last %+v", e.app.log(), e.last())
	}
}

func TestFailedRevertLoadsRescue(t *testing.T) {
	e := newEnv(t, 2, 1)
	e.app.failApply = true
	e.arm(2, 20*time.Millisecond)
	e.waitIdle()
	if e.app.log() != "rescue" {
		t.Fatalf("applied %q", e.app.log())
	}
	if l := e.last(); l.Outcome != Failed {
		t.Fatalf("last = %+v", l)
	}
}

func TestRestartResumesTimer(t *testing.T) {
	e := newEnv(t, 2, 1)
	e.arm(2, 300*time.Millisecond)
	e.halt()
	e.start()
	if r := e.do(Request{Op: "status"}); r.Pending == nil || r.Pending.To != 2 {
		t.Fatalf("pending not resumed: %+v", r)
	}
	e.waitIdle()
	if e.app.log() != "1" || e.last().Reason != "timeout" {
		t.Fatalf("applied %q, last %+v", e.app.log(), e.last())
	}
}

func TestRestartAfterDeadlineRevertsAtOnce(t *testing.T) {
	e := newEnv(t, 2, 1)
	e.arm(2, time.Minute)
	e.halt()
	e.clock.skip(2 * time.Minute)
	e.start()
	if e.hasPending() || e.app.log() != "1" {
		t.Fatalf("expected immediate revert, applied %q", e.app.log())
	}
}

func TestWallClockDoesNotMatter(t *testing.T) {
	// The deadline is on the boot clock; the fake clock ignores time.Now jumps
	// by construction, so this checks the stored deadline is boot-relative.
	e := newEnv(t, 2, 1)
	e.arm(2, time.Minute)
	raw, _ := os.ReadFile(filepath.Join(e.root, "pending.json"))
	var p Pending
	json.Unmarshal(raw, &p)
	now, _ := e.clock.Uptime()
	if d := time.Duration(p.DeadlineMs)*time.Millisecond - now; d < 55*time.Second || d > time.Minute {
		t.Fatalf("deadline %s from now, want about 1m on the boot clock", d)
	}
}

func TestRebootDropsPendingWithoutApplying(t *testing.T) {
	e := newEnv(t, 2, 1)
	e.arm(2, time.Minute)
	e.halt()
	e.clock.reboot()
	e.start()
	if e.hasPending() || e.app.log() != "" {
		t.Fatalf("pending kept or something applied: %q", e.app.log())
	}
	if l := e.last(); l.Outcome != Reverted || l.Reason != "reboot" || e.confirmed() != 1 {
		t.Fatalf("last = %+v", l)
	}
}

func TestCrashAfterLinkSwitchFinishesConfirm(t *testing.T) {
	e := newEnv(t, 2, 1)
	e.arm(2, time.Minute)
	e.halt()
	// The link moved, then the guard died before removing pending.json.
	gen.SetConfirmed(e.root, 2)
	e.start()
	if e.hasPending() || e.app.log() != "" || e.last().Outcome != Confirmed {
		t.Fatalf("applied %q, last %+v", e.app.log(), e.last())
	}
}

func TestUnreadablePendingReverts(t *testing.T) {
	e := newEnv(t, 2, 1)
	e.halt()
	os.WriteFile(filepath.Join(e.root, "pending.json"), []byte("{garbage"), 0o600)
	e.start()
	if e.hasPending() || e.app.log() != "1" {
		t.Fatalf("applied %q", e.app.log())
	}
}

func TestConfirmRacingTimerHasOneWinner(t *testing.T) {
	for i := 0; i < 50; i++ {
		e := newEnv(t, 2, 1)
		nonce := e.arm(2, 2*time.Millisecond)
		time.Sleep(time.Duration(i%4) * time.Millisecond)
		r := e.do(Request{Op: "confirm", Nonce: nonce})
		e.waitIdle()
		l := e.last()
		switch {
		case r.OK && (l.Outcome != Confirmed || e.confirmed() != 2 || e.app.log() != ""):
			t.Fatalf("confirm won but state is %+v, link %d, applied %q", l, e.confirmed(), e.app.log())
		case !r.OK && (l.Outcome != Reverted || e.confirmed() != 1 || e.app.log() != "1"):
			t.Fatalf("timer won but state is %+v, link %d, applied %q", l, e.confirmed(), e.app.log())
		}
		e.halt()
	}
}

func TestSocket(t *testing.T) {
	e := newEnv(t, 2, 1)
	sock := filepath.Join(t.TempDir(), "guard.sock")
	l, err := Listen(sock, 0o660)
	if err != nil {
		t.Fatal(err)
	}
	go e.g.Serve(l)
	defer l.Close()
	r, err := Call(sock, Request{Op: "arm", To: 2, TimeoutMs: 60000})
	if err != nil || !r.OK || r.Nonce == "" {
		t.Fatalf("arm over socket: %+v %v", r, err)
	}
	if r, _ := Call(sock, Request{Op: "status"}); r.Pending == nil || r.Pending.To != 2 {
		t.Fatalf("status: %+v", r)
	}
	st, _ := Call(sock, Request{Op: "status"})
	if raw, _ := json.Marshal(st); strings.Contains(string(raw), r.Nonce) {
		t.Fatal("status leaks the nonce")
	}
	// The tests run as root in the build container, so confirm works without the
	// nonce; elsewhere, use it.
	req := Request{Op: "confirm"}
	if os.Getuid() != 0 {
		req.Nonce = r.Nonce
	}
	if r, err := Call(sock, req); err != nil || !r.OK || r.Confirmed != 2 {
		t.Fatalf("confirm over socket: %+v %v", r, err)
	}
}
