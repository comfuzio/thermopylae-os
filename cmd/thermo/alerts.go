package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"math/rand/v2"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/alerts"
	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/netd"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
	"github.com/comfuzio/thermopylae-os/internal/store"
)

// runAlerts keeps the list of alerts and sends them to the configured channels.
// It only reads from the rest of the router, so nothing here can stop routing
// or the undo of changes.
func runAlerts([]string) error {
	dir := os.Getenv("STATE_DIRECTORY")
	s, err := alerts.Open(dir)
	if err != nil {
		return err
	}
	if push.key, err = alerts.LoadVAPID(dir); err != nil {
		return err
	}
	push.browsers = alerts.LoadBrowsers(dir)
	rpc.ServeAPI(rpc.AlertsAPI, func(op string, decode func(any) error) (any, error) {
		switch op {
		case "list":
			st := s.Statuses()
			for i := range st {
				if n, ok := push.count(st[i].Name); ok {
					st[i].Browsers = &n
				}
			}
			return struct {
				Alerts   []alerts.Alert         `json:"alerts"`
				Channels []alerts.ChannelStatus `json:"channels"`
			}{s.List(), st}, nil
		case "push":
			// What a browser needs to sign up, and what it signed up for.
			var endpoint string
			if err := decode(&endpoint); err != nil {
				return nil, err
			}
			return struct {
				Key      string   `json:"key"`
				Channels []string `json:"channels"`
			}{push.key.Public(), push.browsers.Channels(endpoint)}, nil
		case "subscribe":
			var q struct {
				Channel      string              `json:"channel"`
				Subscription alerts.Subscription `json:"subscription"`
			}
			if err := decode(&q); err != nil {
				return nil, err
			}
			if !push.has(q.Channel) {
				return nil, &rpc.Error{Text: "there is no push channel " + q.Channel + " in the running configuration", Code: 422}
			}
			if err := push.browsers.Add(q.Channel, q.Subscription, time.Now()); err != nil {
				return nil, &rpc.Error{Text: err.Error(), Code: 422}
			}
			s.Forgive(q.Channel)
			return nil, nil
		case "unsubscribe":
			var q struct {
				Channel  string `json:"channel"`
				Endpoint string `json:"endpoint"`
			}
			if err := decode(&q); err != nil {
				return nil, err
			}
			push.browsers.Remove(q.Channel, q.Endpoint)
			return nil, nil
		case "dyndns":
			return names.list(), nil
		case "dyndns-update":
			var host string
			if err := decode(&host); err != nil {
				return nil, err
			}
			if !names.again(host) {
				return nil, &rpc.Error{Text: "the running configuration does not have the name " + host, Code: 422}
			}
			return nil, nil
		case "test":
			var name string
			if err := decode(&name); err != nil {
				return nil, err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := s.Test(ctx, name, time.Now()); err != nil {
				return nil, &rpc.Error{Text: err.Error(), Code: 502}
			}
			return nil, nil
		}
		return nil, fmt.Errorf("unknown operation %q", op)
	})
	stuck := make(chan alerts.Alert, 10)
	go keepNames(dir, stuck)
	ready()
	gen := -1
	for {
		gen = alertsRound(s, gen)
		for len(stuck) > 0 {
			s.Add(<-stuck, time.Now())
		}
		time.Sleep(5 * time.Second)
	}
}

// push is what browser notifications need: the router's key, the browsers,
// and which channels of the running configuration are push channels.
var push pushState

type pushState struct {
	key      *alerts.VAPID
	browsers *alerts.Browsers
	mu       sync.Mutex
	channels []string
}

func (p *pushState) has(name string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Contains(p.channels, name)
}

// count is how many browsers a push channel has.
func (p *pushState) count(name string) (int, bool) {
	if !p.has(name) {
		return 0, false
	}
	return len(p.browsers.Of(name)), true
}

// set takes the push channels of a new configuration. Browsers of channels
// that are gone are forgotten.
func (p *pushState) set(c *config.Config) {
	var names []string
	for _, a := range c.Alerts.Channels {
		if a.Type == "push" {
			names = append(names, a.Name)
		}
	}
	p.mu.Lock()
	p.channels = names
	p.mu.Unlock()
	if p.browsers != nil {
		p.browsers.Keep(names)
	}
}

// showAlerts prints the channels and the latest alerts.
func showAlerts(args []string) error {
	if len(args) == 2 && args[0] == "test" {
		if err := rpc.Call(rpc.AlertsAPI, "test", args[1], nil, 40*time.Second); err != nil {
			return rootHint(err)
		}
		fmt.Printf("A test message went to %s.\n", args[1])
		return nil
	}
	var l struct {
		Alerts   []alerts.Alert         `json:"alerts"`
		Channels []alerts.ChannelStatus `json:"channels"`
	}
	if err := rpc.Call(rpc.AlertsAPI, "list", nil, &l, 10*time.Second); err != nil {
		return rootHint(err)
	}
	if len(args) > 0 && args[0] == "-json" {
		return json.NewEncoder(os.Stdout).Encode(l)
	}
	if len(l.Channels) == 0 {
		fmt.Println("No alert channels: alerts are only listed here and in the web interface.")
	}
	for _, c := range l.Channels {
		fmt.Printf("%-16s %-9s %d waiting  %s\n", c.Name, c.State, c.Waiting, c.Error)
	}
	fmt.Println()
	for i, a := range l.Alerts {
		if i == 20 {
			fmt.Printf("... and %d older\n", len(l.Alerts)-20)
			break
		}
		fmt.Printf("%s  %-7s %s\n", a.Time.Local().Format("2006-01-02 15:04:05"), a.Level, a.Text)
	}
	return nil
}

// alertsRound reads what is new, and sends what is due. It returns the
// configuration it used.
func alertsRound(s *alerts.Service, gen int) int {
	var st netd.Status
	if err := rpc.Call(rpc.NetdAPI, "status", nil, &st, 10*time.Second); err != nil {
		log.Printf("status: %v", err) // netd is restarting: try again next round
		return gen
	}
	if st.Gen != gen {
		var chs []alerts.Channel
		router := "thermopylae"
		if st.Gen > 0 {
			if c, _, err := disk.Load(st.Gen); err == nil {
				push.set(c)
				router, chs = c.Hostname, alertChannels(c)
			} else {
				log.Printf("configuration %d: %v", st.Gen, err)
			}
		}
		s.SetChannels(router, chs)
		gen = st.Gen
	}

	var events []netd.Event
	if err := rpc.Call(rpc.NetdAPI, "events", s.Cursors["netd"], &events, 10*time.Second); err == nil {
		for _, e := range events {
			if e.Kind != "" {
				s.Add(alerts.Alert{Time: e.Time, Kind: e.Kind, Subject: e.Subject, Level: e.Level, Text: e.Text}, time.Now())
			}
			s.Cursors["netd"] = e.ID
		}
	}
	undone(s, disk.History())
	s.SaveCursors()

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	s.Step(ctx, time.Now(), rand.Float64)
	return gen
}

// undone turns changes that nobody confirmed into alerts. An undo that the
// administrator chose is not news to them.
func undone(s *alerts.Service, history []store.Event) {
	seen, ok := s.Cursors["history"]
	if !ok || int(seen) > len(history) {
		// The first start, or the history was cut: what is there is old news.
		s.Cursors["history"] = int64(len(history))
		return
	}
	for _, e := range history[seen:] {
		if e.Result == "reverted" && e.Reason != "undone by the administrator" {
			s.Add(alerts.Alert{Time: e.Time, Kind: alerts.ChangeUndone, Level: "warning",
				Text: fmt.Sprintf("a change was undone (%s): configuration %d runs again", e.Reason, e.From)}, time.Now())
		}
	}
	s.Cursors["history"] = int64(len(history))
}

// alertChannels makes the service's channels from a configuration.
func alertChannels(c *config.Config) []alerts.Channel {
	var out []alerts.Channel
	for _, a := range c.Alerts.Channels {
		ch := a
		var sender alerts.Sender
		switch ch.Type {
		case "discord":
			sender = alerts.Discord{URL: ch.URL}
		case "telegram":
			// THERMO_TELEGRAM_API is for tests, which have their own Telegram.
			sender = alerts.Telegram{Token: ch.Token, Chat: ch.Chat, API: os.Getenv("THERMO_TELEGRAM_API")}
		case "email":
			sender = alerts.Email{Server: ch.Server, Port: ch.MailPort(), TLS: ch.Security == "tls", User: ch.User, Password: ch.Password, From: ch.From, To: ch.To}
		case "push":
			sender = alerts.Push{Channel: ch.Name, Key: push.key, Browsers: push.browsers}
		default:
			continue
		}
		// The key changes with every setting that reaches the service, so
		// that a refused channel is tried again once it is changed.
		ch.Events, ch.Details = nil, false
		raw, _ := json.Marshal(ch)
		sum := sha256.Sum256(raw)
		out = append(out, alerts.Channel{Name: a.Name, Wants: a.Wants, Details: a.Details, Sender: sender, Key: hex.EncodeToString(sum[:8])})
	}
	return out
}
