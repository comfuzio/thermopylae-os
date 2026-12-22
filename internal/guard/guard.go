// Package guard implements thermo-guard, the dead-man's switch for commits
// (architecture, section 7). It holds no database, HTTP or cloud code: its
// whole state is two small files next to the generations.
//
//	<root>/pending.json  the commit in flight: from, to, deadline, boot id, nonce
//	<root>/last.json     how the last commit ended, for thermo-api to record
//
// Every event (arm, confirm, revert, timeout) is handled by one goroutine, one
// at a time, so a confirm that races the timer has exactly one winner.
package guard

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/gen"
)

// Outcomes recorded in last.json. They match ops.commit_txn.state.
const (
	Confirmed = "confirmed"
	Reverted  = "reverted"
	Failed    = "failed"
)

// Pending is the commit in flight. The deadline is kept on CLOCK_BOOTTIME, so
// changing the wall clock cannot extend or shorten it.
type Pending struct {
	From       int64     `json:"from"` // 0: nothing confirmed yet, revert to the rescue ruleset
	To         int64     `json:"to"`
	DeadlineMs int64     `json:"deadline_uptime_ms"`
	BootID     string    `json:"boot_id"`
	Nonce      string    `json:"nonce"`
	ArmedAt    time.Time `json:"armed_at"` // wall clock, for people only
}

// Result is how a commit ended.
type Result struct {
	From    int64     `json:"from"`
	To      int64     `json:"to"`
	Outcome string    `json:"outcome"`
	Reason  string    `json:"reason,omitempty"`
	At      time.Time `json:"at"`
}

// Applier loads a generation into the kernel.
type Applier interface {
	// Apply loads the generation in dir, which has already been verified.
	Apply(dir string) error
	// Rescue loads the last-resort ruleset: used when there is nothing
	// confirmed to go back to, or going back failed.
	Rescue() error
}

// Clock reads boot-relative time. Tests replace it.
type Clock interface {
	Uptime() (time.Duration, error)
	BootID() (string, error)
}

type Guard struct {
	Root       string
	Applier    Applier
	Clock      Clock
	Log        *log.Logger
	MinTimeout time.Duration // defaults to 30 s, as ops.commit_txn allows
	MaxTimeout time.Duration // defaults to 600 s

	reqs    chan request
	pending *Pending
	timer   *time.Timer
	fire    <-chan time.Time
}

type request struct {
	Request
	root  bool // the caller is uid 0, e.g. `thermo confirm` on the console
	reply chan Response
}

