// Package guard is the dead-man's switch: a configuration that nobody confirms
// in time is undone. It depends on neither the database nor the web interface.
// See Phase 2, section 7. SPDX-License-Identifier: AGPL-3.0-or-later
package guard

import (
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/rpc"
	"github.com/comfuzio/thermopylae-os/internal/store"
)

// Dataplane is what the guard needs from thermo-netd.
type Dataplane interface {
	Apply(gen int) error
	Running() (gen int, err error)
	// Restart starts thermo-netd again, which makes it load the confirmed generation.
	Restart() error
}

type Guard struct {
	Store  store.Store
	Net    Dataplane
	Uptime func() float64 // seconds since boot
	BootID string

	mu    sync.Mutex
	timer *time.Timer
}

// Request asks for a change.
type Request struct {
	Gen     int `json:"gen"`
	Seconds int `json:"seconds"`
	// The configuration the author started from. If another one runs by now,
	// someone else's change would be lost, so it is refused. Nil: do not check.
	Base *int `json:"base,omitempty"`
	// Chosen by the author, who may lose the connection before our answer
	// arrives. Empty: we choose.
	Nonce string `json:"nonce,omitempty"`
}

type Status struct {
	Pending *store.Pending `json:"pending"`
	Left    float64        `json:"left"`
}

const (
	Waiting  = "another change is still waiting for confirmation"
	Outdated = "someone else changed the configuration in the meantime, please load it again"
)

// Commit arms the timer and applies a generation. It returns once the
// generation runs and is waiting for confirmation.
func (g *Guard) Commit(r Request) (*store.Pending, error) {
	to, timeout := r.Gen, time.Duration(r.Seconds)*time.Second
	g.mu.Lock()
	defer g.mu.Unlock()
	if timeout < 30*time.Second || timeout > 10*time.Minute {
		return nil, errors.New("the timer must be between 30 and 600 seconds")
	}
	if p, err := g.Store.Pending(); err != nil {
		return nil, err
	} else if p != nil {
		if r.Nonce != "" && r.Nonce == p.Nonce {
			return p, nil // the same request again, because its answer got lost
		}
		return nil, &rpc.Error{Text: Waiting, Code: 409}
	}
	if r.Base != nil {
		if run, err := g.Net.Running(); err != nil {
			return nil, err
		} else if run != *r.Base {
			return nil, &rpc.Error{Text: Outdated, Code: 409}
		}
	}
	if r.Nonce == "" {
		r.Nonce = rand.Text()
	}
	if _, _, err := g.Store.Load(to); err != nil {
		return nil, err
	}
	now := g.Uptime()
	p := &store.Pending{From: g.Store.Confirmed(), To: to, Armed: now, Deadline: now + timeout.Seconds(), BootID: g.BootID, Nonce: r.Nonce}
	// On disk first: from here on a crash or power cut leads back to p.From.
	if err := g.Store.SetPending(p); err != nil {
		return nil, err
	}
	g.arm(p)
	if err := g.Net.Apply(to); err != nil {
		g.revert(p, "could not be applied: "+err.Error())
		return nil, fmt.Errorf("not applied, the previous configuration is back: %w", err)
	}
	log.Printf("generation %d is running, waiting %s for confirmation", to, timeout)
	return p, nil
}

// Confirm makes the running change permanent. An empty nonce is accepted from
// the console; the web interface must return the one it was given.
func (g *Guard) Confirm(nonce string) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	p, err := g.Store.Pending()
	if err != nil {
		return 0, err
	}
	if p == nil {
		return 0, errors.New("there is no change to confirm")
	}
	if nonce != "" && nonce != p.Nonce {
		return 0, errors.New("this confirmation belongs to a different change")
	}
	if g.Uptime() >= p.Deadline {
		g.revert(p, "not confirmed in time")
		return 0, errors.New("too late, the previous configuration is back")
	}
	// thermo-netd falls back to the confirmed generation if it crashed meanwhile.
	if run, err := g.Net.Running(); err != nil || run != p.To {
		g.revert(p, "the new configuration was no longer running")
		return 0, errors.New("the new configuration is no longer running, the previous one is back")
	}
	if err := g.Store.SetConfirmed(p.To); err != nil {
		return 0, err
	}
	g.stop()
	err = errors.Join(g.Store.ClearPending(), g.Store.Log(store.Event{From: p.From, To: p.To, Result: "confirmed"}))
	g.Store.Prune()
	log.Printf("generation %d confirmed", p.To)
	return p.To, err
}

