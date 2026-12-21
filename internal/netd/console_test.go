package netd

import (
	"encoding/json"
	"net/netip"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

func consoleConfig(t *testing.T) *config.Config {
	t.Helper()
	var c config.Config
	err := json.Unmarshal([]byte(`{"version": 1, "hostname": "gate",
		"networks": [
			{"name": "lan", "vlan": 10, "address": "10.0.10.1/24", "management": true, "dhcp": {"start": "10.0.10.100", "end": "10.0.10.200"}},
			{"name": "iot", "vlan": 20, "address": "10.0.20.1/24", "dhcp": {"start": "10.0.20.100", "end": "10.0.20.200"}},
			{"name": "srv", "vlan": 30, "address": "10.0.30.1/24"}]}`), &c)
	if err != nil {
		t.Fatal(err)
	}
	return &c
}

var ansi = regexp.MustCompile("\x1b\\[[0-9;]*m")

// words is the screen without its colours.
func words(s consoleState) string { return ansi.ReplaceAllString(consoleText(s), "") }

func TestConsoleScreen(t *testing.T) {
	c := consoleConfig(t)
	s := consoleState{Version: "0.2.0", Slot: "A", Up: 75 * time.Hour, Config: c,
		Status: &Status{Mode: "normal",
			WANs: []WANStatus{{Name: "wan1", Port: "wan1", Address: "192.168.50.150/24", Up: true, Prefix6: "2001:db8:100::/56"},
				{Name: "wan2", Port: "wan2", Address: "", Up: false, Problem: `no answer to DHCP \ requests`}},
			VPNs:     []VPNStatus{{Name: "sweden", Address: "10.64.0.2", Up: true}},
			Networks: []NetworkStatus{{Name: "lan", IPv6: []string{"2001:db8:100::/64"}}}},
		Devices: map[string]int{"lan": 23, "iot": 1}}
	got := words(s)
	t.Log("\n" + got)
	for _, want := range []string{
		"thermopylae-os 0.2.0 (slot A), up 3 days\n",
		"Testing   early access: not for production, keep another router ready\n",
		"Internet  wan1   192.168.50.150/24    up    2001:db8:100::/56\n",
		"Internet  wan2   no address           down\n",
		"VPN       sweden 10.64.0.2            up\n",
		"Network   lan    10.0.10.1/24         DHCP 23 devices  2001:db8:100::/64\n",
		"Network   iot    10.0.20.1/24         DHCP 1 device\n",
		"Network   srv    10.0.30.1/24         no DHCP\n",
		"Web       https://10.0.10.1\n",
		`Warning   wan2 is down: no answer to DHCP \\ requests` + "\n", // agetty would read a lone backslash as an escape
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, not := range []string{"Pending", "safe mode", "did not start", "https://10.0.20.1"} {
		if strings.Contains(got, not) {
			t.Errorf("should not show %q", not)
		}
	}
}

func TestEarlyAccess(t *testing.T) {
	for v, want := range map[string]bool{"0.1.0": true, "0.10.2": true, "1.0.0": false, "10.0.1": false, "": false} {
		if got := words(consoleState{Version: v, Status: &Status{}}); strings.Contains(got, "early access") != want || early(v) != want {
			t.Errorf("%q: %s", v, got)
		}
	}
}

func TestConsoleColours(t *testing.T) {
	s := consoleState{Version: "0.2.0", Config: consoleConfig(t), Status: &Status{Mode: "normal",
		WANs: []WANStatus{{Name: "wan1", Port: "wan1", Address: "192.168.50.150/24", Up: true}, {Name: "wan2", Port: "wan2", Problem: "refused \x1b[2J\x1b[31m\nWeb https://evil"}}}}
	got := consoleText(s)
	t.Log("\n" + got)
	for _, want := range []string{"\x1b[1;32mup\x1b[0m", "\x1b[1;31mdown\x1b[0m", "\x1b[1;36mInternet\x1b[0m  ", "\x1b[1;34mNetwork\x1b[0m   "} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q", want)
		}
	}
	// A provider's answer can hold anything: it must not move, clear or colour the screen.
	if strings.Contains(got, "\x1b[2J") || strings.Contains(got, "\nWeb https://evil") {
		t.Errorf("control characters from data reached the screen: %q", got)
	}
	for _, l := range strings.Split(strings.TrimSpace(got), "\n") {
		if strings.Count(l, "\x1b[")%2 != 0 || !strings.Contains(l, "\x1b[0m") {
			t.Errorf("a colour is left on: %q", l)
		}
	}
}

