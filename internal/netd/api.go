package netd

import (
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/alerts"
	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/lists"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

// Event is something worth telling the administrator.
type Event struct {
	ID    int64     `json:"id"` // grows, also over a restart
	Time  time.Time `json:"time"`
	Level string    `json:"level"` // info, warning, error
	Text  string    `json:"text"`
	// For alerts: what happened, and to which WAN or VPN. Empty for events
	// that are only shown.
	Kind    alerts.Kind `json:"kind,omitempty"`
	Subject string      `json:"subject,omitempty"`
}

// news keeps the latest events, for the web interface.
type news struct {
	mu   sync.Mutex
	list []Event
}

func (n *news) add(level, format string, a ...any) { n.alert(level, "", "", format, a...) }

// alert adds an event that alert channels may choose.
func (n *news) alert(level string, kind alerts.Kind, subject, format string, a ...any) {
	n.mu.Lock()
	defer n.mu.Unlock()
	now := time.Now().UTC()
	e := Event{ID: now.UnixMilli(), Time: now.Truncate(time.Second), Level: level, Text: fmt.Sprintf(format, a...), Kind: kind, Subject: subject}
	if l := len(n.list); l > 0 && e.ID <= n.list[l-1].ID {
		e.ID = n.list[l-1].ID + 1
	}
	n.list = append(n.list, e)
	if len(n.list) > 100 {
		n.list = slices.Clone(n.list[1:])
	}
}

// Events returns what came after the event with this ID, oldest first.
func (d *Daemon) Events(after int64) []Event {
	d.news.mu.Lock()
	defer d.news.mu.Unlock()
	out := []Event{}
	l := len(d.news.list)
	if l > 0 && after > d.news.list[l-1].ID {
		after = 0 // the clock was set back
	}
	for _, e := range d.news.list {
		if e.ID > after {
			out = append(out, e)
		}
	}
	return out
}

type Configuration struct {
	Gen    int            `json:"gen"`
	Config *config.Config `json:"config"`
}

// Configuration returns a generation without its secrets; 0 is the running one.
func (d *Daemon) Configuration(gen int) (*Configuration, error) {
	if gen > 0 {
		c, _, err := d.Store.Load(gen)
		if err != nil {
			return nil, &rpc.Error{Text: fmt.Sprintf("configuration %d is not stored any more", gen), Code: 404}
		}
		return &Configuration{gen, c.WithoutSecrets()}, nil
	}
	d.mu.Lock()
	c, state := d.cfg, d.state
	d.mu.Unlock()
	if state.Mode == "rescue" {
		// What runs is only a part. Someone who repairs needs the whole.
		first := d.Store.Confirmed()
		for _, n := range append([]int{first}, d.Store.Older(first)...) {
			if whole, _, err := d.Store.Load(n); err == nil {
				c = whole
				break
			}
		}
	}
	if c == nil {
		return nil, &rpc.Error{Text: "this router is not set up yet", Code: 404}
	}
	return &Configuration{state.Gen, c.WithoutSecrets()}, nil
}

type ListStatus struct {
	lists.Preset
	Ranges int `json:"ranges"`
}

// Lists returns the premade address lists.
func (d *Daemon) Lists() []ListStatus {
	var out []ListStatus
	for _, p := range lists.Presets {
		out = append(out, ListStatus{p, len(current(p.Name))})
	}
	return out
}

// Terminal says no if the running configuration does not allow a terminal in
// the web interface. With a name, it tells that this user opened one.
func (d *Daemon) Terminal(user string) error {
	d.mu.Lock()
	on := d.cfg != nil && d.cfg.Terminal == "on"
	d.mu.Unlock()
	if !on {
		return &rpc.Error{Text: "the terminal is turned off under Settings, System", Code: 409}
	}
	if user != "" {
		d.news.alert("warning", alerts.TerminalOpen, "", "%s opened the terminal in the web interface", user)
	}
	return nil
}
