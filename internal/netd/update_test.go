package netd

import (
	"strings"
	"testing"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/packages"
)

func TestSystemStatus(t *testing.T) {
	for _, c := range []struct{ latest, ready, failed, update string }{
		{"", "", "", ""},
		{"0.1.0", "", "", ""}, // the one that runs
		{"0.0.9", "", "", ""}, // never back
		{"0.2.0", "", "", "0.2.0"},
		{"0.2.0", "0.2.0", "", ""},
		{"0.3.0", "0.2.0", "", "0.3.0"},
		{"0.2.0", "", "0.2.0", ""}, // it did not start here
		{"0.3.0", "", "0.2.0", "0.3.0"},
	} {
		if s := systemStatus("0.1.0", c.latest, c.ready, c.failed); s.Update != c.update {
			t.Errorf("%+v: offers %q", c, s.Update)
		}
	}
}

// A development image outside our tests asks nobody, and says why.
func TestNoUpdates(t *testing.T) {
	old := noUpdates
	defer func() { noUpdates = old }()
	noUpdates = func() bool { return true }
	d := &Daemon{}
	for what, err := range map[string]error{"system": d.fetch(packages.System), "index": d.fetch("index"), "tailscale": d.FetchPackage("tailscale")} {
		if err == nil || !strings.Contains(err.Error(), "development image") {
			t.Errorf("%s: %v", what, err)
		}
	}
}

func TestDue(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		checked, asked time.Duration // ago
		want           bool
	}{
		{time.Hour, 5 * time.Hour, false},
		{26 * time.Hour, 26 * time.Hour, true},
		{26 * time.Hour, time.Minute, false},   // just tried
		{-48 * time.Hour, 5 * time.Hour, true}, // the clock was wrong
	} {
		if got := due(now, now.Add(-c.checked), now.Add(-c.asked)); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
	if !due(now, time.Time{}, time.Time{}) {
		t.Error("a new router should look")
	}
}

func TestSupport(t *testing.T) {
	for _, c := range []struct{ now, want string }{
		{"1970-01-02T00:00:00Z", ""}, // a wrong clock
		{"2027-07-01T23:59:00Z", ""},
		{"2027-07-02T00:00:00Z", "soon"},
		{"2027-07-31T23:59:59Z", "soon"},
		{"2027-08-01T00:00:00Z", "ended"},
	} {
		now, _ := time.Parse(time.RFC3339, c.now)
		if got := support("2027-07-31", now); got != c.want {
			t.Errorf("%s: %q, want %q", c.now, got, c.want)
		}
	}
	for _, bad := range []string{"", "soon", "31.07.2027"} {
		if got := support(bad, time.Now()); got != "" {
			t.Errorf("%q: %q", bad, got)
		}
	}
}

func TestConsoleSupport(t *testing.T) {
	s := consoleState{Version: "0.1.0", Config: consoleConfig(t), Status: &Status{Mode: "normal", System: &SystemStatus{SupportEnd: "2027-07-31"}}}
	if got := words(s); strings.Contains(got, "2027-07-31") {
		t.Error("too early:", got)
	}
	s.Status.System.Support = "soon"
	if got := words(s); !strings.Contains(got, "Support   this early version is supported until 2027-07-31, please update\n") {
		t.Error(got)
	}
	s.Status.System.Support = "ended"
	if got := words(s); !strings.Contains(got, "Warning   support for this early version ended on 2027-07-31, please update\n") {
		t.Error(got)
	}
}

func TestConsoleUpdate(t *testing.T) {
	s := consoleState{Version: "0.1.0", Config: consoleConfig(t), Status: &Status{Mode: "normal", System: &SystemStatus{Update: "0.2.0"}}}
	if got := words(s); !strings.Contains(got, "Update    version 0.2.0 is available: thermo update\n") {
		t.Error(got)
	}
	s.Status.System = &SystemStatus{Ready: "0.2.0"}
	if got := words(s); !strings.Contains(got, "Update    version 0.2.0 is installed and starts with: thermo restart\n") {
		t.Error(got)
	}
}
