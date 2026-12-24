package graphics

import (
	"os"
	"path/filepath"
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
