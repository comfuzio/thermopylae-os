package netd

import (
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

func TestServicesOf(t *testing.T) {
	c := &config.Config{Networks: []config.Network{{Name: "home", VLAN: 10}}}
	if got := fmt.Sprint(servicesOf(c, false)); got != "[{dns thermo-dns.service} {undo thermo-guard.service} {alerts thermo-alerts.service}]" {
		t.Error(got)
	}
	c.Networks[0].DHCP = &config.DHCP{}
	c.Packages = []config.Package{{Name: "tailscale"}}
	c.WANs = []config.WAN{{Port: "wan1", TV: []string{"home"}}}
	if got := fmt.Sprint(servicesOf(c, true)); got != "[{dns thermo-dns.service} {dhcp thermo-dhcp.service} {ipv6 thermo-ra.service} {tv thermo-tv.service} {undo thermo-guard.service} {alerts thermo-alerts.service} {tailscale thermo-tailscale.service}]" {
		t.Error(got)
	}
	if got := fmt.Sprint(homeDevs(&config.Config{Networks: []config.Network{{Name: "home", VLAN: 10}, {Name: "apps", Kind: "containers"}}, WireGuard: config.WireGuards{{Name: "home"}, {Name: "old", Off: true}}})); got != "[br0.10 ct-apps wgs-home]" {
		t.Error(got)
	}
}

func TestServiceUnit(t *testing.T) {
	c := &config.Config{Networks: []config.Network{{Name: "home", VLAN: 10}}, Packages: []config.Package{{Name: "netbird"}}}
	for _, x := range []struct{ name, action, unit, why string }{
		{"dns", "restart", "thermo-dns.service", ""},
		{"netbird", "stop", "thermo-netbird.service", ""},
		{"undo", "restart", "thermo-guard.service", ""},
		{"undo", "stop", "", "locks you out"},
		{"dhcp", "start", "", "no service"}, // not in this configuration
		{"wireguard", "stop", "", "no service"},
		{"thermo-netd.service", "stop", "", "no service"},
		{"dns", "mask", "", "start, stop or restart"},
		{"dns", "", "", "start, stop or restart"},
	} {
		unit, err := serviceUnit(c, false, ServiceWish{x.name, x.action})
		if unit != x.unit || (err == nil) != (x.why == "") || err != nil && !strings.Contains(err.Error(), x.why) {
			t.Errorf("%s %s: %q, %v", x.action, x.name, unit, err)
		}
	}
	if _, err := serviceUnit(nil, false, ServiceWish{"dns", "stop"}); err == nil {
		t.Error("a router without a configuration")
	}
}

func TestServiceStates(t *testing.T) {
	props := parseProperties(`Id=a.service
ActiveState=active
SubState=running
NRestarts=2
ActiveEnterTimestamp=Wed 2026-12-23 15:55:31 UTC

Id=b.service
ActiveState=activating
SubState=auto-restart
NRestarts=9

Id=c.service
ActiveState=activating
SubState=start

Id=d.service
ActiveState=failed

Id=e.service
ActiveState=inactive
`)
	var want []wanted
	for _, x := range "abcdef" {
		want = append(want, wanted{string(x), string(x) + ".service"})
	}
	if got := fmt.Sprint(serviceStates(want, props)); got != "[{a on 2026-12-23T15:55:31Z 2} {b failed  9} {c starting  0} {d failed  0} {e stopped  0} {f stopped  0}]" {
		t.Error(got)
	}
}

func TestKernelCounts(t *testing.T) {
	f := filepath.Join(t.TempDir(), "acct")
	if kernelCounts(f) {
		t.Error("without the kernel's list of connections nothing is counted")
	}
	for text, want := range map[string]bool{"0\n": false, "1\n": true} {
		if err := os.WriteFile(f, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if kernelCounts(f) != want {
			t.Errorf("%q: %v", text, !want)
		}
	}
}

func TestSecondAddresses(t *testing.T) {
	c := &config.Config{WireGuard: config.WireGuards{{Range: netip.MustParsePrefix("10.100.0.0/24"), Range6: config.WireGuardRange6, Peers: []config.Peer{
		{Name: "phone", Address: netip.MustParseAddr("10.100.0.2")}, {Name: "old", Address: netip.MustParseAddr("10.100.0.4"), Off: true}}},
		{Range: netip.MustParsePrefix("10.101.0.0/24"), Range6: netip.MustParsePrefix("fd3c:9e4b:1a08::/64"), Peers: []config.Peer{{Name: "phone", Address: netip.MustParseAddr("10.101.0.2")}}}}}
	if got := fmt.Sprint(secondAddresses(c)); got != "map[fd3c:9e4b:1a07::2:10.100.0.2 fd3c:9e4b:1a07::4:10.100.0.4 fd3c:9e4b:1a08::2:10.101.0.2]" {
		t.Error(got)
	}
	if len(secondAddresses(nil))+len(secondAddresses(&config.Config{})) != 0 {
		t.Error("without a VPN there are none")
	}
}
