package config

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/alerts"
)

func TestAlertSecrets(t *testing.T) {
	raw, err := os.ReadFile("testdata/full.json")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	const hook = "https://discord.com/api/webhooks/1/example"
	shown := string(c.WithoutSecrets().JSON())
	if strings.Contains(shown, hook) || !strings.Contains(shown, `"url": "hidden"`) {
		t.Fatalf("the webhook must not be shown:\n%s", shown)
	}
	if c.AlertChannel("team").URL != hook {
		t.Fatal("hiding must not change the original")
	}
	back, err := ParseWith([]byte(shown), c)
	if err != nil {
		t.Fatal(err)
	}
	if back.AlertChannel("team").URL != hook {
		t.Errorf("a shown and reapplied configuration lost its webhook")
	}
	// A new channel cannot borrow another channel's webhook.
	renamed := strings.Replace(shown, `"name": "team"`, `"name": "other"`, 1)
	if _, err := ParseWith([]byte(renamed), c); err == nil || !strings.Contains(err.Error(), "https://") {
		t.Errorf("a renamed channel kept a hidden webhook: %v", err)
	}
}

func TestAlertWants(t *testing.T) {
	a := AlertChannel{Events: []alerts.Kind{alerts.WANDown}}
	if !a.Wants(alerts.WANDown) || a.Wants(alerts.VPNDown) || !a.Wants(alerts.Test) {
		t.Error("Wants is wrong")
	}
}

func TestAlertChannelTypes(t *testing.T) {
	const token = "123456:AAbbCCddEEffGGhhIIjjKKllMMnnOOppQQ"
	raw, _ := os.ReadFile("testdata/full.json")
	c, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	ev := []alerts.Kind{alerts.WANDown}
	c.Alerts.Channels = append(c.Alerts.Channels,
		AlertChannel{Name: "phone", Type: "telegram", Token: token, Chat: "-1001", Events: ev},
		AlertChannel{Name: "mail", Type: "email", Server: "smtp.example.com", User: "router", Password: "pw", From: "Gate <gate@example.com>", To: []string{"a@example.com"}, Events: ev},
		AlertChannel{Name: "browser", Type: "push", Events: ev})
	if errs := c.validateAlerts(); len(errs) > 0 {
		t.Fatal(errs)
	}
	if c.AlertChannel("mail").MailPort() != 587 {
		t.Error("STARTTLS is on 587")
	}
	shown := c.WithoutSecrets()
	if shown.AlertChannel("phone").Token != Hidden || shown.AlertChannel("mail").Password != Hidden || shown.AlertChannel("mail").User != "router" {
		t.Errorf("secrets: %+v %+v", shown.AlertChannel("phone"), shown.AlertChannel("mail"))
	}
	back, err := ParseWith(shown.JSON(), c)
	if err != nil {
		t.Fatal(err)
	}
	if back.AlertChannel("phone").Token != token || back.AlertChannel("mail").Password != "pw" {
		t.Error("hidden secrets must come back")
	}
	// A channel that changes type does not keep the secret of the old one.
	again := strings.Replace(string(shown.JSON()), `"type": "telegram"`, `"type": "discord"`, 1)
	if _, err := ParseWith([]byte(again), c); err == nil {
		t.Error("a discord channel with a telegram token")
	}

	for _, x := range []struct {
		change func(a *AlertChannel)
		want   string
	}{
		{func(a *AlertChannel) { a.Type, a.Token, a.Chat = "telegram", "123", "1" }, "BotFather"},
		{func(a *AlertChannel) { a.Type, a.Token, a.Chat = "telegram", token, "me" }, "@name"},
		{func(a *AlertChannel) { a.Type, a.Token, a.Chat = "telegram", Hidden, "1" }, "enter it again"},
		{func(a *AlertChannel) { a.Type = "push"; a.Server = "x" }, "server is not used by push"},
		{func(a *AlertChannel) { a.Type = "discord"; a.URL = "https://discord.com/x"; a.Token = token }, "token is not used by discord"},
		{func(a *AlertChannel) { a.Type = "pager" }, "discord, telegram, email or push"},
	} {
		a := AlertChannel{Name: "x", Events: ev}
		x.change(&a)
		d := &Config{Alerts: Alerts{Channels: []AlertChannel{a}}}
		if errs := d.validateAlerts(); len(errs) == 0 || !strings.Contains(errors.Join(errs...).Error(), x.want) {
			t.Errorf("%+v: %v", a, errs)
		}
	}
	mail := func(f func(a *AlertChannel)) string {
		a := AlertChannel{Name: "m", Type: "email", Server: "smtp.example.com", From: "gate@example.com", To: []string{"a@example.com"}, Events: ev}
		f(&a)
		return errors.Join((&Config{Alerts: Alerts{Channels: []AlertChannel{a}}}).validateAlerts()...).Error()
	}
	for want, f := range map[string]func(a *AlertChannel){
		"never sent unencrypted":     func(a *AlertChannel) { a.Security = "none" },
		"without a port":             func(a *AlertChannel) { a.Server = "smtp.example.com:25" },
		"both a user and a password": func(a *AlertChannel) { a.User = "router" },
		"not an email address":       func(a *AlertChannel) { a.From = "gate" },
		"at most 10":                 func(a *AlertChannel) { a.To = nil },
		"is not a port":              func(a *AlertChannel) { a.Port = 70000 },
	} {
		if !strings.Contains(mail(f), want) {
			t.Errorf("want %q, got %s", want, mail(f))
		}
	}
	if (&AlertChannel{Security: "tls"}).MailPort() != 465 || (&AlertChannel{Port: 2525}).MailPort() != 2525 {
		t.Error("ports")
	}
}

