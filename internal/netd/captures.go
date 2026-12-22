package netd

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/capture"
	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

// Recording network traffic, to find out what is wrong. A service of its own
// does that; here is only where to listen, and when it starts and stops.

// Captures is what is being recorded, and what was.
type Captures struct {
	Running *capture.Capture  `json:"running"` // or null
	Files   []capture.Capture `json:"files"`   // newest first
}

// captureDev finds the interface of a network, WAN, VPN or port. label is how
// people call it, and tagged tells that packets with VLAN tags pass there.
func captureDev(c *config.Config, on string) (dev, label string, tagged bool, err error) {
	kind, name, _ := strings.Cut(on, ":")
	switch kind {
	case "network":
		if n := c.Network(name); n != nil {
			return n.Dev(), "network " + name, false, nil
		}
	case "wan":
		for i := range c.WANs {
			if c.WANs[i].ID() == name {
				return c.WANs[i].Dev(), "internet connection " + name, false, nil
			}
		}
	case "vpn":
		for _, v := range c.VPNs {
			if v.Name == name {
				return v.Name, "VPN " + name, false, nil
			}
		}
	case "port":
		for _, p := range c.Ports {
			if p.Name == name {
				return p.Name, "port " + name, true, nil
			}
		}
	}
	return "", "", false, &rpc.Error{Text: fmt.Sprintf("%q is not a network, internet connection, VPN or port of this router", on), Code: 422}
}

// Capture starts a recording.
func (d *Daemon) Capture(w capture.Wish) error {
	d.capturing.Lock()
	defer d.capturing.Unlock()
	d.mu.Lock()
	c := d.cfg
	d.mu.Unlock()
	if c == nil {
		return &rpc.Error{Text: "the router has no configuration yet", Code: 409}
	}
	dev, label, tagged, err := captureDev(c, w.On)
	if err != nil {
		return err
	}
	q, err := w.Request(dev, tagged, time.Now())
	if err != nil {
		return &rpc.Error{Text: err.Error(), Code: 422}
	}
	if unitRuns(capture.Unit) {
		return &rpc.Error{Text: "a recording is running already, please stop it first", Code: 409}
	}
	b, _ := json.Marshal(q)
	if _, err := writeFile(capture.RequestFile, b); err != nil {
		return err
	}
	if err := service("start", capture.Unit); err != nil {
		return err
	}
	// Whoever looks into the traffic of others leaves a trace.
	what := "the start of each packet"
	if q.Full {
		what = "whole packets"
	}
	d.news.add("info", "A recording of the traffic on %s was started: %s", label, what)
	return nil
}

func unitRuns(unit string) bool {
	out, _ := run("", "systemctl", "show", "-P", "ActiveState", unit)
	s := strings.TrimSpace(string(out))
	return s == "active" || s == "activating" || s == "deactivating"
}

// Captures lists the recordings, and deletes old ones.
func (d *Daemon) Captures() *Captures {
	out := &Captures{}
	if unitRuns(capture.Unit) {
		out.Running = running(capture.RequestFile, filepath.Join(capture.RunDir, "status.json"))
	}
	out.Files = capture.List(capture.StateDir, time.Now())
	if r := out.Running; r != nil && len(out.Files) > 0 && out.Files[0].ID == r.ID {
		out.Running = nil // it just ended
	}
	return out
}

func running(request, status string) *capture.Capture {
	var q capture.Request
	if !capture.Read(request, &q) {
		return nil
	}
	var c capture.Capture
	if !capture.Read(status, &c) || c.ID != q.ID {
		return &capture.Capture{Request: q, State: "starting"}
	}
	return &c
}

func (d *Daemon) StopCapture() error { return service("stop", capture.Unit) }

func (d *Daemon) DeleteCapture(id string) error {
	if r := d.Captures().Running; r != nil && r.ID == id {
		return &rpc.Error{Text: "this recording is still running, please stop it first", Code: 409}
	}
	if err := capture.Delete(capture.StateDir, id); err != nil {
		return &rpc.Error{Text: err.Error(), Code: 422}
	}
	return nil
}

// TidyCaptures deletes old recordings, also when nobody looks at the page.
func TidyCaptures() {
	for range time.Tick(time.Hour) {
		capture.List(capture.StateDir, time.Now())
	}
}
