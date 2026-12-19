package netd

import (
	"strings"
	"testing"
	"time"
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
