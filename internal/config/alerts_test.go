package config

import (
	"errors"
	"os"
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