func TestConsoleWarnings(t *testing.T) {
	at := time.Date(2026, 12, 18, 14, 2, 37, 0, time.Local)
	s := consoleState{Version: "0.2.0", Up: 30 * time.Minute, Config: consoleConfig(t),
		Status: &Status{Mode: "rescue", System: &SystemStatus{Failed: "0.3.0", Update: "0.4.0"}}, Pending: &at}
	got := words(s)
	t.Log("\n" + got)
	for _, want := range []string{
		"thermopylae-os 0.2.0, up less than an hour\n",
		"Pending   a change waits for confirmation, and is undone at 14:02:37\n",
		"Warning   safe mode",
		"Warning   version 0.3.0 did not start, so this one runs again\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q", want)
		}
	}
	s.Status.Mode = "recovery"
	if !strings.Contains(words(s), "Warning   the newest configuration did not start") {
		t.Error("recovery mode is not shown")
	}
}

func TestConsoleBeforeSetup(t *testing.T) {
	got := words(consoleState{Up: 3 * time.Hour, Status: &Status{Mode: "factory"}})
	want := "thermopylae-os (version unknown), up 3 hours\nSetup     not done yet: log in here and run thermo setup\n"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestLeaseCounts(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	file := "address,hwaddr,client_id,valid_lifetime,expire,subnet_id,fqdn_fwd,fqdn_rev,hostname,state,user_context,pool_id\n" +
		"10.0.10.100,02:00:00:00:00:01,,3600,1800001000,10,0,0,laptop,0,,0\n" +
		"10.0.10.101,02:00:00:00:00:02,,3600,1799999000,10,0,0,old,0,,0\n" + // expired
		"10.0.10.102,02:00:00:00:00:03,,3600,1800001000,10,0,0,phone,0,,0\n" +
		"10.0.10.102,02:00:00:00:00:03,,0,1800001000,10,0,0,phone,2,,0\n" + // released later
		"10.0.20.100,02:00:00:00:00:04,,3600,1800001000,20,0,0,sensor,0,,0\n" +
		"10.0.20.100,02:00:00:00:00:04,,3600,1800002000,20,0,0,sensor,0,,0\n" + // renewed: one device
		"10.0.20.1" // a line Kea is still writing
	got := map[string]int{}
	for a, live := range activeLeases(file, now) {
		if !live {
			continue
		}
		for _, n := range consoleConfig(t).Networks {
			if n.Address.Masked().Contains(a) {
				got[n.Name]++
			}
		}
	}
	if got["lan"] != 1 || got["iot"] != 1 || len(got) != 2 {
		t.Errorf("got %v, want lan 1 and iot 1", got)
	}
	if _, ok := activeLeases(file, now)[netip.MustParseAddr("10.0.10.101")]; !ok {
		t.Error("an expired lease should be known, as not live")
	}
}

func TestUptime(t *testing.T) {
	for d, want := range map[time.Duration]string{59 * time.Minute: "less than an hour", 90 * time.Minute: "1 hour",
		5 * time.Hour: "5 hours", 47 * time.Hour: "47 hours", 49 * time.Hour: "2 days"} {
		if got := uptime(d); got != want {
			t.Errorf("uptime(%v) = %q, want %q", d, got, want)
		}
	}
}
