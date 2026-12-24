// Package graphics finds the graphics chip that containers may use.
// SPDX-License-Identifier: AGPL-3.0-or-later
package graphics

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Warning is said wherever a container may get the graphics chip. The web
// interface has the same text in web/src/texts.ts.
const Warning = "This container may use the graphics chip. It then talks directly to a driver in the heart of the router. " +
	"If the container is broken into, a bug in that driver could give away the whole router. " +
	"Turn this on only for a program you trust, and keep the router up to date."

// ErrNone is why a container with "graphics" does not start on another machine.
var ErrNone = errors.New("this machine has no graphics chip that the router supports")

// Driver is the one driver that containers may use.
type Driver struct {
	Module string // for modprobe
	Name   string // as the kernel shows it at a device
}

// Supported reads it from the image: the name of the module, and of the driver.
func Supported(root string) Driver {
	b, _ := os.ReadFile(root + "/usr/share/thermopylae/graphics")
	if f := strings.Fields(string(b)); len(f) == 2 {
		return Driver{f[0], f[1]}
	}
	return Driver{"i915", "i915"}
}

// Node is the device file of the supported chip for programs that calculate, or
// "" if there is none, as before its driver is loaded. Its number is often 128,
// but another chip may have that one. Never a card*, which controls the screen.
func Node(root string, d Driver) string {
	list, _ := filepath.Glob(root + "/sys/class/drm/renderD*")
	slices.Sort(list)
	for _, n := range list {
		if l, err := os.Readlink(n + "/device/driver"); err == nil && filepath.Base(l) == d.Name {
			return "/dev/dri/" + filepath.Base(n)
		}
	}
	return ""
}
