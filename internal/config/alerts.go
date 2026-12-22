package config

import (
	"fmt"
	"slices"

	"github.com/comfuzio/thermopylae-os/internal/alerts"
)

// Alerts says where the router reports what happens. The list in the web
// interface is always there; channels outside the router are off until one is
// added here.
type Alerts struct {
	Channels []AlertChannel `json:"channels,omitempty"`
}

// AlertChannel is one place alerts are sent to.
type AlertChannel struct {
	Name string `json:"name"`
	Type string `json:"type"` // discord
	// For discord: the channel's webhook. Whoever has it can post there, so it
	// is a secret, kept like the VPN keys.
	URL    string        `json:"url"`
	Events []alerts.Kind `json:"events"`
	// Details allows addresses and device names in messages.
	Details bool `json:"details,omitempty"`
}

// AlertChannel finds a channel by name.
func (c *Config) AlertChannel(name string) *AlertChannel {
	for i := range c.Alerts.Channels {
		if c.Alerts.Channels[i].Name == name {
			return &c.Alerts.Channels[i]
		}
	}
	return nil
}

// Wants says whether this channel was chosen for this kind of alert.
func (a *AlertChannel) Wants(k alerts.Kind) bool {
	return k == alerts.Test || slices.Contains(a.Events, k)
}

func (c *Config) validateAlerts() []error {
	var errs []error
	seen := map[string]bool{}
	for _, a := range c.Alerts.Channels {
		bad := func(f string, x ...any) { errs = append(errs, fmt.Errorf("alert channel "+a.Name+": "+f, x...)) }
		if !labelRe.MatchString(a.Name) {
			errs = append(errs, fmt.Errorf("alert channel %q: names are lowercase letters, digits and _", a.Name))
			continue
		}
		if seen[a.Name] {
			bad("the name is used twice")
		}
		seen[a.Name] = true
		switch a.Type {
		case "discord":
			// Still Hidden here means that no earlier configuration had it.
			if a.URL == Hidden {
				bad("the webhook is not known: enter it again, as an https:// address")
			} else if err := alerts.CheckWebhook(a.URL); err != nil {
				bad("%v", err)
			}
		default:
			bad("type %q is not known; it can be discord", a.Type)
		}
		if len(a.Events) == 0 {
			bad("choose at least one kind of alert")
		}
		for _, k := range a.Events {
			if !alerts.Known(k) {
				bad("%q is not a kind of alert", k)
			}
		}
	}
	return errs
}

func (c *Config) hideAlertSecrets() {
	c.Alerts.Channels = append([]AlertChannel(nil), c.Alerts.Channels...)
	for i := range c.Alerts.Channels {
		if c.Alerts.Channels[i].URL != "" {
			c.Alerts.Channels[i].URL = Hidden
		}
	}
}

// takeAlertSecrets keeps the webhook of a channel with the same name and type
// when it comes back as Hidden.
func (c *Config) takeAlertSecrets(old []*Config) {
	for i := range c.Alerts.Channels {
		a := &c.Alerts.Channels[i]
		if a.URL != Hidden {
			continue
		}
		for _, o := range old {
			if o == nil {
				continue
			}
			if x := o.AlertChannel(a.Name); x != nil && x.Type == a.Type && x.URL != Hidden && x.URL != "" {
				a.URL = x.URL
				break
			}
		}
	}
}
