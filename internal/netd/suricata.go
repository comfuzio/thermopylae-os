package netd

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/netip"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/compile"
	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/suricata"
)

// Suricata looks into the traffic and keeps its alerts itself. This file tells
// it the settings, restarts it when it has new rules, and turns new alerts
// into events of the router.

// SuricataStatus is what Suricata does at the moment.
type SuricataStatus struct {
	State   string            `json:"state"` // rules (waiting for them), starting, on
	Mode    string            `json:"mode"`
	Problem string            `json:"problem,omitempty"`
	Rules   *suricata.RuleSet `json:"rules,omitempty"`  // in use
	Checked time.Time         `json:"checked"`          // last look for new rules
	Update  string            `json:"update,omitempty"` // why the last update failed
	Packets int64             `json:"packets"`
	Missed  int64             `json:"missed"`
	Blocked int64             `json:"blocked"`
	Alerts  []suricata.Alert  `json:"alerts"`
}

// suricataSettings tells Suricata what it must know, before it starts. If it
// runs already, it has to be restarted to read them.
func (d *Daemon) suricataSettings(c *config.Config) (restart bool) {
	if c.Package("suricata") == "" {
		return false
	}
	s := suricata.Settings{Mode: c.SuricataMode(), Devices: []string{}, Home: []netip.Prefix{}, Ignore: []int{}}
	for _, n := range c.Networks {
		s.Devices = append(s.Devices, n.Dev())
		if n.Address.IsValid() {
			s.Home = append(s.Home, n.Address.Masked())
		}
	}
	if c.Suricata != nil && c.Suricata.Ignore != nil {
		s.Ignore = c.Suricata.Ignore
	}
	b, _ := json.Marshal(s)
	changed, err := writeFile(suricata.SettingsFile, b)
	if err != nil {
		log.Print(err)
	}
	return changed
}

// ips sets up or removes the queue to Suricata. Never a reason to undo a
// configuration: without Suricata, the queue lets everything through.
func (d *Daemon) ips(c *config.Config) {
	if err := nft(compile.IPS(c)); err != nil {
		log.Printf("suricata: %v", err)
	}
}

// SuricataRules looks for new rules now.
func (d *Daemon) SuricataRules() error {
	d.mu.Lock()
	on := d.cfg != nil && d.cfg.Package("suricata") != "" && d.missing["suricata"] == ""
	d.mu.Unlock()
	if !on {
		return errors.New("Suricata is not installed")
	}
	return service("start", suricata.RulesUnit)
}

// suricata follows Suricata and its rules.
func (d *Daemon) suricata(ctx context.Context) {
	restarted := ""   // the set of rules we restarted Suricata for
	seen := int64(-1) // the newest alert told as an event; -1: none read yet
	failed := ""      // the last problem with an update, told once
	told, since := 0, time.Now()
	asked := time.Time{} // when we last fetched rules because there were none
	for {
		st, up := suricata.Load()
		s := &SuricataStatus{State: "starting", Alerts: []suricata.Alert{}, Checked: up.Checked, Update: up.Problem}
		d.mu.Lock()
		s.Mode = d.cfg.SuricataMode()
		d.mu.Unlock()
		if st != nil {
			s.State, s.Problem, s.Rules, s.Packets, s.Missed, s.Blocked = suricataState(st, s.Mode), st.Problem, st.Rules, st.Packets, st.Missed, st.Blocked
			if st.Alerts != nil {
				s.Alerts = st.Alerts
			}
			// New rules: Suricata loads them anew. Once for each set, so that a
			// set it cannot run with does not keep it restarting.
			if cur := up.Current; cur != nil && (st.Rules == nil || *st.Rules != *cur) && restarted != cur.Date.String() {
				restarted = cur.Date.String()
				log.Printf("suricata: new rules, %s", cur.Version)
				if err := service("restart", suricata.Unit); err != nil {
					log.Print(err)
				}
			}
			// Without rules yet: fetch them now, not at the next daily turn.
			if st.State == "rules" && time.Since(up.Checked) > 10*time.Minute && time.Since(asked) > 10*time.Minute {
				asked = time.Now()
				if err := service("start", suricata.RulesUnit); err != nil {
					log.Print(err)
				}
			}
			if seen < 0 {
				seen = st.Last // what came before netd started was told already
			}
			if time.Since(since) > time.Minute {
				told, since = 0, time.Now()
			}
			seen = d.news.alerts(st.Alerts, seen, &told)
		}
		if up.Problem != "" && up.Problem != failed {
			d.news.add("warning", "Suricata keeps its rules from %s: %s", ruleDate(up.Current), up.Problem)
		}
		failed = up.Problem
		d.mu.Lock()
		if ctx.Err() != nil {
			d.mu.Unlock()
			return
		}
		d.ids = s
		d.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

// suricataState is what Suricata does in the mode that is configured. What the
// one before the restart reported does not count: it may have watched only, and
// until the new one runs, nothing is blocked.
func suricataState(st *suricata.Status, mode string) string {
	if st.State == "on" && st.Mode != mode {
		return "starting"
	}
	return st.State
}

func ruleDate(s *suricata.RuleSet) string {
	if s == nil {
		return "nowhere: it has none yet"
	}
	return s.Date.Format("2006-01-02")
}

// alerts adds the alerts newer than seen as events: high ones and those it
// stopped as warnings, medium ones as information, at most 10 a minute. The
// Security page has them all. It returns the newest it saw.
func (n *news) alerts(list []suricata.Alert, seen int64, told *int) int64 {
	for i := len(list) - 1; i >= 0; i-- {
		a := list[i]
		if a.ID <= seen {
			continue
		}
		seen = a.ID
		level := "info"
		switch {
		case a.Blocked || a.Severity == 1:
			level = "warning"
		case a.Severity > 2:
			continue
		}
		if *told++; *told <= 10 {
			n.add(level, "%s", a.Describe())
		}
	}
	return seen
}
