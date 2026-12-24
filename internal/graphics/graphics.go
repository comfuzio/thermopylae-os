// Package graphics finds the graphics chip that containers may use.
// SPDX-License-Identifier: AGPL-3.0-or-later
package graphics

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Warning is said wherever a container may get the graphics chip. The web
// interface has the same text in web/src/texts.ts.
const Warning = "This container may use the graphics chip. It then talks directly to a driver in the heart of the router. " +
	"If the container is broken into, a bug in that driver could give away the whole router. " +
	"Turn this on only for a program you trust, and keep the router up to date."

// ErrNone is why a container with "graphics" does not start on another machine.
var ErrNone = errors.New("this machine has no graphics chip that the router supports")

// ErrBlind is why it does not start where nothing would notice the heat.
var ErrBlind = errors.New("the router cannot read the temperature of its processor, so no container may use the graphics chip")

// Driver is the one driver that containers may use.
type Driver struct {
	Module string // for modprobe
	Name   string // as the kernel shows it at a device
	Limits Limits
}

// Supported reads it from the image, with the limits of the guard. A value that
// makes no sense is not used.
func Supported(root string) Driver {
	d := Driver{"i915", "i915", Usual}
	b, _ := os.ReadFile(root + "/usr/share/thermopylae/graphics")
	for line := range strings.Lines(string(b)) {
		k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
		n, _ := strconv.Atoi(v)
		switch {
		case k == "module" && v != "":
			d.Module = v
		case k == "driver" && v != "":
			d.Name = v
		case n <= 0:
		case k == "mhz":
			d.Limits.MHz = n
		case k == "slow":
			d.Limits.Slow = float64(n)
		case k == "stop":
			d.Limits.Stop = float64(n)
		case k == "back":
			d.Limits.Back = time.Duration(n) * time.Second
		}
	}
	d.Limits.Stop = min(d.Limits.Stop, Usual.Stop)
	d.Limits.Slow = min(d.Limits.Slow, d.Limits.Stop)
	d.Limits.Cool = min(d.Limits.Cool, d.Limits.Slow)
	return d
}

// Chip tells whether the machine has a chip for the driver, also while the
// driver is not loaded: the list of the driver's chips is beside the modules.
func Chip(root, release string, d Driver) bool {
	var ids []string
	list, _ := filepath.Glob(root + "/sys/bus/pci/devices/*")
	for _, dev := range list {
		class, _ := os.ReadFile(dev + "/class")
		if !strings.HasPrefix(string(class), "0x03") { // displays
			continue
		}
		if b, err := os.ReadFile(dev + "/modalias"); err == nil {
			ids = append(ids, strings.TrimSpace(string(b)))
		}
	}
	if len(ids) == 0 {
		return false
	}
	aliases, _ := os.ReadFile(root + "/usr/lib/modules/" + release + "/modules.alias")
	for line := range strings.Lines(string(aliases)) {
		if f := strings.Fields(line); len(f) == 3 && f[0] == "alias" && f[2] == d.Module {
			if slices.ContainsFunc(ids, func(id string) bool { ok, _ := path.Match(f[1], id); return ok }) {
				return true
			}
		}
	}
	return false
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
