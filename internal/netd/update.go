package netd

import (
	"log"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/keys"
	"github.com/comfuzio/thermopylae-os/internal/packages"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

// SystemStatus is the part of an update that every page and the console show.
type SystemStatus struct {
	Version string `json:"version"`          // that runs
	Update  string `json:"update,omitempty"` // that could be installed
	Ready   string `json:"ready,omitempty"`  // that is installed, and starts at the next restart
	Failed  string `json:"failed,omitempty"` // that did not start three times, so this one runs again
	Early   bool   `json:"early,omitempty"`  // early access: for testing, not to depend on
	// The last day this version is supported, as 2027-07-31, or empty. Nothing
	// stops working after it; it is only said.
	SupportEnd string `json:"support_end,omitempty"`
	Support    string `json:"support,omitempty"` // "soon" in the last 30 days, then "ended"
	// What the owner should know about the signing keys, such as that they
	// expired or were revoked. See internal/keys.
	Keys []string `json:"keys,omitempty"`
}

// early tells whether a version is early access: all before 1.0 are.
func early(version string) bool { return strings.HasPrefix(version, "0.") }

// support tells how near the end of a version's support is.
func support(end string, now time.Time) string {
	last, err := time.Parse(time.DateOnly, end)
	switch left := last.AddDate(0, 0, 1).Sub(now); {
	case err != nil:
		return ""
	case left <= 0:
		return "ended"
	case left <= 30*24*time.Hour:
		return "soon"
	}
	return ""
}

// UpdateStatus is everything about it.
type UpdateStatus struct {
	Supported bool `json:"supported"`
	// A development image outside our tests, which gets no updates.
	Development bool `json:"development,omitempty"`
	SystemStatus
	Latest string `json:"latest"` // on the update server, when last asked
	// What is new in it, and in the versions between it and the one that runs.
	News []packages.Release `json:"news"`
	// What was new in the version that runs, and in those before it.
	History []packages.Release `json:"history"`
	Checked *time.Time         `json:"checked"` // when last asked
	Check   packages.Progress  `json:"check"`
	Install packages.Progress  `json:"install"` // done is in percent
}

func systemStatus(running, latest, ready, failed string) SystemStatus {
	s := SystemStatus{Version: running, Ready: ready, Failed: failed, Early: early(running)}
	newer := func(than string) bool { return than == "" || packages.Compare(latest, than) > 0 }
	if latest != "" && newer(running) && newer(ready) && newer(failed) {
		s.Update = latest
	}
	return s
}

func (d *Daemon) Update() *UpdateStatus {
	running := osVersion()
	u := &UpdateStatus{Supported: packages.Supported(), SystemStatus: SystemStatus{Version: running, Early: early(running)},
		News: []packages.Release{}, History: packages.History()}
	if !u.Supported {
		return u
	}
	u.Development = noUpdates()
	a, checked := packages.LastAvailable()
	ready, failed := packages.SystemSlots(running)
	u.SystemStatus = systemStatus(running, a.Version, ready, failed)
	u.SupportEnd = osRelease("SUPPORT_END")
	u.Support = support(u.SupportEnd, time.Now())
	u.Keys = keys.Warnings()
	u.Latest, u.News = a.Version, packages.NewerThan(packages.Changelog(a.Notes, a.Version), running)
	if !checked.IsZero() {
		checked = checked.UTC().Truncate(time.Second)
		u.Checked = &checked
	}
	u.Check, u.Install = packages.Current(packages.System), packages.Current(packages.SystemInstall)
	return u
}

// noUpdates tells whether nobody can answer this router: a development image asks
// the computer that runs the tests, and only our VM tests have one. Tests replace it.
var noUpdates = func() bool { return packages.Development() && !testVM() }

// testVM tells whether this is a virtual machine of our tests: tests/vm/vm.py
// writes this into its firmware, as the family of computers it belongs to. No
// other machine has it, real or virtual, unless somebody gives it this name.
func testVM() bool { return line("/sys/class/dmi/id/product_family") == "thermopylae-os VM test" }

// CheckUpdate asks the update server for a new version, in the background.
func (d *Daemon) CheckUpdate() error { return d.fetch(packages.System) }

// InstallUpdate puts the version last seen into the other slot, in the
// background. What runs does not change until the next restart.
func (d *Daemon) InstallUpdate() error {
	u := d.Update()
	if u.Install.Busy {
		return nil
	}
	if u.Update == "" {
		return &rpc.Error{Text: "there is no new version to install", Code: 409}
	}
	packages.Report(packages.SystemInstall, packages.Progress{Busy: true})
	if err := service("start", "thermo-system-install.service"); err != nil {
		packages.Report(packages.SystemInstall, packages.Progress{Error: "the installation could not start"})
		return err
	}
	return nil
}

// RestartRouter restarts the whole router, into a new version if one is ready.
func (d *Daemon) RestartRouter() error {
	if p, err := d.Store.Pending(); err != nil || p != nil {
		return &rpc.Error{Text: "a change is still waiting for confirmation, and a restart would undo it. Please confirm or undo it first", Code: 409}
	}
	if packages.Supported() && packages.Current(packages.SystemInstall).Busy {
		return &rpc.Error{Text: "a new version is being installed, please wait until that is done", Code: 409}
	}
	_, err := run("", "systemctl", "--no-block", "--job-mode=replace-irreversibly", "start", "reboot.target")
	return err
}

// Spread over an hour, so that routers do not all ask at the same time.
var checkAfter = 24*time.Hour + rand.N(time.Hour)

// due tells whether to look for an update now. After a failure, hourly.
func due(now, checked, asked time.Time) bool {
	recent := func(t time.Time, limit time.Duration) bool {
		age := now.Sub(t)
		return age >= 0 && age < limit // or the clock was wrong
	}
	return !recent(checked, checkAfter) && !recent(asked, time.Hour)
}

// Updates keeps the notice current, and looks for an update once a day. Called
// every few seconds.
func (d *Daemon) Updates() {
	if !packages.Supported() {
		return
	}
	u := d.Update()
	d.cloudStep(u)
	d.mu.Lock()
	old := d.system
	d.system = &u.SystemStatus
	online := false
	for _, up := range d.live {
		online = online || up
	}
	ask := d.cfg != nil && !u.Development && d.state.Mode == "normal" && d.cfg.Updates.Check != "never" && online && !u.Check.Busy &&
		readUptime() > time.Minute && due(time.Now(), lastCheck(u), d.asked)
	if ask {
		d.asked = time.Now()
	}
	d.mu.Unlock()
	if old == nil {
		old = &SystemStatus{}
	}
	if u.Update != "" && u.Update != old.Update {
		d.news.add("info", "Version %s of thermopylae-os is available", u.Update)
	}
	if u.Ready != "" && u.Ready != old.Ready {
		d.news.add("info", "Version %s of thermopylae-os is installed and starts at the next restart", u.Ready)
	}
	if u.Failed != "" && u.Failed != old.Failed {
		d.news.add("error", "Version %s of thermopylae-os did not start, so version %s runs again", u.Failed, u.Version)
	}
	if u.Support != old.Support {
		switch u.Support {
		case "soon":
			d.news.add("warning", "This early version is supported until %s. Please update", u.SupportEnd)
		case "ended":
			d.news.add("error", "Support for this early version ended on %s. Please update", u.SupportEnd)
		}
	}
	for _, w := range u.Keys {
		if !slices.Contains(old.Keys, w) {
			d.news.add("warning", "%s", w)
		}
	}
	if ask {
		if err := d.CheckUpdate(); err != nil {
			log.Printf("looking for an update: %v", err)
		}
	}
}

func lastCheck(u *UpdateStatus) time.Time {
	if u.Checked == nil {
		return time.Time{}
	}
	return *u.Checked
}