// A stored secret never goes somewhere the owner did not enter it for: a mail
// password stays with its server, port, security and user.
func TestAlertSecretsStayWithTheirServer(t *testing.T) {
	ev := []alerts.Kind{alerts.WANDown}
	mail := AlertChannel{Name: "mail", Type: "email", Server: "smtp.example.com", User: "router", Password: "pw",
		From: "gate@example.com", To: []string{"a@example.com"}, Events: ev}
	raw, _ := os.ReadFile("testdata/full.json")
	old, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	old.Alerts.Channels = []AlertChannel{mail,
		{Name: "phone", Type: "telegram", Token: "123456:AAbbCCddEEffGGhhIIjjKKllMMnnOOppQQ", Chat: "-1001", Events: ev},
		{Name: "team", Type: "discord", URL: "https://discord.com/api/webhooks/1/abc", Events: ev}}
	if _, err := ParseWith(old.JSON()); err != nil {
		t.Fatal(err)
	}
	parse := func(f func(c *Config)) (*Config, error) {
		c := old.WithoutSecrets()
		f(c)
		return ParseWith(c.JSON(), old)
	}
	for name, f := range map[string]func(a *AlertChannel){
		"server":   func(a *AlertChannel) { a.Server = "smtp.evil.example" },
		"port":     func(a *AlertChannel) { a.Port = 2525 },
		"security": func(a *AlertChannel) { a.Security = "tls" },
		"user":     func(a *AlertChannel) { a.User = "someone" },
	} {
		_, err := parse(func(c *Config) { f(c.AlertChannel("mail")) })
		if err == nil || !strings.Contains(err.Error(), "never sent anywhere else: enter it again") {
			t.Errorf("%s changed, and the password went along: %v", name, err)
		}
	}
	// What does not change where it goes keeps the secrets.
	c, err := parse(func(c *Config) {
		m := c.AlertChannel("mail")
		m.Port, m.Security, m.Server = 587, "starttls", "SMTP.example.com"
		m.To, m.Details = []string{"b@example.com"}, true
		c.AlertChannel("phone").Chat = "@family_group"
		c.AlertChannel("team").Events = []alerts.Kind{alerts.WANDown, alerts.WANUp}
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.AlertChannel("mail").Password != "pw" || c.AlertChannel("phone").Token == Hidden || c.AlertChannel("team").URL == Hidden {
		t.Errorf("secrets lost: %+v", c.Alerts.Channels)
	}
	// A new password for the new server is fine.
	if _, err := parse(func(c *Config) {
		m := c.AlertChannel("mail")
		m.Server, m.Password = "smtp.other.example", "new"
	}); err != nil {
		t.Error(err)
	}
	// Going back to an earlier server takes the password that belonged to it,
	// from the history, and not the one of the running server.
	moved := *old
	moved.Alerts.Channels = slices.Clone(old.Alerts.Channels)
	moved.Alerts.Channels[0].Server, moved.Alerts.Channels[0].Password = "smtp.other.example", "other"
	back := old.WithoutSecrets()
	c, err = ParseWith(back.JSON(), &moved, old)
	if err != nil || c.AlertChannel("mail").Password != "pw" {
		t.Errorf("back to the first server: %v", err)
	}
	// A stored configuration (undo, a settings file) has its secrets in full.
	if c, err := ParseStored(old.JSON()); err != nil || c.AlertChannel("mail").Password != "pw" {
		t.Errorf("stored: %v", err)
	}
}
