package netd

// The server for speed tests: on for a while, for chosen networks. It is not
// part of the configuration, because it ends by itself.
// SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/compile"
	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
	"github.com/comfuzio/thermopylae-os/internal/speed"
)

// SpeedPlace is where the server can be reached, if somebody chooses it.
type SpeedPlace struct {
	ID      string     `json:"id"` // network:NAME or wireguard:NAME
	Name    string     `json:"name"`
	Address netip.Addr `json:"address"` // of the router there
	dev     string
}

// SpeedTest is what the page shows.
type SpeedTest struct {
	Places []SpeedPlace `json:"places"`
	On     []string     `json:"on"` // the chosen ones, while it is on
	Until  time.Time    `json:"until,omitzero"`
	Port   int          `json:"port"`
	// Running: it answers. On without it means that it could not start.
	Running bool `json:"running"`
}

// SpeedWish turns it on for some minutes, or off if nothing is chosen.
type SpeedWish struct {
	On      []string `json:"on"`
	Minutes int      `json:"minutes"`
}

// speedPlaces are the own networks and WireGuard servers, never the internet.
func speedPlaces(c *config.Config) []SpeedPlace {
	out := []SpeedPlace{}
	for i := range c.Networks {
		if n := &c.Networks[i]; !n.Containers() {
			out = append(out, SpeedPlace{"network:" + n.Name, n.Name, n.Gateway(), n.Dev()})
		}
	}
	for _, w := range c.Servers() {
		a, _ := w.Server()
		out = append(out, SpeedPlace{"wireguard:" + w.Name, w.Name, a, w.Dev()})
	}
	return out
}

// speedPort opens the firewall for as long as the server is on. nftables closes
// it by itself, also if this program does not run then.
func speedPort(c *config.Config, w speed.Wish, now time.Time) string {
	var devs []string
	for _, p := range speedPlaces(c) {
		if slices.Contains(w.On, p.ID) {
			devs = append(devs, p.dev)
		}
	}
	return compile.SpeedUpdate(devs, w.Until.Sub(now))
}

func (d *Daemon) SpeedServer() *SpeedTest {
	d.mu.Lock()
	c := d.cfg
	d.mu.Unlock()
	out := &SpeedTest{Places: []SpeedPlace{}, On: []string{}, Port: speed.Port}
	if c == nil {
		return out
	}
	out.Places = speedPlaces(c)
	w := speed.Read(speed.WishFile)
	if !time.Now().Before(w.Until) {
		return out
	}
	for _, p := range out.Places {
		if slices.Contains(w.On, p.ID) {
			out.On = append(out.On, p.ID)
		}
	}
	if len(out.On) > 0 {
		out.Until, out.Running = w.Until, unitRuns(speed.Unit)
	}
	return out
}

func (d *Daemon) SetSpeedServer(w SpeedWish) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cfg == nil {
		return &rpc.Error{Text: "the router has no configuration yet", Code: 409}
	}
	s, names, err := speedWish(d.cfg, w, time.Now())
	if err != nil {
		return err
	}
	if len(s.On) == 0 {
		os.Remove(speed.WishFile)
		if err := nft(compile.SpeedUpdate(nil, 0)); err != nil {
			return err
		}
		return service("stop", speed.Unit)
	}
	b, _ := json.Marshal(s)
	if _, err := writeFile(speed.WishFile, b); err != nil {
		return err
	}
	if err := service("restart", speed.Unit); err != nil {
		return err
	}
	if err := nft(speedPort(d.cfg, s, time.Now())); err != nil {
		return err
	}
	d.news.add("info", "Speed test server: turned on for %s, in %s", minutes(w.Minutes), strings.Join(names, ", "))
	return nil
}

func minutes(n int) string {
	if n == 1 {
		return "1 minute"
	}
	return fmt.Sprintf("%d minutes", n)
}

// speedWish checks what somebody chose.
func speedWish(c *config.Config, w SpeedWish, now time.Time) (s speed.Wish, names []string, err error) {
	if len(w.On) == 0 {
		return s, nil, nil
	}
	if w.Minutes < 1 || w.Minutes > 240 {
		return s, nil, &rpc.Error{Text: "minutes must be 1 to 240", Code: 422}
	}
	places := speedPlaces(c)
	for _, id := range w.On {
		i := slices.IndexFunc(places, func(p SpeedPlace) bool { return p.ID == id })
		if i < 0 {
			return s, nil, &rpc.Error{Text: fmt.Sprintf("%q is not a network or WireGuard server of this router", id), Code: 422}
		}
		if !slices.Contains(s.On, id) {
			s.On, names = append(s.On, id), append(names, places[i].Name)
		}
	}
	s.Until = now.Add(time.Duration(w.Minutes) * time.Minute).UTC().Truncate(time.Second)
	return s, names, nil
}
