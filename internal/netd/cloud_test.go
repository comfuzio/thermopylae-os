package netd

import (
	"strings"
	"testing"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/packages"
	"github.com/comfuzio/thermopylae-os/internal/store"
)

func TestCloudOrder(t *testing.T) {
	now := time.Now()
	on := cloudFile{Updates: true}
	busy := packages.Progress{Busy: true}
	for _, c := range []struct {
		name string
		f    cloudFile
		u    UpdateStatus
		o    CloudOrder
		want int
		why  string
	}{
		{"first it asks", on, UpdateStatus{}, CloudOrder{}, cloudCheck, ""},
		{"and waits", on, UpdateStatus{Check: busy}, CloudOrder{checked: true}, cloudWait, ""},
		{"then installs", on, UpdateStatus{SystemStatus: SystemStatus{Update: "0.2.0"}}, CloudOrder{checked: true}, cloudInstall, ""},
		{"without asking if it knows", on, UpdateStatus{SystemStatus: SystemStatus{Update: "0.2.0"}}, CloudOrder{}, cloudInstall, ""},
		{"and waits again", on, UpdateStatus{SystemStatus: SystemStatus{Update: "0.2.0"}, Install: busy}, CloudOrder{install: true}, cloudWait, ""},
		{"then restarts", on, UpdateStatus{SystemStatus: SystemStatus{Ready: "0.2.0"}}, CloudOrder{install: true}, cloudRestart, ""},
		{"also if the owner installed it", on, UpdateStatus{SystemStatus: SystemStatus{Ready: "0.2.0"}}, CloudOrder{}, cloudRestart, ""},
		{"another version", on, UpdateStatus{SystemStatus: SystemStatus{Update: "0.3.0"}}, CloudOrder{checked: true}, cloudRefuse, "does not offer version 0.2.0"},
		{"no update server", on, UpdateStatus{Check: packages.Progress{Error: "no route"}}, CloudOrder{checked: true}, cloudRefuse, "no route"},
		{"a bad download", on, UpdateStatus{SystemStatus: SystemStatus{Update: "0.2.0"}, Install: packages.Progress{Error: "bad signature"}}, CloudOrder{install: true}, cloudRefuse, "bad signature"},
		{"turned off meanwhile", cloudFile{}, UpdateStatus{SystemStatus: SystemStatus{Ready: "0.2.0"}}, CloudOrder{}, cloudRefuse, "does not allow"},
		{"a restart an hour ago", cloudFile{true, now.Add(-time.Hour)}, UpdateStatus{SystemStatus: SystemStatus{Ready: "0.2.0"}}, CloudOrder{}, cloudRefuse, "once a day"},
		{"one two days ago", cloudFile{true, now.Add(-48 * time.Hour)}, UpdateStatus{SystemStatus: SystemStatus{Ready: "0.2.0"}}, CloudOrder{}, cloudRestart, ""},
		{"a version that failed", on, UpdateStatus{SystemStatus: SystemStatus{Failed: "0.2.0", Update: "0.2.0"}}, CloudOrder{}, cloudRefuse, "did not start"},
		{"too slow", on, UpdateStatus{Install: busy}, CloudOrder{started: now.Add(-3 * time.Hour)}, cloudRefuse, "too long"},
	} {
		c.u.Supported, c.u.Version, c.o.Version = true, "0.1.0", "0.2.0"
		if c.o.started.IsZero() {
			c.o.started = now
		}
		if got, why := c.o.next(c.f, &c.u, now); got != c.want || !strings.Contains(why, c.why) || (why == "") != (c.want != cloudRefuse) {
			t.Errorf("%s: %d %q, want %d %q", c.name, got, why, c.want, c.why)
		}
	}
	for _, v := range []string{"0.1.0", "0.0.9"} {
		if why := cloudRefusal(on, &UpdateStatus{Supported: true, SystemStatus: SystemStatus{Version: "0.1.0"}}, v, now); !strings.Contains(why, "already runs") {
			t.Errorf("%s: %q", v, why)
		}
	}
}

func TestCloudSwitch(t *testing.T) {
	d := New(store.Store{Dir: t.TempDir()})
	if d.Cloud().Updates {
		t.Error("the switch must be off until the owner turns it on")
	}
	restarted := time.Now().UTC().Truncate(time.Second)
	d.writeCloud(cloudFile{Restarted: restarted})
	if err := d.CloudUpdates(true); err != nil {
		t.Fatal(err)
	}
	if f := d.readCloud(); !f.Updates || !f.Restarted.Equal(restarted) {
		t.Errorf("%+v", f)
	}
	for _, bad := range [][2]string{{"", "0.2.0"}, {"a b", "0.2.0"}, {"a", ""}, {"a", "0.2.0/../x"}, {"a", "-0.2"}} {
		if _, err := d.CloudUpdate(bad[0], bad[1]); err == nil {
			t.Error(bad)
		}
	}
}
