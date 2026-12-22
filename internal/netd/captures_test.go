package netd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

func TestCaptureDev(t *testing.T) {
	raw, err := os.ReadFile("../config/testdata/full.json")
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	n, w, p := &c.Networks[0], &c.WANs[0], c.Ports[0]
	for on, want := range map[string]string{"network:" + n.Name: n.Dev(), "wan:" + w.ID(): w.Dev(), "vpn:" + c.VPNs[0].Name: c.VPNs[0].Name, "port:" + p.Name: p.Name} {
		dev, label, tagged, err := captureDev(c, on)
		if err != nil || dev != want || label == "" || tagged != (on == "port:"+p.Name) {
			t.Errorf("%s: %s %q %v %v, want %s", on, dev, label, tagged, err, want)
		}
	}
	for _, on := range []string{"", "lo", "network:nowhere", "dev:lo", "port:any"} {
		if dev, _, _, err := captureDev(c, on); err == nil {
			t.Errorf("%q gave %s", on, dev)
		}
	}
}

func TestRunning(t *testing.T) {
	d := t.TempDir()
	q, s := filepath.Join(d, "q"), filepath.Join(d, "s")
	if running(q, s) != nil {
		t.Error("nothing was asked for")
	}
	os.WriteFile(q, []byte(`{"id":"20261222-120000","on":"network:home"}`), 0o600)
	os.WriteFile(s, []byte(`{"id":"20261222-110000","state":"running","packets":7}`), 0o600) // of the one before
	if c := running(q, s); c == nil || c.State != "starting" || c.On != "network:home" {
		t.Errorf("%+v", c)
	}
	os.WriteFile(s, []byte(`{"id":"20261222-120000","state":"running","packets":7}`), 0o600)
	if c := running(q, s); c.State != "running" || c.Packets != 7 {
		t.Errorf("%+v", c)
	}
}
