// Package alerts decides what to send where, and when: which events a channel
// wants, how repeats are combined so a flapping line does not flood anyone,
// how often a channel may be written to, and how long to wait after a failure.
// It holds no network code of its own beyond the channels in this package, and
// no clock: callers pass the time, so every rule can be tested.
package alerts

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Kind is what happened. Channels choose kinds, never texts.
type Kind string

const (
	WANDown      Kind = "wan.down"
	WANUp        Kind = "wan.up"
	VPNDown      Kind = "vpn.down"
	VPNUp        Kind = "vpn.up"
	PortUnstable Kind = "port.unstable"   // the link of a port goes up and down
	ConfigFailed Kind = "config.failed"   // the confirmed configuration did not start; an older one or the safe one runs
	ChangeUndone Kind = "change.undone"   // a change nobody confirmed was undone
	WGFlood      Kind = "wireguard.flood" // somebody floods the port of a WireGuard server
	WGPlace      Kind = "wireguard.place" // a device connected from a network it never used before
	TerminalOpen Kind = "terminal.opened" // someone opened the terminal in the web interface
	Emergency    Kind = "emergency"       // somebody cut every connection, or ended that
	DynDNSStuck  Kind = "dyndns.stuck"    // a name on the internet no longer follows the router's address
	Test         Kind = "test"            // "send test" in the web interface; never combined or held back
)

// Kinds are the ones a channel can choose, in the order the web interface shows them.
var Kinds = []Kind{WANDown, WANUp, VPNDown, VPNUp, PortUnstable, WGFlood, WGPlace, DynDNSStuck, ConfigFailed, ChangeUndone, TerminalOpen, Emergency}

// Known reports whether k is a kind a channel can choose.
func Known(k Kind) bool {
	for _, x := range Kinds {
		if x == k {
			return true
		}
	}
	return false
}

// Alert is one thing that happened.
type Alert struct {
	ID      int64     `json:"id"`
	Time    time.Time `json:"time"`
	Kind    Kind      `json:"kind"`
	Subject string    `json:"subject"` // the WAN or VPN as configured, e.g. "wan1"; empty for the router itself
	Level   string    `json:"level"`   // info, warning, error
	Text    string    `json:"text"`    // safe for any channel: names as configured, no addresses
	// Details are addresses and device names, sent only to channels that allow
	// them. They may hold text from devices on the network: untrusted.
	Details string `json:"details,omitempty"`
}

// Message is what goes to one channel: one alert, or a summary of several.
type Message struct {
	Router string
	Alerts []Alert // oldest first; more than one means a summary
	Held   int     // alerts held back by the hourly limit since the last message
}

// Text renders a message in plain words. Escaping for a channel is the
// channel's job.
func (m Message) Text(details bool) string {
	var b strings.Builder
	if len(m.Alerts) == 1 {
		a := m.Alerts[0]
		fmt.Fprintf(&b, "%s: %s", m.Router, a.Text)
		if details && a.Details != "" {
			fmt.Fprintf(&b, " (%s)", a.Details)
		}
	} else if len(m.Alerts) > 1 {
		first, last := m.Alerts[0], m.Alerts[len(m.Alerts)-1]
		fmt.Fprintf(&b, "%s: %s %d times between %s and %s. The last: %s",
			m.Router, summary(first), len(m.Alerts), first.Time.Format("15:04"), last.Time.Format("15:04"), last.Text)
	}
	if m.Held > 0 {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "%s: %d more alerts were held back, to keep this channel quiet. The router lists them all.", m.Router, m.Held)
	}
	return b.String()
}

func summary(a Alert) string {
	switch a.Kind {
	case WANDown, WANUp:
		return "the connection " + a.Subject + " went up or down"
	case VPNDown, VPNUp:
		return "the VPN " + a.Subject + " went up or down"
	case PortUnstable:
		return "the port " + a.Subject + " was unstable"
	case WGFlood, WGPlace:
		return "something happened at the WireGuard server, " + a.Subject + ","
	}
	return "this happened"
}

// key groups repeats: the same kind of thing about the same subject. Up and down
// of one line share a key, so a flapping line makes one summary.
func key(a Alert) string {
	k := string(a.Kind)
	if i := strings.IndexByte(k, '.'); i > 0 {
		k = k[:i]
	}
	return k + "/" + a.Subject
}

// Limits of one channel.
const (
	Window  = 10 * time.Minute // repeats within this go into one summary
	PerHour = 20               // messages; then one notice, and the rest wait
)

// Throttle is one channel's memory: what it was sent lately, and what waits.
type Throttle struct {
	open map[string]*window
	sent []time.Time // when messages went out, within the last hour
	held int
}

type window struct {
	until time.Time
	later []Alert // repeats after the first, which went out at once
}

// Offer takes a new alert for this channel and returns what to send now.
func (t *Throttle) Offer(a Alert, now time.Time) []Message {
	if a.Kind == Test {
		return []Message{{Alerts: []Alert{a}}} // the person is waiting for it
	}
	if t.open == nil {
		t.open = map[string]*window{}
	}
	if w := t.open[key(a)]; w != nil && now.Before(w.until) {
		w.later = append(w.later, a)
		return nil
	}
	t.open[key(a)] = &window{until: now.Add(Window)}
	return t.limit([]Message{{Alerts: []Alert{a}}}, now)
}

// Tick closes windows that ran out and returns their summaries. Call it every
// few seconds.
func (t *Throttle) Tick(now time.Time) []Message {
	var out []Message
	keys := make([]string, 0, len(t.open))
	for k := range t.open {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		w := t.open[k]
		if now.Before(w.until) {
			continue
		}
		delete(t.open, k)
		if len(w.later) > 0 {
			out = append(out, Message{Alerts: w.later})
		}
	}
	return t.limit(out, now)
}

func (t *Throttle) limit(msgs []Message, now time.Time) []Message {
	recent := t.sent[:0]
	for _, s := range t.sent {
		if now.Sub(s) < time.Hour {
			recent = append(recent, s)
		}
	}
	t.sent = recent
	var out []Message
	for _, m := range msgs {
		switch {
		case len(t.sent) < PerHour-1:
			m.Held, t.held = t.held, 0
			out = append(out, m)
			t.sent = append(t.sent, now)
		case len(t.sent) == PerHour-1:
			// The last one this hour says that more are waiting.
			t.held += len(m.Alerts)
			out = append(out, Message{Held: t.held})
			t.held = 0
			t.sent = append(t.sent, now)
		default:
			t.held += len(m.Alerts)
		}
	}
	return out
}

// Retry says how long to wait before trying a failed message again: 30 s,
// doubling up to 30 min, plus up to a fifth more so that many routers do not
// retry at once. jitter is between 0 and 1.
func Retry(attempt int, jitter float64) time.Duration {
	d := 30 * time.Second
	for i := 1; i < attempt && d < 30*time.Minute; i++ {
		d *= 2
	}
	d = min(d, 30*time.Minute)
	return d + time.Duration(float64(d)*0.2*jitter)
}

// GiveUp is how long a message is retried before it is dropped from a channel.
const GiveUp = 24 * time.Hour
