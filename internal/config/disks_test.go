package config

import (
	"net/netip"
	"strings"
	"testing"
)

func cached(t *testing.T, edit func(*Config)) error {
	t.Helper()
	c := &Config{Version: 1, Hostname: "r",
		Ports: []Port{{Name: "wan1", MAC: "02:00:00:00:00:01", Role: "wan"}, {Name: "lan1", MAC: "02:00:00:00:00:02", Role: "lan", Network: "lan"}},
		WANs:  []WAN{{Port: "wan1", Path: 1, Addressing: "dhcp"}},
		Networks: []Network{{Name: "lan", VLAN: 1, Management: true, Address: netip.MustParsePrefix("10.0.1.1/24")}, {Name: "iot", VLAN: 2, Address: netip.MustParsePrefix("10.0.2.1/24")},
			{Name: "apps", Kind: KindContainers, Address: netip.MustParsePrefix("10.89.0.1/24")}},
		Disks: []Disk{{"games", "0f0e0d0c-0b0a-4908-8706-050403020100"}},
		Containers: []Container{{Name: "lancache", Image: "docker.io/lancachenet/monolithic:latest", Network: "apps", Address: netip.MustParseAddr("10.89.0.5"),
			Ports: []string{"80", "443"}, From: []string{"lan"}, Volumes: []string{"cache@games:/data/cache"}}},
		GameCache: &GameCache{Container: "lancache", Networks: []string{"lan"}, Services: []string{"steam"}}}
	edit(c)
	c.defaults()
	return c.Validate()
}

func TestGameCache(t *testing.T) {
	if err := cached(t, func(*Config) {}); err != nil {
		t.Fatal(err)
	}
	for want, edit := range map[string]func(*Config){
		`there is no disk "games"`:      func(c *Config) { c.Disks = nil },
		"is not valid, or used twice":   func(c *Config) { c.Disks[0].UUID = "../../sda1" },
		`disk name "a/b"`:               func(c *Config) { c.Disks[0].Name = "a/b" },
		"is not the name of a disk":     func(c *Config) { c.Containers[0].Volumes[0] = "cache@../x:/data/cache" },
		`there is no container "other"`: func(c *Config) { c.GameCache.Container = "other" },
		"cannot be reached from iot":    func(c *Config) { c.GameCache.Networks = []string{"iot"} },
		"would find itself":             func(c *Config) { c.GameCache.Networks = []string{"apps"} },
		"must have port 443":            func(c *Config) { c.Containers[0].Ports = []string{"80"} },
		`no service "warez"`:            func(c *Config) { c.GameCache.Services = []string{"warez"} },
		`"origin" cannot be loaded`:     func(c *Config) { c.GameCache.Preload = &Preload{From: []string{"origin"}} },
		"must look like 04:00":          func(c *Config) { c.GameCache.Preload = &Preload{From: []string{"steam"}, At: "4:00"} },
		"the cache is not for them": func(c *Config) {
			c.GameCache.Services, c.GameCache.Preload = []string{"wsus"}, &Preload{From: []string{"steam"}}
		},
		"choose at least one network": func(c *Config) { c.GameCache.Networks = nil },
	} {
		if err := cached(t, edit); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
}

func TestDiskVolumes(t *testing.T) {
	x := Container{Name: "cache", Volumes: []string{"a@games:/a", "b:/b", "c@games:/c:ro"}}
	c := &Config{Networks: []Network{{Name: "apps", Kind: KindContainers, Address: netip.MustParsePrefix("10.89.0.1/24")}}}
	x.Network = "apps"
	args := strings.Join(c.PodmanArgs(&x, "/cid"), " ")
	for _, want := range []string{"--volume=/run/thermo-disks/games/containers/cache/a:/a:idmap ", "--volume=/var/lib/containers/thermo/cache/b:/b:U ", "--volume=/run/thermo-disks/games/containers/cache/c:/c:idmap,ro"} {
		if !strings.Contains(args, want) {
			t.Errorf("no %s in %s", want, args)
		}
	}
	if d := x.DisksOf(); len(d) != 1 || d[0] != "games" {
		t.Error(d)
	}
}
