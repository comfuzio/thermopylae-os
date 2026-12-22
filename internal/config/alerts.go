package config

import (
	"fmt"
	"net/mail"
	"slices"
	"strings"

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
	Type string `json:"type"` // discord, telegram, email, push
	// For discord: the channel's webhook. Whoever has it can post there, so it
	// is a secret, kept like the VPN keys.
	URL string `json:"url,omitempty"`
	// For telegram: the bot's token (a secret) and the chat it writes to.
	Token string `json:"token,omitempty"`
	Chat  string `json:"chat,omitempty"`
	// For email: the mail server that sends, always encrypted, and to whom.
	Server   string   `json:"server,omitempty"`
	Port     int      `json:"port,omitempty"`     // 587 with starttls, 465 with tls, unless set
	Security string   `json:"security,omitempty"` // starttls (default) or tls
	User     string   `json:"user,omitempty"`
	Password string   `json:"password,omitempty"` // a secret
	From     string   `json:"from,omitempty"`
	To       []string `json:"to,omitempty"`
	// push needs nothing more: browsers sign up for it in the web interface.

	Events []alerts.Kind `json:"events"`
	// Details allows addresses and device names in messages.
	Details bool `json:"details,omitempty"`

	// moved is set when a stored secret was not reused because it would go
	// somewhere else than where it was entered for.
	moved bool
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

// MailPort is the port the mail server is reached on.
func (a *AlertChannel) MailPort() int {
	switch {
	case a.Port != 0:
		return a.Port
	case a.Security == "tls":
		return 465
	}
	return 587
}

// secrets are the fields that are shown as Hidden.
func (a *AlertChannel) secrets() []*string { return []*string{&a.URL, &a.Token, &a.Password} }

// target is where the secrets of a channel go. A stored secret is reused only
// for the same target, so that changing where a channel sends never takes the
// old secret along. A webhook is its own target (the whole address is the
// secret), and a bot token only ever goes to Telegram; a mail password goes to
// one server, port and kind of encryption, for one user.
func (a *AlertChannel) target() string {
	if a.Type != "email" {
		return a.Type
	}
	sec := a.Security
	if sec == "" {
		sec = "starttls"
	}
	return fmt.Sprintf("email %s %d %s %s", strings.ToLower(a.Server), a.MailPort(), sec, a.User)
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
		// Fields of another type are refused, so that a secret is never kept
		// where nothing uses it.
		other := func(name string, set bool) {
			if set {
				bad("%s is not used by %s", name, a.Type)
			}
		}
		discord, telegram, email := a.Type == "discord", a.Type == "telegram", a.Type == "email"
		other("url", !discord && a.URL != "")
		other("token", !telegram && a.Token != "")
		other("chat", !telegram && a.Chat != "")
		other("server", !email && a.Server != "")
		other("port", !email && a.Port != 0)
		other("security", !email && a.Security != "")
		other("user", !email && a.User != "")
		other("password", !email && a.Password != "")
		other("from", !email && a.From != "")
		other("to", !email && len(a.To) > 0)
		switch a.Type {
		case "discord":
			// Still Hidden here means that no earlier configuration had it.
			if a.URL == Hidden {
				bad("the webhook is not known: enter it again, as an https:// address")
			} else if err := alerts.CheckWebhook(a.URL); err != nil {
				bad("%v", err)
			}
		case "telegram":
			if a.Token == Hidden {
				bad("the bot token is not known: enter it again")
			} else if err := alerts.CheckTelegram(a.Token, a.Chat); err != nil {
				bad("%v", err)
			}
		case "email":
			switch {
			case a.Password == Hidden && a.moved:
				bad("the mail server, port, security or user changed, and the old password is never sent anywhere else: enter it again")
			case a.Password == Hidden:
				bad("the password is not known: enter it again")
			}
			if a.Security != "" && a.Security != "starttls" && a.Security != "tls" {
				bad("security %q is not known; it can be starttls or tls. Mail is never sent unencrypted", a.Security)
			}
			if err := alerts.CheckMailServer(a.Server); err != nil {
				bad("%v", err)
			}
			if a.Port < 0 || a.Port > 65535 {
				bad("port %d is not a port", a.Port)
			}
			if (a.User == "") != (a.Password == "") {
				bad("give both a user and a password, or neither")
			}
			if _, err := mail.ParseAddress(a.From); err != nil {
				bad("from %q is not an email address", a.From)
			}
			if len(a.To) == 0 || len(a.To) > 10 {
				bad("send to one address, and at most 10")
			}
			for _, to := range a.To {
				if _, err := mail.ParseAddress(to); err != nil {
					bad("to %q is not an email address", to)
				}
			}
		case "push":
		default:
			bad("type %q is not known; it can be discord, telegram, email or push", a.Type)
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
		for _, s := range c.Alerts.Channels[i].secrets() {
			if *s != "" {
				*s = Hidden
			}
		}
	}
}

// takeAlertSecrets keeps the secrets of a channel with the same name and type
// when they come back as Hidden, but only while they would go to the same
// place (see target). Otherwise they stay Hidden, and validation asks for them.
func (c *Config) takeAlertSecrets(old []*Config) {
	for i := range c.Alerts.Channels {
		a := &c.Alerts.Channels[i]
		for n, s := range a.secrets() {
			if *s != Hidden {
				continue
			}
			for _, o := range old {
				if o == nil {
					continue
				}
				x := o.AlertChannel(a.Name)
				if x == nil || x.Type != a.Type {
					continue
				}
				v := *x.secrets()[n]
				if v == Hidden || v == "" {
					continue
				}
				if x.target() != a.target() {
					a.moved = true
					continue
				}
				*s = v
				a.moved = false
				break
			}
		}
	}
}