// Revert undoes the running change at the admin's request.
func (g *Guard) Revert() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	p, err := g.Store.Pending()
	if err != nil {
		return err
	}
	if p == nil {
		return errors.New("there is no change to undo")
	}
	return g.revert(p, "undone by the administrator")
}

// Status returns the open change, if any, and the seconds left to confirm it.
func (g *Guard) Status() (Status, error) {
	p, err := g.Store.Pending()
	if p == nil || err != nil {
		return Status{}, err
	}
	return Status{p, max(0, p.Deadline-g.Uptime())}, nil
}

// Resume picks up after a restart of the guard or of the router.
func (g *Guard) Resume() {
	g.mu.Lock()
	defer g.mu.Unlock()
	p, err := g.Store.Pending()
	switch {
	case err != nil:
		// Unreadable: whatever it was, nobody confirmed it.
		log.Printf("pending change: %v", err)
		g.revert(&store.Pending{From: g.Store.Confirmed(), BootID: g.BootID}, "its record was damaged")
	case p == nil:
	case g.Store.Confirmed() == p.To:
		// Power failed between confirming and cleaning up.
		g.Store.ClearPending()
		g.Store.Log(store.Event{From: p.From, To: p.To, Result: "confirmed"})
	case p.BootID != g.BootID:
		// The router restarted, so the confirmed generation is already running.
		g.Store.ClearPending()
		g.Store.Log(store.Event{From: p.From, To: p.To, Result: "reverted", Reason: "the router restarted before confirmation"})
	default:
		g.arm(p)
	}
}

func (g *Guard) arm(p *store.Pending) {
	g.stop()
	left := time.Duration(max(0, p.Deadline-g.Uptime()) * float64(time.Second))
	g.timer = time.AfterFunc(left, func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		// Confirm may have won the lock first. Exactly one of us acts.
		if now, _ := g.Store.Pending(); now != nil && now.Nonce == p.Nonce {
			g.revert(now, "not confirmed in time")
		}
	})
}

func (g *Guard) stop() {
	if g.timer != nil {
		g.timer.Stop()
	}
}

// revert goes back to p.From. The caller holds the lock.
func (g *Guard) revert(p *store.Pending, reason string) error {
	g.stop()
	log.Printf("going back to generation %d: %s", p.From, reason)
	err := g.Net.Apply(p.From)
	if err != nil {
		// Restarting thermo-netd loads the confirmed generation, then older
		// ones, then the rescue configuration.
		log.Printf("going back failed (%v), restarting thermo-netd", err)
		if err = g.Net.Restart(); err == nil {
			if run, e := g.Net.Running(); e != nil || run != p.From {
				err = errors.Join(e, errors.New("the previous configuration could not be restored"))
			}
		}
	}
	ev := store.Event{From: p.From, To: p.To, Result: "reverted", Reason: reason}
	if err != nil {
		ev.Result = "failed"
	}
	return errors.Join(err, g.Store.ClearPending(), g.Store.Log(ev))
}

// SystemUptime reads the boot clock, which keeps running when the date is changed.
func SystemUptime() float64 {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		log.Fatal(err)
	}
	f, err := strconv.ParseFloat(strings.Fields(string(b))[0], 64)
	if err != nil {
		log.Fatal(err)
	}
	return f
}
