package netd

import (
	"encoding/json"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/store"
)

func fibre() *config.Config {
	return &config.Config{WANs: []config.WAN{
		{Port: "wan1", Path: 1, VLAN: 835, Addressing: "pppoe", Username: "me", Password: "secret"},
		{Port: "wan1", Name: "voice", Path: 2, VLAN: 837, Addressing: "dhcp", DHCP: &config.WANDHCP{ClientID: "my-client", Routes: true}},
	}, Through: []config.Through{{Name: "tv", Port: "wan1", VLAN: 836}}}
}

// A change of one VLAN must not reach the others, and the plan tells.
func TestOnlyOneVLANChanges(t *testing.T) {
	port := config.Port{Name: "wan1", Role: "wan"}
	old := plan(fibre(), port)
	if strings.Contains(old, "my-client") || strings.Contains(old, "secret") {
		t.Error("a plan is readable by everyone: " + old)
	}
	for name, x := range map[string]struct {
		change      func(*config.Config)
		ok          bool
		gone, added int
	}{
		"voice":        {func(c *config.Config) { c.WANs[1].PBit = 5 }, true, 1, 1},
		"voice's name": {func(c *config.Config) { c.WANs[1].Name = "phone" }, true, 1, 1},
		"voice's ID":   {func(c *config.Config) { c.WANs[1].DHCP = nil }, true, 1, 1},
		"no TV":        {func(c *config.Config) { c.Through = nil }, true, 1, 0},
		"internet":     {func(c *config.Config) { c.WANs[0].Password = "x" }, true, 1, 1},
		"no tag":       {func(c *config.Config) { c.WANs[1].VLAN = 0 }, false, 0, 0},
		"no PPPoE":     {func(c *config.Config) { c.WANs[0].Addressing = "dhcp" }, false, 0, 0},
	} {
		c := fibre()
		x.change(c)
		gone, added, ok := onlyVLANs(old, plan(c, port))
		if ok != x.ok || len(gone) != x.gone || len(added) != x.added {
			t.Errorf("%s: %q %q %v", name, gone, added, ok)
		}
		for _, part := range slices.Concat(gone, added) {
			if name != "internet" && slices.Contains(wansOf(part), "wan1") {
				t.Errorf("%s: the internet is touched", name)
			}
		}
	}
	if _, _, ok := onlyVLANs("half-built "+old, old); ok {
		t.Error("after a crash, the whole port is built again")
	}
}

func TestLearnedRoutes(t *testing.T) {
	for _, x := range []struct{ gw, o121, o249, wantGW, want string }{
		{"10.99.0.1", "", "", "10.99.0.1", ""},
		{"10.99.0.1", "10.98.0.0/16 10.99.0.2", "1.0.0.0/8 1.1.1.1", "10.99.0.1", "10.98.0.0/16 10.99.0.2"},
		{"10.99.0.1", "0.0.0.0/0 10.99.0.9 10.98.0.0/16 10.99.0.2", "", "10.99.0.9", "10.98.0.0/16 10.99.0.2"},
		{"", "", "10.98.0.0/16 10.99.0.2", "10.99.0.2", "10.98.0.0/16 10.99.0.2"},
	} {
		if gw, routes := ClasslessRoutes(x.gw, x.o121, x.o249); gw != x.wantGW || routes != x.want {
			t.Errorf("%+v: %q %q", x, gw, routes)
		}
	}
	c := fibre()
	c.Networks = []config.Network{{Name: "lan", VLAN: 10, Address: netip.MustParsePrefix("10.0.10.1/24")}}
	l := Lease{Routes: "0.0.0.0/1 10.99.0.1 10.0.10.0/24 10.99.0.1 rubbish 10.99.0.1 10.98.0.0/16 10.99.0.2"}
	if r := serviceRoutesOf(c, &c.WANs[1], l); len(r) != 1 || r[0].to.String() != "10.98.0.0/16" {
		t.Error("a provider took too much", r)
	}
	if r := serviceRoutesOf(c, &c.WANs[0], l); r != nil {
		t.Error("only where the owner allows it", r)
	}
}

