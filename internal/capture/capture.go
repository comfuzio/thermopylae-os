// Package capture records network traffic for a while, to find out what is
// wrong. thermo-netd says what to record and starts Run, a service of its own
// without other rights than to listen. The web interface reads the files.
// SPDX-License-Identifier: AGPL-3.0-or-later
package capture

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/foreign"
)

const (
	Unit        = "thermo-capture.service"
	RequestFile = "/run/thermopylae/capture.json" // written by thermo-netd, read by Run
	RunDir      = "/run/thermo-capture"           // what is being recorded now
	StateDir    = "/var/lib/thermopylae-capture"  // the files
	Keep        = 24 * time.Hour                  // then a file is deleted: it may hold private data
	most        = 5                               // files at once
	headers     = 128                             // bytes of each packet, unless everything is wanted
)

// Wish is what someone asks for.
type Wish struct {
	On       string `json:"on"`       // network:home, wan:wan1, vpn:sweden or port:trunk1
	Address  string `json:"address"`  // only this device or range; IPv4, IPv6 or a hardware address
	Protocol string `json:"protocol"` // tcp, udp, icmp, arp, or empty
	Port     int    `json:"port"`     // 0: all
	Filter   string `json:"filter"`   // one more condition, in tcpdump's language
	Full     bool   `json:"full"`     // whole packets, not only their start
	Seconds  int    `json:"seconds"`
	MB       int    `json:"mb"`
	// The connection that asks, to leave it out: the browser and the router.
	Client netip.Addr `json:"client,omitzero"`
	Router netip.Addr `json:"router,omitzero"`
}

// Request is a checked wish, for Run.
type Request struct {
	ID      string `json:"id"`
	On      string `json:"on"`
	Dev     string `json:"dev"`
	Filter  string `json:"filter,omitempty"`
	Full    bool   `json:"full"`
	Seconds int    `json:"seconds"`
	MB      int    `json:"mb"`
}

// Capture is one recording: running, or a file.
type Capture struct {
	Request
	State   string    `json:"state"` // starting, running, done, failed
	Started time.Time `json:"started"`
	Updated time.Time `json:"updated"`
	Packets int64     `json:"packets"`
	Bytes   int64     `json:"bytes"`             // size of the file
	Dropped int64     `json:"dropped,omitempty"` // packets that came too fast to record
	End     string    `json:"end,omitempty"`     // time, size, stopped, gone (the connection went away)
	Problem string    `json:"problem,omitempty"`
	Lines   []string  `json:"lines,omitempty"` // the last packets as text
}

var (
	id  = regexp.MustCompile(`^\d{8}-\d{6}$`)
	mac = regexp.MustCompile(`^([0-9a-f]{2}:){5}[0-9a-f]{2}$`)
)

// File is where the packets of a recording are.
func File(name string) (string, error) {
	if !id.MatchString(name) {
		return "", errors.New("there is no such recording")
	}
	return filepath.Join(StateDir, name+".pcap"), nil
}

