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
	s, err := alerts.Open(os.Getenv("STATE_DIRECTORY"))
	if err != nil {
		return err
	}
	rpc.ServeAPI(rpc.AlertsAPI, func(op string, decode func(any) error) (any, error) {
		switch op {
		case "list":
			return struct {
				Alerts   []alerts.Alert         `json:"alerts"`
				Channels []alerts.ChannelStatus `json:"channels"`
			}{s.List(), s.Statuses()}, nil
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
	ready()
	gen := -1
	for {
		gen = alertsRound(s, gen)
		time.Sleep(5 * time.Second)
	}
}

// showAlerts prints the channels and the latest alerts.
func showAlerts(args []string) error {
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
		sum := sha256.Sum256([]byte(ch.Type + "\x00" + ch.URL))
		var sender alerts.Sender
		switch ch.Type {
		case "discord":
			sender = alerts.Discord{URL: ch.URL}
		default:
			continue
		}
		out = append(out, alerts.Channel{Name: ch.Name, Wants: ch.Wants, Details: ch.Details, Sender: sender, Key: hex.EncodeToString(sum[:8])})
	}
	return out
}
