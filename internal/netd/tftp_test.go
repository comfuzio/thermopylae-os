package netd

import (
	"fmt"
	"testing"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/store"
)

func TestTFTPState(t *testing.T) {
	now := time.Now()
	for s, want := range map[tftpState]bool{
		{}: false, {On: true}: true, {On: true, Until: now.Add(time.Minute)}: true, {On: true, Until: now}: false, {Until: now.Add(time.Minute)}: false,
	} {
		if s.serves(now) != want {
			t.Errorf("%+v", s)
		}
	}
	d := &Daemon{Store: store.Store{Dir: t.TempDir()}}
	if s := d.tftpState(); s.On {
		t.Error("on by itself")
	}
	if s := d.TFTP(); s.On || len(s.Networks) != 0 {
		t.Errorf("%+v", s)
	}
	if err := d.SetTFTP(TFTPWish{On: true}); err == nil {
		t.Error("on without a network")
	}
	c, err := config.Parse([]byte(`{"version": 1, "ports": [{"name": "wan1", "mac": "02:00:00:00:00:01", "role": "wan"}, {"name": "lan1", "mac": "02:00:00:00:00:03", "role": "trunk", "network": "lan", "tagged": ["phones"]}], "wans": [{"port": "wan1", "path": 1, "addressing": "dhcp"}],
		"networks": [{"name": "lan", "vlan": 10, "address": "10.0.10.1/24", "management": true}, {"name": "phones", "vlan": 30, "address": "10.0.30.1/24"}],
		"tftp": {"networks": ["phones"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(tftpWish(c, tftpState{On: true}).Addresses); got != "[10.0.30.1]" {
		t.Error(got)
	}
	d.cfg = c
	for _, m := range []int{-1, 8 * 24 * 60} {
		if err := d.SetTFTP(TFTPWish{On: true, Minutes: m}); err == nil {
			t.Error(m)
		}
	}
}
