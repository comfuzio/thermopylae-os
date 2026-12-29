package config

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func full(t *testing.T) *Config {
	t.Helper()
	raw, err := os.ReadFile("testdata/full.json")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestContainers(t *testing.T) {
	c := full(t)
	n := c.Network("apps")
	if n.Dev() != "ct-apps" || c.Containers[1].MemoryMB != 256 || c.Containers[1].CPUs != 1 {
		t.Errorf("%s %+v", n.Dev(), c.Containers[1])
	}
	args := c.PodmanArgs(&c.Containers[0], "/run/x.cid")
	for _, want := range []string{"--network=thermo-apps:ip=10.89.0.10", "--dns=10.89.0.1", "--userns=auto", "--memory=128m", "--memory-swap=128m", "--shm-size=96m", "--cpus=0.5",
		"--security-opt=seccomp=/run/thermopylae/container-calls.json",
		"--env-file=/run/thermopylae/containers/web.env", "--volume=/var/lib/containers/thermo/web/html:/usr/share/nginx/html:U,ro", "--volume=/var/lib/containers/thermo/web/logs:/var/log/nginx:U"} {
		if !slices.Contains(args, want) {
			t.Errorf("missing %s in %q", want, args)
		}
	}
	if slices.ContainsFunc(args, func(a string) bool {
		return strings.HasPrefix(a, "-p") || strings.HasPrefix(a, "--publish") || strings.Contains(a, "privileged")
	}) {
		t.Errorf("never a port of the router, never privileged: %q", args)
	}
	// no-new-privileges is off by default, and on only when the container asks for it.
	if slices.Contains(args, "--security-opt=no-new-privileges") {
		t.Error("no-new-privileges must be off unless the container asks for it")
	}
	c.Containers[0].NoNewPrivs = true
	if !slices.Contains(c.PodmanArgs(&c.Containers[0], "/run/x.cid"), "--security-opt=no-new-privileges") {
		t.Error("no-new-privileges was not set when the container asked for it")
	}
	c.Containers[0].NoNewPrivs = false
	b := c.PodmanArgs(&c.Containers[1], "/run/y.cid")
	if !slices.Equal(b[len(b)-5:], []string{"--", "ghcr.io/example/backup:2", "run", "--every", "1h"}) {
		t.Errorf("image and command at the end: %q", b)
	}
}

// A command line is no place for a value: every user of the router may read it.
func TestVariables(t *testing.T) {
	c := full(t)
	x := &c.Containers[0]
	x.Env = map[string]string{"PASSWORD": "sword = fish #1 ", "KEY": "-----BEGIN\nsecret-line\n", "PATH": "/app", "END": "cr\r", "LONG": strings.Repeat("x", 70000), "EMPTY": ""}
	file, own := x.Variables()
	if want := "EMPTY=\nPASSWORD=sword = fish #1 \nPATH=/app\n"; file != want {
		t.Errorf("file %q, want %q", file, want)
	}
	if len(own) != 3 || own[0] != "END=cr\r" || own[1] != "KEY=-----BEGIN\nsecret-line\n" || !strings.HasPrefix(own[2], "LONG=xxx") {
		t.Errorf("own: %.60q", own)
	}
	args := c.PodmanArgs(x, "/run/x.cid")
	for _, want := range []string{"--env-file=/run/thermopylae/containers/web.env", "--env=KEY", "--env=END", "--env=LONG"} {
		if !slices.Contains(args, want) {
			t.Errorf("missing %s in %q", want, args)
		}
	}
	for k, v := range x.Env {
		if v != "" && strings.Contains(strings.Join(args, "\x00"), v) {
			t.Errorf("the value of %s is on the command line", k)
		}
	}
	x.Env = nil
	if s := strings.Join(c.PodmanArgs(x, "/run/x.cid"), " "); strings.Contains(s, "--env") {
		t.Errorf("no variables: %s", s)
	}
}

func TestContainersRefused(t *testing.T) {
	for name, change := range map[string]func(*Config){
		"short image":             func(c *Config) { c.Containers[0].Image = "nginx" },
		"image as an option":      func(c *Config) { c.Containers[0].Image = "-ea.b/c" },
		"part with a dash":        func(c *Config) { c.Containers[0].Image = "a.-b/c" },
		"image with spaces":       func(c *Config) { c.Containers[0].Image = "docker.io/library/nginx latest" },
		"gateway address":         func(c *Config) { c.Containers[0].Address = c.Network("apps").Gateway() },
		"outside":                 func(c *Config) { c.Containers[0].Address = c.Network("lan").Gateway().Next() },
		"same address":            func(c *Config) { c.Containers[1].Address = c.Containers[0].Address },
		"same name":               func(c *Config) { c.Containers[1].Name = "web" },
		"not a container net":     func(c *Config) { c.Containers[0].Network = "lan" },
		"from itself":             func(c *Config) { c.Containers[0].From = []string{"apps"} },
		"from nowhere":            func(c *Config) { c.Containers[0].From = []string{"guest"} },
		"from, no ports":          func(c *Config) { c.Containers[0].Ports = nil },
		"bad port":                func(c *Config) { c.Containers[0].Ports = []string{"80/sctp"} },
		"host folder":             func(c *Config) { c.Containers[0].Volumes = []string{"/etc:/etc"} },
		"relative path":           func(c *Config) { c.Containers[0].Volumes = []string{"data:data"} },
		"escape":                  func(c *Config) { c.Containers[0].Volumes = []string{"data:/a/../b"} },
		"same path":               func(c *Config) { c.Containers[0].Volumes = []string{"a:/x", "b:/x"} },
		"bad variable":            func(c *Config) { c.Containers[0].Env = map[string]string{"A-B": "x"} },
		"little memory":           func(c *Config) { c.Containers[0].MemoryMB = 8 },
		"negative shared memory":  func(c *Config) { c.Containers[0].ShmMB = -1 },
		"more shared than memory": func(c *Config) { c.Containers[0].ShmMB = 129 },
		"too many cpus":           func(c *Config) { c.Containers[0].CPUs = 1000 },
		"vlan":                    func(c *Config) { c.Network("apps").VLAN = 30 },
		"dhcp":                    func(c *Config) { c.Network("apps").DHCP = &DHCP{} },
		"management":              func(c *Config) { c.Network("apps").Management = true },
		"long name":               func(c *Config) { c.Network("apps").Name = "applications_x"; c.Containers = nil },
		"on a port":               func(c *Config) { c.Ports[3].Tagged = append(c.Ports[3].Tagged, "apps") },
		"unknown kind":            func(c *Config) { c.Network("apps").Kind = "vm" },
	} {
		c := full(t)
		change(c)
		if _, err := Parse(c.JSON()); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	c := full(t)
	c.Ports = append(c.Ports, Port{Name: "ct-x", MAC: "02:00:00:00:00:09", Role: "disabled"})
	if _, err := Parse(c.JSON()); err == nil {
		t.Error("a port must not take the name of a bridge for containers")
	}
}

// The web interface refuses the same images as the router.
func TestImageRuleInTheWebInterface(t *testing.T) {
	src, err := os.ReadFile("../../web/src/lib/edit.ts")
	if err != nil {
		t.Fatal(err)
	}
	if want := "export const imageName = /" + strings.ReplaceAll(imageRe.String(), "/", `\/`) + "/\n"; !strings.Contains(strings.ReplaceAll(string(src), "\r\n", "\n"), want) {
		t.Errorf("web/src/lib/edit.ts lacks\n%s", want)
	}
}

func TestSharedMemoryIsLeftToPodmanUnlessSet(t *testing.T) {
	c := full(t)
	if a := strings.Join(c.PodmanArgs(&c.Containers[1], "/x"), " "); strings.Contains(a, "shm") {
		t.Error(a)
	}
}
