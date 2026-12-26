package config

// Disks besides the router's own, for the data of containers, and the game cache
// that uses them. SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/comfuzio/thermopylae-os/internal/gamecache"
)

// Disk is a disk that `thermo disk prepare` made ready. The router's own disk is
// never one of them.
type Disk struct {
	Name string `json:"name"`
	UUID string `json:"uuid"` // of its file system
}

// DiskDir is where the disks are mounted, by name.
const DiskDir = "/run/thermo-disks"

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// DiskName tells whether a disk can have this name.
func DiskName(s string) bool { return labelRe.MatchString(s) }

// Disk finds one by name.
func (c *Config) Disk(name string) *Disk {
	for i := range c.Disks {
		if c.Disks[i].Name == name {
			return &c.Disks[i]
		}
	}
	return nil
}

func (c *Config) validateDisks() (errs []error) {
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf(f, a...)) }
	if len(c.Disks) > 32 {
		bad("at most 32 disks")
	}
	names, ids := map[string]bool{}, map[string]bool{}
	for _, d := range c.Disks {
		if !DiskName(d.Name) || names[d.Name] {
			bad("disk name %q is not valid, or used twice", d.Name)
		}
		if !uuidRe.MatchString(d.UUID) || ids[d.UUID] {
			bad("disk %s: the uuid %q is not valid, or used twice. `thermo disk` shows it", d.Name, d.UUID)
		}
		names[d.Name], ids[d.UUID] = true, true
	}
	return errs
}

// GameCache sends downloads of games to a LanCache in a container: the router's
// DNS server answers its address for the names of the services.
type GameCache struct {
	Container string   `json:"container"`
	Networks  []string `json:"networks"`
	// Services are those of the cache, see package gamecache. Empty: all.
	Services []string `json:"services,omitempty"`
	Preload  *Preload `json:"preload,omitempty"`
}

// Preload loads games into the cache before somebody wants them. Which games is
// not part of the configuration: thermo-netd keeps that.
type Preload struct {
	From []string `json:"from"` // services, see gamecache.Preloaders
	// At is the time of day for new versions of the chosen games, such as "04:00".
	// Empty: only when you ask for it.
	At string `json:"at,omitempty"`
}

var clockRe = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// GameServices are the services whose downloads go to the cache.
func (c *Config) GameServices() []gamecache.Service {
	g := c.GameCache
	if g == nil {
		return nil
	}
	var out []gamecache.Service
	for _, s := range gamecache.Services {
		if len(g.Services) == 0 || slices.Contains(g.Services, s.Name) {
			out = append(out, s)
		}
	}
	return out
}

func (c *Config) validateGameCache() (errs []error) {
	g := c.GameCache
	if g == nil {
		return nil
	}
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf("game cache: "+f, a...)) }
	for i, s := range g.Services {
		if gamecache.Find(s) == nil || slices.Contains(g.Services[:i], s) {
			bad("there is no service %q, or it is there twice", s)
		}
	}
	if p := g.Preload; p != nil {
		for i, s := range p.From {
			if gamecache.FindPreloader(s) == nil || slices.Contains(p.From[:i], s) {
				bad("games of %q cannot be loaded ahead, or it is there twice", s)
			} else if len(g.Services) > 0 && !slices.Contains(g.Services, s) {
				bad("games of %s are loaded ahead, but the cache is not for them: add it to services", s)
			}
		}
		if len(p.From) == 0 {
			bad("preload needs at least one service in from")
		}
		if p.At != "" && !clockRe.MatchString(p.At) {
			bad("the time %q must look like 04:00", p.At)
		}
	}
	if len(g.Networks) == 0 {
		bad("choose at least one network")
	}
	x := c.Container(g.Container)
	if x == nil {
		bad("there is no container %q", g.Container)
		return errs
	}
	for _, p := range []int{80, 443} {
		open := slices.ContainsFunc(x.Ports, func(s string) bool {
			cp, err := ParseContainerPort(s)
			lo, hi, _ := PortRange(cp.Ports)
			return err == nil && cp.Protocol == "tcp" && lo <= p && p <= hi
		})
		if !open {
			bad("the container %s must have port %d in ports: names that point to it are asked there", x.Name, p)
		}
	}
	for i, n := range g.Networks {
		net := c.Network(n)
		switch {
		case net == nil || slices.Contains(g.Networks[:i], n):
			bad("network %q does not exist, or is there twice", n)
		case net.Containers():
			bad("%s is a network for containers: the cache would find itself instead of the internet", n)
		case !slices.Contains(x.From, n):
			bad("the container %s cannot be reached from %s: add it to its from", x.Name, n)
		}
	}
	return errs
}

// VolumeDir is the folder of a volume on the router.
func (x *Container) VolumeDir(v Volume) string {
	if v.Disk != "" {
		return strings.Join([]string{DiskDir, v.Disk, "containers", x.Name, v.Name}, "/")
	}
	return strings.Join([]string{ContainerDir, x.Name, v.Name}, "/")
}

// DisksOf are the disks that a container keeps data on.
func (x *Container) DisksOf() (out []string) {
	for _, s := range x.Volumes {
		if v, err := ParseVolume(s); err == nil && v.Disk != "" && !slices.Contains(out, v.Disk) {
			out = append(out, v.Disk)
		}
	}
	return out
}
