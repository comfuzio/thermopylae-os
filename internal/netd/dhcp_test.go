package netd

import (
	"net/netip"
	"slices"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/dhcp"
)

func TestDHCPDevices(t *testing.T) {
	c := &config.Config{
		Ports:    []config.Port{{Name: "wan1", Role: "wan"}, {Name: "lan1", Role: "lan", Network: "lan"}, {Name: "lan2", Role: "trunk", Network: "iot", Tagged: []string{"lan"}}, {Name: "lan3", Role: "lan", Network: "iot"}},
		Networks: []config.Network{{Name: "lan", Address: netip.MustParsePrefix("10.0.10.1/24")}},
	}
	n := &c.Networks[0]
	at := map[string][]string{"a": {"lan1"}, "b": {"lan3"}}
	if got := portsToReconnect(c, n, "", at); !slices.Equal(got, []string{"lan1", "lan2"}) {
		t.Error(got)
	}
	if got := portsToReconnect(c, n, "a", at); !slices.Equal(got, []string{"lan1"}) {
		t.Error(got)
	}
	// It is at a port that does not have this network, or nowhere.
	if got := append(portsToReconnect(c, n, "b", at), portsToReconnect(c, n, "c", at)...); len(got) != 0 {
		t.Error(got)
	}
	ip := netip.MustParseAddr
	l := []dhcp.Lease{{Address: ip("10.0.10.100"), MAC: "a"}, {Address: ip("10.0.10.101"), MAC: "gone"}, {Address: ip("10.0.20.100"), MAC: "gone"}}
	if got := absent(n, l, at); !slices.Equal(got, []netip.Addr{ip("10.0.10.101")}) {
		t.Error(got)
	}
}
