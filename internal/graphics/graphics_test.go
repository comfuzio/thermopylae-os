package graphics

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// chip makes a render node of a driver in a pretend /sys.
func chip(t *testing.T, root, node, driver string) {
	t.Helper()
	dir := filepath.Join(root, "sys/class/drm", node, "device")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../../../bus/pci/drivers/"+driver, filepath.Join(dir, "driver")); err != nil {
		t.Skip(err) // Windows
	}
}

func TestNode(t *testing.T) {
	root, d := t.TempDir(), Supported(t.TempDir())
	if d != (Driver{"i915", "i915", Usual}) || Node(root, d) != "" {
		t.Fatal(d, Node(root, d))
	}
	// Another chip has the usual number, and a card is never taken.
	chip(t, root, "renderD128", "nouveau")
	chip(t, root, "card0", "i915")
	if n := Node(root, d); n != "" {
		t.Error(n)
	}
	chip(t, root, "renderD129", "i915")
	if n := Node(root, d); n != "/dev/dri/renderD129" {
		t.Error(n)
	}
}

func TestTheImageNamesTheDriver(t *testing.T) {
	if _, err := os.Stat("../../image/mkosi.extra/usr/share/thermopylae/graphics"); err != nil {
		t.Error(err)
	}
	if d := Supported("../../image/mkosi.extra"); d != (Driver{"i915", "i915", Usual}) {
		t.Errorf("%+v", d)
	}
}

func TestChip(t *testing.T) {
	const alias = "alias pci:v000010DEd*sv*sd*bc03sc*i* nouveau\nalias pci:v00008086d000046D1sv*sd*bc03sc*i* i915\nalias pci:v00008086d000056A0sv*sd*bc03sc*i* xe\n"
	for i, x := range []struct {
		class, id string
		want      bool
	}{
		{"0x030000", "pci:v00008086d000046D1sv00008086sd00007270bc03sc00i00", true},  // N100
		{"0x030000", "pci:v00008086d000056A0sv00008086sd00007270bc03sc00i00", false}, // only for xe
		{"0x030000", "pci:v00001234d00001111sv00001AF4sd00001100bc03sc00i00", false}, // a virtual machine
		{"0x020000", "pci:v00008086d0000125Csv00008086sd00000000bc02sc00i00", false}, // a network card
	} {
		root := t.TempDir()
		dev, mod := root+"/sys/bus/pci/devices/0000_00_02.0", root+"/usr/lib/modules/7.3"
		os.MkdirAll(dev, 0o755)
		os.MkdirAll(mod, 0o755)
		os.WriteFile(dev+"/class", []byte(x.class+"\n"), 0o644)
		os.WriteFile(dev+"/modalias", []byte(x.id+"\n"), 0o644)
		os.WriteFile(mod+"/modules.alias", []byte(alias), 0o644)
		if got := Chip(root, "7.3", Supported(root)); got != x.want {
			t.Errorf("%d: %v", i, got)
		}
	}
	if Chip(t.TempDir(), "7.3", Supported("")) {
		t.Error("a chip without any device")
	}
}

func TestTheWebInterfaceHasTheSameWarning(t *testing.T) {
	b, err := os.ReadFile("../../web/src/texts.ts")
	if err != nil || !strings.Contains(string(b), Warning) {
		t.Error("graphicsWarning in web/src/texts.ts is another text", err)
	}
}
