package netd

// Files for devices, over TFTP: whether the server is on, and until when. That
// is not part of the configuration, because it ends by itself.
// SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
	"github.com/comfuzio/thermopylae-os/internal/tftp"
)

// tftpState is kept over a restart.
type tftpState struct {
	On    bool      `json:"on"`
	Until time.Time `json:"until,omitzero"` // zero: until it is turned off
}

func (s tftpState) serves(now time.Time) bool {
	return s.On && (s.Until.IsZero() || now.Before(s.Until))
}

// TFTPStatus is what the page about files shows of the server.
type TFTPStatus struct {
	Networks []string  `json:"networks"` // that the running configuration allows
	On       bool      `json:"on"`
	Until    time.Time `json:"until,omitzero"`
	// Running: it answers. On without it means that it could not start.
	Running bool `json:"running"`
}

// TFTPWish turns it on for some minutes, or with 0 until it is turned off.
type TFTPWish struct {
	On      bool `json:"on"`
	Minutes int  `json:"minutes"`
}

func (d *Daemon) tftpFile() string { return filepath.Join(d.Store.Dir, "tftp.json") }

func (d *Daemon) tftpState() (s tftpState) {
	if b, err := os.ReadFile(d.tftpFile()); err == nil {
		json.Unmarshal(b, &s)
	}
	return s
}

func (d *Daemon) TFTP() *TFTPStatus {
	d.mu.Lock()
	c, s := d.cfg, d.tftpState()
	d.mu.Unlock()
	out := &TFTPStatus{Networks: []string{}}
	if c == nil || c.TFTP == nil {
		return out
	}
	out.Networks = c.TFTP.Networks
	if out.On = s.serves(time.Now()); out.On {
		out.Until = s.Until
	}
	out.Running = unitRuns(tftp.Unit)
	return out
}

func (d *Daemon) SetTFTP(w TFTPWish) error {
	if w.Minutes < 0 || w.Minutes > 7*24*60 {
		return &rpc.Error{Text: "minutes must be 1 to 10080, or 0 to leave it on", Code: 422}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cfg == nil || d.cfg.TFTP == nil {
		return &rpc.Error{Text: "no network may fetch files yet: choose one first, and apply the change", Code: 409}
	}
	s := tftpState{On: w.On}
	if w.On && w.Minutes > 0 {
		s.Until = time.Now().Add(time.Duration(w.Minutes) * time.Minute).UTC().Truncate(time.Second)
	}
	b, _ := json.Marshal(s)
	if err := keep(d.tftpFile(), b); err != nil {
		return err
	}
	if err := tftpService(d.cfg, s, time.Now()); err != nil {
		return err
	}
	switch {
	case !w.On:
		d.news.add("info", "Files for devices: turned off")
	case w.Minutes == 0:
		d.news.add("info", "Files for devices: turned on, until somebody turns it off")
	default:
		d.news.add("info", "Files for devices: turned on for %s", time.Duration(w.Minutes)*time.Minute)
	}
	return nil
}

// tftpService runs the server while it is on. When its time is over it ends by
// itself, after the file it is sending.
func tftpService(c *config.Config, s tftpState, now time.Time) error {
	if c.TFTP == nil || !s.On {
		os.Remove(tftp.WishFile)
		return service("stop", tftp.Unit)
	}
	if !s.serves(now) {
		return nil
	}
	b, _ := json.Marshal(tftpWish(c, s))
	changed, err := writeFile(tftp.WishFile, b)
	if err != nil {
		return err
	}
	return service(map[bool]string{true: "restart", false: "start"}[changed], tftp.Unit)
}

func tftpWish(c *config.Config, s tftpState) tftp.Wish {
	w := tftp.Wish{Until: s.Until}
	for i := range c.Networks {
		if slices.Contains(c.TFTP.Networks, c.Networks[i].Name) {
			w.Addresses = append(w.Addresses, c.Networks[i].Address.Addr())
		}
	}
	return w
}
