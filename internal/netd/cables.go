package netd

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/alerts"
	"github.com/comfuzio/thermopylae-os/internal/config"
)

// sysNet is where the kernel tells about network cards. Tests replace it.
var sysNet = "/sys/class/net"

// sysInt reads a number about a card, or -1.
func sysInt(dev, file string) int {
	b, err := os.ReadFile(filepath.Join(sysNet, dev, file))
	if err != nil { // also for the speed of a card without a link
		return -1
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return -1
	}
	return n
}

// modes are what a card can do, and what it offers to the other side, such as
// "1000baseT/Full".
type modes struct {
	Supported  []string `json:"supported-link-modes"`
	Advertised []string `json:"advertised-link-modes"`
	Negotiates bool     `json:"supports-auto-negotiation"`
}

func modesOf(dev string) (m modes) {
	out, err := run("", "ethtool", "--json", dev)
	var l []modes
	if err == nil && json.Unmarshal(out, &l) == nil && len(l) == 1 {
		m = l[0]
	}
	return m
}

// speedOf reads "2500baseT/Full" as 2500. Half duplex counts as 0: it is of no
// use to anyone who chooses a speed.
func speedOf(mode string) int {
	n, _, ok := strings.Cut(mode, "base")
	v, err := strconv.Atoi(n)
	if !ok || err != nil || !strings.HasSuffix(mode, "/Full") {
		return 0
	}
	return v
}

// speeds are the ones a port can be told to use, slowest first.
func (m modes) speeds() []int {
	l := []int{}
	if !m.Negotiates {
		return l
	}
	for _, x := range m.Supported {
		if v := speedOf(x); slices.Contains(config.Speeds, v) {
			l = append(l, v)
		}
	}
	slices.Sort(l)
	return slices.Compact(l)
}

// offer returns the arguments that make a card offer only one speed, or all for
// 0. It returns none if the card does so already: a change interrupts the link.
//
// The two sides still negotiate. Turning that off instead would leave the other
// side guessing, and gigabit over copper does not work without it.
func (m modes) offer(speed int) ([]string, error) {
	can := m.speeds()
	if speed != 0 && !slices.Contains(can, speed) {
		return nil, fmt.Errorf("the card cannot be set to %d Mbit/s, only to %v", speed, can)
	}
	if speed == 0 {
		// Some cards leave out speeds on purpose. Only what we set is undone.
		now := modes{Supported: m.Advertised, Negotiates: true}.speeds()
		if len(can) < 2 || len(now) != 1 {
			return nil, nil
		}
	}
	args, same := []string{"autoneg", "on", "advertise"}, true
	for _, x := range m.Supported {
		if !strings.Contains(x, "base") {
			continue
		}
		on := speed == 0 || speedOf(x) == speed
		same = same && on == slices.Contains(m.Advertised, x)
		args = append(args, x, map[bool]string{true: "on", false: "off"}[on])
	}
	if same {
		return nil, nil
	}
	return args, nil
}

// setSpeeds makes every port offer what the configuration says. A card that
// cannot do it keeps working as before.
func (d *Daemon) setSpeeds(c *config.Config) {
	for _, p := range c.Ports {
		if index(p.Name) == "" || p.Role == "disabled" {
			continue
		}
		args, err := modesOf(p.Name).offer(p.Speed)
		if err == nil && args != nil {
			_, err = run("", "ethtool", append([]string{"-s", p.Name}, args...)...)
		}
		if err != nil {
			log.Printf("speed of port %s: %v", p.Name, err)
			if p.Speed != 0 {
				d.news.add("warning", "Port %s could not be set to %d Mbit/s", p.Name, p.Speed)
			}
		}
	}
}

// speeds remembers what each card can do. The caller holds the lock.
func (d *Daemon) speeds(dev string) []int {
	key := dev + " " + index(dev)
	l, ok := d.can[key]
	if !ok {
		if d.can == nil {
			d.can = map[string][]int{}
		}
		l = modesOf(dev).speeds()
		d.can[key] = l
	}
	return l
}

const (
	flaps     = 5                // this often
	flapsIn   = 10 * time.Minute // within this time is not normal
	flapsWait = time.Hour        // until it is told again
)

// cables counts how often each link went down.
type cables map[string]*cable

type cable struct {
	downs int // the kernel's counter
	at    []time.Time
	told  time.Time
}

// seen takes the counter of a port, and returns how often the link was lost
// lately if someone should know.
func (c cables) seen(port string, downs int, now time.Time) int {
	x := c[port]
	if x == nil || downs < x.downs { // new, or the card was taken out and came back
		c[port] = &cable{downs: downs}
		return 0
	}
	for range min(downs-x.downs, 1000) {
		x.at = append(x.at, now)
	}
	x.downs = downs
	x.at = slices.DeleteFunc(x.at, func(t time.Time) bool { return now.Sub(t) > flapsIn })
	if len(x.at) < flaps || !x.told.IsZero() && now.Sub(x.told) < flapsWait {
		return 0
	}
	x.told = now
	return len(x.at)
}

// watchCables warns about ports that go up and down. The caller holds the lock.
func (d *Daemon) watchCables(now time.Time) {
	if d.cables == nil {
		d.cables = cables{}
	}
	for _, p := range d.cfg.Ports {
		downs := sysInt(p.Name, "carrier_down_count")
		if p.Role == "disabled" || downs < 0 {
			delete(d.cables, p.Name)
			continue
		}
		if n := d.cables.seen(p.Name, downs, now); n > 0 {
			d.news.alert("warning", alerts.PortUnstable, p.Name, "Port %s lost its link %d times in the last ten minutes. Try another cable, or choose a lower speed for this port", p.Name, n)
		}
	}
}