func TestDHCPOptions(t *testing.T) {
	if o := dhcpOptions(config.WAN{}); !strings.Contains(o, "\nnoconfigure\n") {
		t.Error("dhcpcd must not set routes: a provider could take over the internet with option 121")
	}
	o := dhcpOptions(config.WAN{DHCP: &config.WANDHCP{VendorClass: `a"b\c`, ClientID: "id"}})
	if !strings.Contains(o, `vendorclassid "a\"b\\c"`+"\n") || !strings.Contains(o, "clientid \"id\"\n") {
		t.Error(o)
	}
	if o := dhcpOptions(config.WAN{DHCP: &config.WANDHCP{ClientID: "01:0a:Ff"}}); !strings.Contains(o, "clientid 01:0a:Ff\n") {
		t.Error("bytes, not text: " + o)
	}
}

// Other programs rely on these names, and there is nothing secret in them.
func TestLinesForOthers(t *testing.T) {
	d := &Daemon{cfg: fibre(), live: map[string]bool{"wan1": true}, leases: map[string]Lease{}}
	b, _ := json.Marshal(d.lines([]link{{Name: "thru.836", State: "UP"}}))
	want := `[{"name":"wan1","port":"wan1","role":"internet","vlan_id":835,"mode":"pppoe","pbit":0,"state":"up"},` +
		`{"name":"voice","port":"wan1","role":"service","vlan_id":837,"mode":"dhcp","pbit":0,"state":"down"},` +
		`{"name":"tv","port":"wan1","role":"bridge","vlan_id":836,"mode":"bridge","pbit":0,"state":"up"}]`
	if string(b) != want {
		t.Errorf("%s", b)
	}
}

func TestServiceKeepsItsAddresses(t *testing.T) {
	d := &Daemon{Store: store.Store{Dir: t.TempDir()}, cfg: fibre(), down: map[string]bool{}, sessions: map[string]string{}}
	d.leases = map[string]Lease{"voice": {Address: netip.MustParsePrefix("10.99.0.50/24"), Gateway: netip.MustParseAddr("10.99.0.1"), Routes: "10.98.0.0/16 10.99.0.2"}}
	with := d.learned(d.cfg)
	if !strings.Contains(with, "{ 10.98.0.0/16, 10.99.0.0/24 }") {
		t.Error(with)
	}
	d.leases = map[string]Lease{}
	if without := d.learned(d.cfg); without != with {
		t.Error("the service is down, and its traffic would take the internet: " + without)
	}
	if again := New(d.Store); again.learned(d.cfg) != with {
		t.Error("forgotten at a restart")
	}
	none := fibre()
	none.WANs = none.WANs[:1]
	d.learned(none)
	if again := New(d.Store); len(again.known) != 0 {
		t.Error("the service is gone, and its addresses stay")
	}
}

// The owner is told what the cloud gets: in thermo cloud, on the page Cloud and
// in docs/cloud.md. A new field needs a new text there first.
func TestCloudGetsOnlyWhatTheOwnerWasTold(t *testing.T) {
	fields := func(x any) (out []string) {
		for i := range reflect.TypeOf(x).NumField() {
			name, _, _ := strings.Cut(reflect.TypeOf(x).Field(i).Tag.Get("json"), ",")
			out = append(out, name)
		}
		slices.Sort(out)
		return out
	}
	if got := fields(CloudReport{}); !slices.Equal(got, []string{"allowed", "arch", "failed", "lines", "name", "ready", "uptime", "version", "wans"}) {
		t.Error(got)
	}
	if got := fields(Line{}); !slices.Equal(got, []string{"mode", "name", "pbit", "port", "role", "state", "up_since", "vlan_id"}) {
		t.Error(got)
	}
}
