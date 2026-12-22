package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// ListSize is how many alerts the router keeps for the web interface.
const ListSize = 500

// Sender delivers one message's text to one channel.
type Sender interface {
	Send(ctx context.Context, text string) error
}

// Channel is one configured place to send alerts to.
type Channel struct {
	Name    string
	Wants   func(Kind) bool
	Details bool
	Sender  Sender
	// Key changes when the channel's settings change, such as a new webhook:
	// a channel that was refused gets another chance then.
	Key string
}

// ChannelStatus is what the web interface shows about a channel.
type ChannelStatus struct {
	Name     string    `json:"name"`
	State    string    `json:"state"`           // ok, retrying, refused
	Error    string    `json:"error,omitempty"` // the last failure, in the service's words
	LastSent time.Time `json:"last_sent,omitzero"`
	Waiting  int       `json:"waiting"`            // messages in the queue
	Browsers *int      `json:"browsers,omitempty"` // push only: how many browsers signed up
}

type pending struct {
	Channel  string    `json:"channel"`
	Message  Message   `json:"message"`
	Attempts int       `json:"attempts"`
	Next     time.Time `json:"next"`
	First    time.Time `json:"first"`
}

type channelState struct {
	Key      string    `json:"key"`
	Refused  string    `json:"refused,omitempty"`
	Error    string    `json:"error,omitempty"`
	LastSent time.Time `json:"last_sent,omitzero"`
}

// Service keeps the list of alerts and delivers them. Add and Step are called
// by one goroutine; List, Statuses and Test may be called from others.
type Service struct {
	Dir string

	mu        sync.Mutex
	router    string
	list      []Alert
	queue     []pending
	channels  map[string]Channel
	throttles map[string]*Throttle
	states    map[string]*channelState
	Cursors   map[string]int64 // how far each source was read; kept with the rest
}

// Open loads what a previous run left in dir.
func Open(dir string) (*Service, error) {
	s := &Service{Dir: dir, channels: map[string]Channel{}, throttles: map[string]*Throttle{}, states: map[string]*channelState{}, Cursors: map[string]int64{}}
	for name, v := range map[string]any{"list.json": &s.list, "queue.json": &s.queue, "channels.json": &s.states, "cursors.json": &s.Cursors} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(b, v); err != nil {
			// A damaged file costs its contents, not the service.
			continue
		}
	}
	if s.states == nil {
		s.states = map[string]*channelState{}
	}
	if s.Cursors == nil {
		s.Cursors = map[string]int64{}
	}
	return s, nil
}

// SetChannels replaces the channels, when the configuration changes.
func (s *Service) SetChannels(router string, chs []Channel) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.router = router
	keep := map[string]bool{}
	s.channels = map[string]Channel{}
	for _, c := range chs {
		keep[c.Name] = true
		s.channels[c.Name] = c
		st := s.states[c.Name]
		if st == nil || st.Key != c.Key {
			st = &channelState{Key: c.Key} // new or changed: refusals are forgotten
			s.states[c.Name] = st
		}
		if s.throttles[c.Name] == nil {
			s.throttles[c.Name] = &Throttle{}
		}
	}
	for name := range s.states {
		if !keep[name] {
			delete(s.states, name)
			delete(s.throttles, name)
		}
	}
	s.queue = slices.DeleteFunc(s.queue, func(p pending) bool { return !keep[p.Channel] })
	s.save("channels.json", s.states)
	s.save("queue.json", s.queue)
}

// Add records a new alert and hands it to the channels that want it.
func (s *Service) Add(a Alert, now time.Time) Alert {
	s.mu.Lock()
	defer s.mu.Unlock()
	a.ID = now.UnixMilli()
	if n := len(s.list); n > 0 && a.ID <= s.list[n-1].ID {
		a.ID = s.list[n-1].ID + 1
	}
	if a.Time.IsZero() {
		a.Time = now
	}
	s.list = append(s.list, a)
	if len(s.list) > ListSize {
		s.list = slices.Clone(s.list[len(s.list)-ListSize:])
	}
	s.save("list.json", s.list)
	for name, c := range s.channels {
		if !c.Wants(a.Kind) || s.states[name].Refused != "" {
			continue
		}
		s.enqueue(name, s.throttles[name].Offer(a, now), now)
	}
	s.save("queue.json", s.queue)
	return a
}

func (s *Service) enqueue(name string, msgs []Message, now time.Time) {
	for _, m := range msgs {
		m.Router = s.router
		s.queue = append(s.queue, pending{Channel: name, Message: m, Next: now, First: now})
	}
}

