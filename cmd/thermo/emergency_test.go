package main

import (
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/netd"
)

func TestEmergencyWish(t *testing.T) {
	ssh, none := func() string { return "10.0.10.9" }, func() string { return "" }
	for _, x := range []struct {
		args []string
		from func() string
		want netd.EmergencyWish
		ok   bool
	}{
		{[]string{"on"}, ssh, netd.EmergencyWish{On: true, Address: "10.0.10.9"}, true},
		{[]string{"on"}, none, netd.EmergencyWish{}, false}, // nobody shuts themselves out by accident
		{[]string{"on", "-console"}, ssh, netd.EmergencyWish{On: true, Console: true}, true},
		{[]string{"on", "-keep", "10.0.10.7"}, ssh, netd.EmergencyWish{On: true, Address: "10.0.10.7"}, true},
		{[]string{"off"}, none, netd.EmergencyWish{}, true},
		{nil, ssh, netd.EmergencyWish{}, false},
		{[]string{"on", "-keep"}, ssh, netd.EmergencyWish{}, false},
	} {
		w, err := emergencyWish(x.args, x.from)
		if (err == nil) != x.ok || x.ok && w != x.want {
			t.Errorf("%v: %+v %v", x.args, w, err)
		}
	}
}
