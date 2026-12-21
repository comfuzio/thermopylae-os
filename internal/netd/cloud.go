package netd

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/packages"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

// What a router that is linked to the cloud tells it, and the one thing the
// cloud may ask for: to install a version. The limits are kept here, and not in
// thermo-cloud, which is the part that talks to the outside.

// CloudReport is everything the cloud is told.
type CloudReport struct {
	Name    string     `json:"name"`
	Version string     `json:"version"`
	Arch    string     `json:"arch"`
	Ready   string     `json:"ready,omitempty"`
	Failed  string     `json:"failed,omitempty"`
	Uptime  int64      `json:"uptime"` // seconds
	WANs    []CloudWAN `json:"wans"`
	Lines   []Line     `json:"lines"`   // each VLAN of each provider: no addresses, no logins
	Allowed bool       `json:"allowed"` // whether the cloud may start updates
}

type CloudWAN struct {
	Name string `json:"name"`
	Up   bool   `json:"up"`
}

// CloudSettings is for the web interface and the console.
type CloudSettings struct {
	Supported bool         `json:"supported"`
	Updates   bool         `json:"updates"` // the owner lets the cloud start updates
	Report    *CloudReport `json:"report"`
}

// CloudOrder is how far an update is that the cloud asked for.
type CloudOrder struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	State   string `json:"state"`           // working or refused
	Error   string `json:"error,omitempty"` // why it was refused
	started time.Time
	checked bool // we asked the update server
	install bool // we started the installation
	restart bool // and the restart
}

// What has to survive a restart. It is not part of the configuration, so that
// undoing a change does not touch it.
type cloudFile struct {
	Updates   bool      `json:"updates"`
	Restarted time.Time `json:"restarted"` // the last time for the cloud
}

// CloudURL is a file, so that editions without the cloud just lack it.
const CloudURL = "/usr/share/thermopylae/cloud-url"

func (d *Daemon) cloudPath() string { return filepath.Join(d.Store.Dir, "cloud.json") }

func (d *Daemon) readCloud() (f cloudFile) {
	if b, err := os.ReadFile(d.cloudPath()); err == nil && json.Unmarshal(b, &f) != nil {
		return cloudFile{}
	}
	return f
}

func (d *Daemon) writeCloud(f cloudFile) error {
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	tmp := d.cloudPath() + ".new"
	w, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	if err = errors.Join(err, w.Sync(), w.Close()); err != nil {
		return err
	}
	return os.Rename(tmp, d.cloudPath())
}

func (d *Daemon) Cloud() *CloudSettings {
	_, err := os.Stat(CloudURL)
	return &CloudSettings{Supported: err == nil && packages.Supported(), Updates: d.readCloud().Updates, Report: d.CloudReport()}
}

// CloudUpdates is the owner's switch.
func (d *Daemon) CloudUpdates(on bool) error {
	d.cloudMu.Lock()
	defer d.cloudMu.Unlock()
	f := d.readCloud()
	f.Updates = on
	return d.writeCloud(f)
}