// Step closes windows that ran out and sends what is due. jitter returns a
// number between 0 and 1.
func (s *Service) Step(ctx context.Context, now time.Time, jitter func() float64) {
	type job struct {
		i      int
		text   string
		sender Sender
	}
	s.mu.Lock()
	for name, t := range s.throttles {
		if s.states[name] != nil && s.states[name].Refused == "" {
			s.enqueue(name, t.Tick(now), now)
		}
	}
	var jobs []job
	for i, p := range s.queue {
		c, ok := s.channels[p.Channel]
		if ok && !p.Next.After(now) {
			jobs = append(jobs, job{i, p.Message.Text(c.Details), c.Sender})
		}
	}
	s.mu.Unlock()

	// The network, without the lock: the web interface may read meanwhile.
	errs := make([]error, len(jobs))
	for n, j := range jobs {
		errs[n] = j.sender.Send(ctx, j.text)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	drop := map[int]bool{}
	for n, j := range jobs {
		p := &s.queue[j.i]
		st := s.states[p.Channel]
		var temp *Temporary
		var refused *Refused
		switch err := errs[n]; {
		case err == nil:
			drop[j.i] = true
			st.Error, st.LastSent = "", now
		case errors.As(err, &refused):
			st.Refused, st.Error = refused.Error(), refused.Error()
		case errors.As(err, &temp) || err != nil:
			p.Attempts++
			wait := Retry(p.Attempts, jitter())
			if temp != nil && temp.After > wait {
				wait = temp.After
			}
			p.Next = now.Add(wait)
			st.Error = err.Error()
			if now.Sub(p.First) > GiveUp {
				drop[j.i] = true
				st.Error = "gave up after a day: " + err.Error()
			}
		}
	}
	kept := s.queue[:0]
	for i, p := range s.queue {
		// A refused channel's messages go: they would be stale once it is fixed.
		if !drop[i] && s.states[p.Channel] != nil && s.states[p.Channel].Refused == "" {
			kept = append(kept, p)
		}
	}
	s.queue = kept
	s.save("queue.json", s.queue)
	s.save("channels.json", s.states)
}

// Test sends a test message to one channel at once, whatever its limits. A
// refused channel that accepts it is in use again.
func (s *Service) Test(ctx context.Context, name string, now time.Time) error {
	s.mu.Lock()
	c, ok := s.channels[name]
	router := s.router
	s.mu.Unlock()
	if !ok {
		return errors.New("there is no alert channel " + name + " in the running configuration")
	}
	m := Message{Router: router, Alerts: []Alert{{Time: now, Kind: Test, Text: "a test message from thermopylae-os. If you can read this, alerts reach this channel."}}}
	err := c.Sender.Send(ctx, m.Text(c.Details))
	s.mu.Lock()
	defer s.mu.Unlock()
	if st := s.states[name]; st != nil {
		if err == nil {
			st.Refused, st.Error, st.LastSent = "", "", now
		} else {
			st.Error = err.Error()
		}
		s.save("channels.json", s.states)
	}
	return err
}

// Forgive gives a refused channel another chance, such as when a browser
// signs up for notifications.
func (s *Service) Forgive(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st := s.states[name]; st != nil && st.Refused != "" {
		st.Refused, st.Error = "", ""
		s.save("channels.json", s.states)
	}
}

// List returns the alerts, newest first.
func (s *Service) List() []Alert {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := slices.Clone(s.list)
	slices.Reverse(out)
	if out == nil {
		out = []Alert{}
	}
	return out
}

// Statuses says how each channel is doing, in name order.
func (s *Service) Statuses() []ChannelStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []ChannelStatus{}
	for name := range s.channels {
		st := s.states[name]
		cs := ChannelStatus{Name: name, State: "ok", Error: st.Error, LastSent: st.LastSent}
		for _, p := range s.queue {
			if p.Channel == name {
				cs.Waiting++
			}
		}
		switch {
		case st.Refused != "":
			cs.State = "refused"
		case cs.Waiting > 0 && st.Error != "":
			cs.State = "retrying"
		}
		out = append(out, cs)
	}
	slices.SortFunc(out, func(a, b ChannelStatus) int {
		if a.Name < b.Name {
			return -1
		}
		return 1
	})
	return out
}

// SaveCursors keeps how far the sources were read.
func (s *Service) SaveCursors() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.save("cursors.json", s.Cursors)
}

// save writes a file whole, through a temporary one, so a power cut leaves the
// old or the new version. Errors are not fatal: alerts must never stop routing.
func (s *Service) save(name string, v any) {
	if s.Dir == "" {
		return
	}
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	tmp := filepath.Join(s.Dir, "."+name)
	if os.WriteFile(tmp, b, 0o600) == nil {
		os.Rename(tmp, filepath.Join(s.Dir, name))
	}
}
