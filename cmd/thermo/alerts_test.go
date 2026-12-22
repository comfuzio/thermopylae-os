package main

import (
	"strings"
	"testing"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/alerts"
	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/store"
)

func TestUndone(t *testing.T) {
	s, err := alerts.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	history := []store.Event{
		{Time: now, From: 1, To: 2, Result: "reverted", Reason: "not confirmed in time"},
		{Time: now, From: 2, To: 3, Result: "confirmed"},
	}
	undone(s, history)
	if len(s.List()) != 0 {
		t.Fatal("the first start must not report old history")
	}
	history = append(history,
		store.Event{Time: now, From: 3, To: 4, Result: "reverted", Reason: "not confirmed in time"},
		store.Event{Time: now, From: 4, To: 5, Result: "reverted", Reason: "undone by the administrator"},
		store.Event{Time: now, From: 4, To: 6, Result: "confirmed"})
	undone(s, history)
	l := s.List()
	if len(l) != 1 || l[0].Kind != alerts.ChangeUndone || !strings.Contains(l[0].Text, "not confirmed in time") || !strings.Contains(l[0].Text, "configuration 3 runs again") {
		t.Fatalf("got %+v", l)
	}
	undone(s, history)
	if len(s.List()) != 1 {
		t.Fatal("the same history must not be reported twice")
	}
}

func TestAlertChannels(t *testing.T) {
	c := &config.Config{Alerts: config.Alerts{Channels: []config.AlertChannel{
		{Name: "team", Type: "discord", URL: "https://discord.com/api/webhooks/1/a", Events: []alerts.Kind{alerts.WANDown}},
	}}}
	chs := alertChannels(c)
	if len(chs) != 1 || chs[0].Name != "team" || !chs[0].Wants(alerts.WANDown) || chs[0].Wants(alerts.VPNDown) {
		t.Fatalf("got %+v", chs)
	}
	key := chs[0].Key
	c.Alerts.Channels[0].URL = "https://discord.com/api/webhooks/1/b"
	if alertChannels(c)[0].Key == key {
		t.Error("a new webhook must give a new key, so that a refused channel is tried again")
	}
	if strings.Contains(key, "discord.com") {
		t.Error("the key must not hold the webhook")
	}
}

func TestAlertChannelKinds(t *testing.T) {
	ev := []alerts.Kind{alerts.WANDown}
	c := &config.Config{Alerts: config.Alerts{Channels: []config.AlertChannel{
		{Name: "phone", Type: "telegram", Token: "1:abc", Chat: "5", Events: ev},
		{Name: "mail", Type: "email", Server: "smtp.example.com", Security: "tls", User: "u", Password: "p", From: "a@example.com", To: []string{"b@example.com"}, Events: ev},
		{Name: "browser", Type: "push", Events: ev},
	}}}
	push.set(c)
	chs := alertChannels(c)
	if len(chs) != 3 {
		t.Fatalf("got %+v", chs)
	}
	if tg, ok := chs[0].Sender.(alerts.Telegram); !ok || tg.Token != "1:abc" || tg.Chat != "5" {
		t.Errorf("telegram: %+v", chs[0].Sender)
	}
	if m, ok := chs[1].Sender.(alerts.Email); !ok || !m.TLS || m.Port != 465 || m.Password != "p" {
		t.Errorf("email: %+v", chs[1].Sender)
	}
	if p, ok := chs[2].Sender.(alerts.Push); !ok || p.Channel != "browser" {
		t.Errorf("push: %+v", chs[2].Sender)
	}
	if !push.has("browser") || push.has("mail") {
		t.Error("only push channels take browsers")
	}
	key := chs[1].Key
	c.Alerts.Channels[1].Password = "q"
	key2 := alertChannels(c)[1].Key
	if key2 == key {
		t.Error("a new password must give a new key")
	}
	c.Alerts.Channels[1].Events = append(c.Alerts.Channels[1].Events, alerts.WANUp)
	if alertChannels(c)[1].Key != key2 {
		t.Error("other events are no reason to try a refused channel again")
	}
}