func (d *Daemon) CloudReport() *CloudReport {
	u := d.Update()
	r := &CloudReport{Name: "router", Version: u.Version, Arch: runtime.GOARCH, Ready: u.Ready, Failed: u.Failed,
		Uptime: int64(readUptime().Seconds()), WANs: []CloudWAN{}, Allowed: d.readCloud().Updates}
	ls, err := links()
	if err != nil {
		log.Print(err)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	r.Lines = d.lines(ls)
	if d.cfg != nil {
		r.Name = d.cfg.Hostname
		for _, w := range d.cfg.WANs {
			r.WANs = append(r.WANs, CloudWAN{w.ID(), d.live[w.ID()]})
		}
	}
	return r
}

var (
	cloudVersion = regexp.MustCompile(`^[0-9]{1,6}(\.[0-9]{1,6}){0,4}$`)
	cloudID      = regexp.MustCompile(`^[0-9a-zA-Z-]{1,64}$`)
)

// CloudUpdate starts an update for the cloud, or tells how far it is. It goes on
// in Updates, step by step.
func (d *Daemon) CloudUpdate(id, version string) (*CloudOrder, error) {
	if !cloudID.MatchString(id) || !cloudVersion.MatchString(version) {
		return nil, &rpc.Error{Text: "the order of the cloud is not valid", Code: 422}
	}
	d.cloudMu.Lock()
	defer d.cloudMu.Unlock()
	if o := d.order; o == nil || o.ID != id {
		if o != nil && o.State == "working" {
			return &CloudOrder{ID: id, Version: version, State: "refused", Error: "another update is under way"}, nil
		}
		d.order = &CloudOrder{ID: id, Version: version, State: "working", started: time.Now()}
		if why := cloudRefusal(d.readCloud(), d.Update(), version, time.Now()); why != "" {
			d.order.refuse(why)
		} else {
			d.news.add("info", "The cloud asked for version %s of thermopylae-os", version)
		}
	}
	o := *d.order
	return &o, nil
}

func (o *CloudOrder) refuse(why string) {
	o.State, o.Error = "refused", why
	log.Printf("update to %s for the cloud: %s", o.Version, why)
}

func cloudRefusal(f cloudFile, u *UpdateStatus, version string, now time.Time) string {
	age := now.Sub(f.Restarted)
	switch {
	case !u.Supported:
		return "this edition is not updated from here"
	case !f.Updates:
		return "the owner does not allow updates from the cloud"
	case packages.Compare(version, u.Version) <= 0:
		return "the router already runs version " + u.Version
	case version == u.Failed:
		return "this version did not start before"
	// A cloud in the wrong hands could otherwise restart us all day.
	case age >= 0 && age < 24*time.Hour:
		return "the cloud may restart the router once a day, and did so already"
	}
	return ""
}

// What to do next for the cloud's update.
const (
	cloudWait = iota
	cloudCheck
	cloudInstall
	cloudRestart
	cloudRefuse
)

// next decides, without doing anything.
func (o *CloudOrder) next(f cloudFile, u *UpdateStatus, now time.Time) (int, string) {
	if why := cloudRefusal(f, u, o.Version, now); why != "" {
		return cloudRefuse, why
	}
	switch {
	case now.Sub(o.started) > 2*time.Hour:
		return cloudRefuse, "it took too long"
	case u.Check.Busy || u.Install.Busy:
		return cloudWait, ""
	case u.Ready == o.Version:
		return cloudRestart, ""
	case o.install:
		return cloudRefuse, "the installation failed: " + u.Install.Error
	case u.Update == o.Version:
		return cloudInstall, ""
	case !o.checked:
		return cloudCheck, ""
	case u.Check.Error != "":
		return cloudRefuse, "no news from the update server: " + u.Check.Error
	}
	return cloudRefuse, "the update server does not offer version " + o.Version
}

// cloudStep takes the next step of the cloud's update, if there is one.
func (d *Daemon) cloudStep(u *UpdateStatus) {
	d.cloudMu.Lock()
	defer d.cloudMu.Unlock()
	o := d.order
	if o == nil || o.State != "working" || o.restart {
		return
	}
	f := d.readCloud()
	what, why := o.next(f, u, time.Now())
	var err error
	switch what {
	case cloudRefuse:
		o.refuse(why)
	case cloudCheck:
		o.checked = true
		err = d.CheckUpdate()
	case cloudInstall:
		o.install = true
		err = d.InstallUpdate()
	case cloudRestart:
		if p, e := d.Store.Pending(); e != nil || p != nil {
			return // someone is changing the settings right now: wait for that
		}
		// Written first: if that fails, there is no limit, and so no restart.
		f.Restarted = time.Now().UTC()
		if err = d.writeCloud(f); err == nil {
			log.Printf("restarting into version %s, for the cloud", o.Version)
			o.restart = true
			err = d.RestartRouter()
		}
	}
	if err != nil {
		o.refuse(fmt.Sprint(err))
	}
}
