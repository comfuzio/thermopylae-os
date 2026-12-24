package netd

import (
	"fmt"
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