// Request checks a wish. dev is the interface behind On; tagged tells that
// packets with VLAN tags pass there.
func (w Wish) Request(dev string, tagged bool, now time.Time) (*Request, error) {
	if w.Seconds < 5 || w.Seconds > 3600 {
		return nil, errors.New("a recording takes 5 seconds to 1 hour")
	}
	if w.MB < 1 || w.MB > 500 {
		return nil, errors.New("a recording may be 1 to 500 MB large")
	}
	var parts []string
	if a := strings.ToLower(strings.TrimSpace(w.Address)); a != "" {
		if ip, err := netip.ParseAddr(a); err == nil && ip.Zone() == "" {
			parts = append(parts, "host "+ip.Unmap().String())
		} else if p, err := netip.ParsePrefix(a); err == nil {
			parts = append(parts, "net "+p.Masked().String())
		} else if mac.MatchString(a) {
			parts = append(parts, "ether host "+a)
		} else {
			return nil, fmt.Errorf("%q is not an address, a range or a hardware address", w.Address)
		}
	}
	switch w.Protocol {
	case "", "tcp", "udp":
	case "icmp":
		parts = append(parts, "(icmp or icmp6)")
	case "arp":
		parts = append(parts, "arp")
	default:
		return nil, fmt.Errorf("the protocol %q is not known here", w.Protocol)
	}
	ports := w.Protocol == "" || w.Protocol == "tcp" || w.Protocol == "udp"
	switch {
	case w.Port < 0 || w.Port > 65535:
		return nil, errors.New("a port is a number from 1 to 65535")
	case w.Port > 0 && !ports:
		return nil, fmt.Errorf("%s has no ports", w.Protocol)
	case w.Port > 0:
		parts = append(parts, strings.TrimSpace(fmt.Sprintf("%s port %d", w.Protocol, w.Port)))
	case w.Protocol != "" && ports:
		parts = append(parts, w.Protocol)
	}
	if f := strings.TrimSpace(w.Filter); f != "" {
		if len(f) > 500 || strings.ContainsFunc(f, func(r rune) bool { return r < ' ' || r > '~' }) {
			return nil, errors.New("the filter may have at most 500 letters, digits and signs")
		}
		if !balanced(f) {
			return nil, errors.New("the filter has a bracket that does not fit")
		}
		parts = append(parts, "("+f+")")
	}
	// With tags, "not this connection" would be true for every tagged packet.
	if w.Client.IsValid() && w.Router.IsValid() && !tagged {
		parts = append(parts, fmt.Sprintf("not (host %s and host %s and tcp port 443)", w.Client.Unmap(), w.Router.Unmap()))
	}
	filter := strings.Join(parts, " and ")
	if tagged && filter != "" {
		// "vlan" moves everything after it behind the tag, so it comes last.
		filter = fmt.Sprintf("(%s) or (vlan and (%s))", filter, filter)
	}
	return &Request{ID: now.UTC().Format("20060102-150405"), On: w.On, Dev: dev, Filter: filter, Full: w.Full, Seconds: w.Seconds, MB: w.MB}, nil
}

// balanced keeps an own filter inside the brackets around it.
func balanced(s string) bool {
	n := 0
	for _, r := range s {
		switch r {
		case '(':
			n++
		case ')':
			n--
		}
		if n < 0 {
			return false
		}
	}
	return n == 0
}

// List returns the finished recordings, newest first, and deletes those that
// are too old or too many.
func List(dir string, now time.Time) []Capture {
	names, _ := filepath.Glob(filepath.Join(dir, "*.pcap"))
	slices.Sort(names)
	slices.Reverse(names)
	out := []Capture{}
	for _, n := range names {
		base := strings.TrimSuffix(filepath.Base(n), ".pcap")
		if !id.MatchString(base) {
			continue
		}
		began, _ := time.Parse("20060102-150405", base)
		if age := now.Sub(began); age > Keep+time.Hour || age < -time.Hour || len(out) >= most {
			Delete(dir, base)
			continue
		}
		var c Capture
		if !Read(strings.TrimSuffix(n, ".pcap")+".json", &c) || c.ID != base {
			continue // it is being recorded
		}
		out = append(out, c)
	}
	return out
}

// Delete removes a recording.
func Delete(dir, name string) error {
	if !id.MatchString(name) {
		return errors.New("there is no such recording")
	}
	var errs []error
	for _, end := range []string{".pcap", ".json"} {
		if err := os.Remove(filepath.Join(dir, name+end)); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Read reads a file with JSON in it, and tells whether that worked. The files
// come from thermo-capture, a less trusted user: foreign.ReadJSON never follows
// a link, waits on a pipe, or reads a huge file into memory.
func Read(file string, v any) bool {
	return foreign.ReadJSON(file, v)
}

func write(file string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.WriteFile(file+".new", b, 0o640); err != nil {
		return err
	}
	return os.Rename(file+".new", file)
}