// Request is one message on the control socket.
type Request struct {
	Op        string `json:"op"` // arm, confirm, revert, status
	To        int64  `json:"to,omitempty"`
	TimeoutMs int64  `json:"timeout_ms,omitempty"`
	Nonce     string `json:"nonce,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

type Response struct {
	OK        bool    `json:"ok"`
	Error     string  `json:"error,omitempty"`
	Nonce     string  `json:"nonce,omitempty"` // only in the reply to arm
	Confirmed int64   `json:"confirmed"`
	Pending   *Status `json:"pending,omitempty"`
	Last      *Result `json:"last,omitempty"`
}

// Status describes the commit in flight, without its nonce.
type Status struct {
	From        int64 `json:"from"`
	To          int64 `json:"to"`
	RemainingMs int64 `json:"remaining_ms"`
}

var errNotPending = errors.New("no commit in flight")

func (g *Guard) pendingPath() string { return filepath.Join(g.Root, "pending.json") }
func (g *Guard) lastPath() string    { return filepath.Join(g.Root, "last.json") }

func (g *Guard) logf(format string, args ...any) {
	if g.Log != nil {
		g.Log.Printf(format, args...)
	}
}

// Resume restores state after a start or restart. It must run before Run.
func (g *Guard) Resume() error {
	if g.MinTimeout == 0 {
		g.MinTimeout = 30 * time.Second
	}
	if g.MaxTimeout == 0 {
		g.MaxTimeout = 600 * time.Second
	}
	g.reqs = make(chan request)
	raw, err := os.ReadFile(g.pendingPath())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var p Pending
	if err := json.Unmarshal(raw, &p); err != nil || p.To <= 0 {
		// Unreadable state: the only safe reading is "not confirmed".
		g.logf("pending.json is unreadable (%v), reverting", err)
		p = Pending{}
		if cur, cerr := gen.Confirmed(g.Root); cerr == nil {
			p.From = cur
		}
		g.pending = &p
		g.revert("unreadable pending state")
		return nil
	}
	g.pending = &p

	// A crash after switching the link but before removing pending.json.
	if cur, err := gen.Confirmed(g.Root); err == nil && cur == p.To {
		g.logf("generation %d was already confirmed, finishing", p.To)
		g.finish(Confirmed, "")
		return nil
	}
	boot, err := g.Clock.BootID()
	if err != nil {
		return err
	}
	if boot != p.BootID {
		// Boot always loads the confirmed generation, so the change is already gone.
		g.logf("rebooted while generation %d was pending: it is not kept", p.To)
		g.finish(Reverted, "reboot")
		return nil
	}
	now, err := g.Clock.Uptime()
	if err != nil {
		return err
	}
	left := time.Duration(p.DeadlineMs)*time.Millisecond - now
	if left <= 0 {
		g.revert("timeout")
		return nil
	}
	g.logf("resuming: generation %d pending, %s left", p.To, left.Round(time.Second))
	g.arm(left)
	return nil
}

// Run handles events until stop is closed.
func (g *Guard) Run(stop <-chan struct{}) {
	for {
		select {
		case <-stop:
			return
		case <-g.fire:
			g.fire = nil
			if g.pending != nil {
				g.revert("timeout")
			}
		case r := <-g.reqs:
			r.reply <- g.handle(r)
		}
	}
}

// Do submits a request to the running guard. root says whether the caller is uid 0.
func (g *Guard) Do(req Request, root bool) Response {
	reply := make(chan Response, 1)
	g.reqs <- request{Request: req, root: root, reply: reply}
	return <-reply
}

func (g *Guard) handle(r request) Response {
	var resp Response
	var err error
	switch r.Op {
	case "arm":
		resp.Nonce, err = g.doArm(r.To, time.Duration(r.TimeoutMs)*time.Millisecond)
	case "confirm":
		err = g.doConfirm(r.Nonce, r.root)
	case "revert":
		err = g.doRevert(r.Reason)
	case "status":
	default:
		err = fmt.Errorf("unknown op %q", r.Op)
	}
	if err != nil {
		resp.Error = err.Error()
	} else {
		resp.OK = true
	}
	g.fillStatus(&resp)
	return resp
}

func (g *Guard) doArm(to int64, timeout time.Duration) (string, error) {
	if g.pending != nil {
		return "", fmt.Errorf("a commit is already in flight (generation %d)", g.pending.To)
	}
	if timeout < g.MinTimeout || timeout > g.MaxTimeout {
		return "", fmt.Errorf("timeout must be between %s and %s", g.MinTimeout, g.MaxTimeout)
	}
	from, err := gen.Confirmed(g.Root)
	if errors.Is(err, gen.ErrNoConfirmed) {
		from = 0
	} else if err != nil {
		return "", err
	}
	if to <= 0 || to == from {
		return "", fmt.Errorf("cannot arm generation %d", to)
	}
	if err := gen.Verify(gen.Dir(g.Root, to), to); err != nil {
		return "", fmt.Errorf("generation %d: %w", to, err)
	}
	if from != 0 {
		// Make sure there is something sound to go back to before going anywhere.
		if err := gen.Verify(gen.Dir(g.Root, from), from); err != nil {
			return "", fmt.Errorf("confirmed generation %d is damaged, refusing to arm: %w", from, err)
		}
	}
	now, err := g.Clock.Uptime()
	if err != nil {
		return "", err
	}
	boot, err := g.Clock.BootID()
	if err != nil {
		return "", err
	}
	nb := make([]byte, 16)
	if _, err := rand.Read(nb); err != nil {
		return "", err
	}
	p := &Pending{
		From: from, To: to, BootID: boot, Nonce: hex.EncodeToString(nb),
		DeadlineMs: (now + timeout).Milliseconds(), ArmedAt: time.Now().UTC(),
	}
	raw, _ := json.MarshalIndent(p, "", "  ")
	// Nothing may be applied until this is on disk (section 7.3, step 3).
	if err := gen.WriteFileSync(g.pendingPath(), append(raw, '\n'), 0o600); err != nil {
		return "", err
	}
	g.pending = p
	g.arm(timeout)
	g.logf("armed: generation %d, reverting to %d in %s", to, from, timeout)
	return p.Nonce, nil
}

func (g *Guard) doConfirm(nonce string, root bool) error {
	if g.pending == nil {
		return errNotPending
	}
	ok := root || (nonce != "" && subtle.ConstantTimeCompare([]byte(nonce), []byte(g.pending.Nonce)) == 1)
	if !ok {
		return errors.New("wrong nonce")
	}
	if err := gen.SetConfirmed(g.Root, g.pending.To); err != nil {
		// The link did not move, so the timer will still revert. Say so.
		return fmt.Errorf("could not confirm: %w", err)
	}
	g.logf("confirmed generation %d", g.pending.To)
	g.finish(Confirmed, "")
	return nil
}

func (g *Guard) doRevert(reason string) error {
	if g.pending == nil {
		return errNotPending
	}
	if reason == "" {
		reason = "cancelled"
	}
	if out := g.revert(reason); out != Reverted {
		return errors.New("revert failed, rescue ruleset loaded")
	}
	return nil
}

// revert goes back to the confirmed generation and records the outcome.
func (g *Guard) revert(reason string) string {
	p := g.pending
	var err error
	if p.From == 0 {
		g.logf("reverting generation %d (%s): nothing confirmed, loading rescue ruleset", p.To, reason)
		err = g.Applier.Rescue()
	} else {
		g.logf("reverting generation %d to %d (%s)", p.To, p.From, reason)
		dir := gen.Dir(g.Root, p.From)
		if err = gen.Verify(dir, p.From); err == nil {
			err = g.Applier.Apply(dir)
		}
		if err != nil {
			g.logf("REVERT FAILED: %v; loading rescue ruleset", err)
			if rerr := g.Applier.Rescue(); rerr != nil {
				g.logf("RESCUE FAILED: %v", rerr)
				err = errors.Join(err, rerr)
			}
			g.finish(Failed, fmt.Sprintf("%s; revert failed: %v", reason, err))
			return Failed
		}
	}
	if err != nil {
		g.logf("RESCUE FAILED: %v", err)
		g.finish(Failed, fmt.Sprintf("%s; rescue failed: %v", reason, err))
		return Failed
	}
	g.finish(Reverted, reason)
	return Reverted
}

// finish records the outcome and clears the commit in flight.
func (g *Guard) finish(outcome, reason string) {
	p := g.pending
	res := Result{From: p.From, To: p.To, Outcome: outcome, Reason: reason, At: time.Now().UTC()}
	raw, _ := json.MarshalIndent(res, "", "  ")
	if err := gen.WriteFileSync(g.lastPath(), append(raw, '\n'), 0o644); err != nil {
		g.logf("could not write last.json: %v", err)
	}
	if err := gen.RemoveSync(g.pendingPath()); err != nil {
		g.logf("could not remove pending.json: %v", err)
	}
	if g.timer != nil {
		g.timer.Stop()
	}
	g.timer, g.fire, g.pending = nil, nil, nil
}

func (g *Guard) arm(d time.Duration) {
	g.timer = time.NewTimer(d)
	g.fire = g.timer.C
}

func (g *Guard) fillStatus(r *Response) {
	if cur, err := gen.Confirmed(g.Root); err == nil {
		r.Confirmed = cur
	}
	if p := g.pending; p != nil {
		s := &Status{From: p.From, To: p.To}
		if now, err := g.Clock.Uptime(); err == nil {
			s.RemainingMs = max(0, p.DeadlineMs-now.Milliseconds())
		}
		r.Pending = s
	}
	if raw, err := os.ReadFile(g.lastPath()); err == nil {
		var l Result
		if json.Unmarshal(raw, &l) == nil {
			r.Last = &l
		}
	}
}
