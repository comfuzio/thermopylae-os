package netd

import (
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

func TestTunnelStatus(t *testing.T) {
	d := &Daemon{cfg: &config.Config{Tunnel: &config.Tunnel{}}}
	if s := d.tunnelStatus(); s == nil || s.Connections != 0 {
		t.Error("a new tunnel:", s)
	}
	d.tunnel = &TunnelStatus{Connections: 4}
	if s := d.tunnelStatus(); s.Connections != 4 {
		t.Error("a tunnel that works:", s)
	}
	d.cfg = &config.Config{}
	if s := d.tunnelStatus(); s != nil {
		t.Error("a tunnel that is gone:", s)
	}
}
