package config

import (
	"slices"
	"strings"
	"testing"
)

func TestControllers(t *testing.T) {
	make := func() *Config {
		c := full(t)
		n := c.Network("apps")
		a := n.Gateway().Next().Next().Next()
		c.Containers = append(c.Containers,
			Container{Name: "unifi", Image: "ghcr.io/lemker/unifi-os-server:latest", Network: "apps", Address: a, Ports: []string{"443", "8080"}, From: []string{"lan"}, Volumes: []string{"data:/data"},
				Env: map[string]string{"UOS_SYSTEM_IP": a.String()}, MemoryMB: 3072, CPUs: 2, Systemd: true},
			Container{Name: "omada", Image: "docker.io/mbentley/omada-controller:6", Network: "apps", Address: a.Next(), Ports: []string{"29811-29817"}, From: []string{"lan"}, MemoryMB: 2048, CPUs: 2})
		c.Controllers = []Controller{{Kind: UniFi, Container: "unifi", Networks: []string{"lan"}}, {Kind: Omada, Container: "omada", Networks: []string{"lan"}}}
		return c
	}
	c := make()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	args := c.PodmanArgs(c.Container("unifi"), "/run/x.cid")
	for _, want := range []string{"--systemd=always", "--userns=auto:size=65536", "--stop-timeout=60", "--volume=/var/lib/containers/thermo/unifi/data:/data:idmap", "--security-opt=seccomp=/run/thermopylae/container-calls.json"} {
		if !slices.Contains(args, want) {
			t.Errorf("missing %s in %q", want, args)
		}
	}
	if s := strings.Join(args, " "); strings.Contains(s, "cap-add") || strings.Contains(s, "cgroupns") || strings.Contains(s, "/sys") {
		t.Errorf("no more rights than others: %s", s)
	}
	if a := c.PodmanArgs(c.Container("omada"), "/run/x.cid"); !slices.Contains(a, "--stop-timeout=60") || slices.Contains(a, "--systemd=always") {
		t.Errorf("%q", a)
	}
	if a := c.PodmanArgs(&c.Containers[0], "/run/x.cid"); !slices.Contains(a, "--stop-timeout=10") {
		t.Errorf("%q", a)
	}
	for want, change := range map[string]func(*Config){
		`no kind of controller "aruba"`:    func(c *Config) { c.Controllers[0].Kind = "aruba" },
		`"omada", or it is there twice`:    func(c *Config) { c.Controllers[0] = c.Controllers[1] },
		`there is no container "x"`:        func(c *Config) { c.Controllers[0].Container = "x" },
		"must have port 8080":              func(c *Config) { c.Container("unifi").Ports = []string{"443", "8080/udp"} },
		"must have port 29814":             func(c *Config) { c.Container("omada").Ports = []string{"29811-29813"} },
		"needs systemd":                    func(c *Config) { c.Container("unifi").Systemd = false },
		"but the container unifi has":      func(c *Config) { c.Container("unifi").Env["UOS_SYSTEM_IP"] = "10.89.0.99" },
		"choose at least one network":      func(c *Config) { c.Controllers[0].Networks = nil },
		"cannot be reached from iot":       func(c *Config) { c.Controllers[0].Networks = []string{"iot"} },
		"no access points are there":       func(c *Config) { c.Controllers[0].Networks = []string{"apps"} },
		`network "nowhere" does not exist`: func(c *Config) { c.Controllers[0].Networks = []string{"nowhere"} },
	} {
		c := make()
		change(c)
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
	c.Container("unifi").Env["UOS_SYSTEM_IP"] = "unifi.example.com"
	if err := c.Validate(); err != nil {
		t.Error("a name is fine:", err)
	}
}
