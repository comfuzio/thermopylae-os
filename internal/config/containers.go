// Containers for small services on the router itself, run by Podman.
// SPDX-License-Identifier: AGPL-3.0-or-later
package config

import (
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// KindContainers marks a network for containers: a bridge of its own on the
// router, with no port and no VLAN. Like any other network, it reaches the
// internet, and nothing reaches it unless a rule or a port forward says so.
const KindContainers = "containers"

// Container is one service that runs on the router.
type Container struct {
	Name    string     `json:"name"`
	Image   string     `json:"image"` // with its registry, e.g. docker.io/library/nginx:1.27
	Network string     `json:"network"`
	Address netip.Addr `json:"address"`
	// Ports may be reached from the networks in From: "80", "53/udp", "8000-8100/tcp".
	Ports   []string          `json:"ports,omitempty"`
	From    []string          `json:"from,omitempty"`
	Command []string          `json:"command,omitempty"` // instead of the image's
	Env     map[string]string `json:"env,omitempty"`
	// Volumes keep data over restarts and updates: "name:/path", or "name:/path:ro".
	// Their folders are under /var/lib/containers/thermo/NAME, and with
	// "name@disk:/path" on another disk, see disks.go.
	Volumes  []string `json:"volumes,omitempty"`
	MemoryMB int      `json:"memory_mb,omitempty"` // 256 if not set
	// ShmMB is the size of /dev/shm, the memory that its programs share with each
	// other. It counts towards MemoryMB. 64 if not set.
	ShmMB   int     `json:"shm_mb,omitempty"`
	CPUs    float64 `json:"cpus,omitempty"` // cores it may use, 1 if not set
	Stopped bool    `json:"stopped,omitempty"`
	// Systemd is for an image that starts systemd, like a whole small computer.
	Systemd bool `json:"systemd,omitempty"`
	// NoNewPrivs stops a program in the container from gaining more rights
	// through a setuid program in its image. Off by default, because some images
	// need setuid to work. Turn it on for an image you do not fully trust.
	NoNewPrivs bool `json:"no_new_privs,omitempty"`
}

const (
	DefaultContainerMemory = 256
	ContainerDir           = "/var/lib/containers/thermo" // the volumes
	// ContainerCalls is the list of system calls a container may use. Not in the
	// folder of the containers: there, each file ending in .json is a container.
	ContainerCalls = "/run/thermopylae/container-calls.json"
)

var (
	// A name with a registry, so that Podman never has to guess where an image comes from.
	// Never one that starts with "-", which Podman would read as an option.
	// The web interface has the same rule: imageName in web/src/lib/edit.ts.
	imageRe  = regexp.MustCompile(`^(localhost|[a-z0-9][a-z0-9-]*(\.[a-z0-9][a-z0-9-]*)+)(:[0-9]{1,5})?(/[a-z0-9]+([._-]+[a-z0-9]+)*)+(:[A-Za-z0-9_][A-Za-z0-9_.-]{0,127})?(@sha256:[0-9a-f]{64})?$`)
	envRe    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	volumeRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,62}$`)
)

// ImageName tells whether an image has its full name, with the registry.
func ImageName(s string) bool { return imageRe.MatchString(s) }

// Containers reports whether this is a network for containers.
func (n *Network) Containers() bool { return n.Kind == KindContainers }

// Gateway is the router's own address in a network.
func (n *Network) Gateway() netip.Addr { return n.Address.Addr() }

// PodmanNetwork is the name Podman knows a network for containers by.
func (n *Network) PodmanNetwork() string { return "thermo-" + n.Name }

// ContainerPort is one entry of Ports.
type ContainerPort struct {
	Protocol string // tcp or udp
	Ports    string // "80" or "8000-8100"
}

// ParseContainerPort reads "80", "80/tcp", "53/udp" or "8000-8100/tcp".
func ParseContainerPort(s string) (ContainerPort, error) {
	ports, proto, ok := strings.Cut(s, "/")
	if !ok {
		proto = "tcp"
	}
	if proto != "tcp" && proto != "udp" {
		return ContainerPort{}, fmt.Errorf("port %q: the protocol must be tcp or udp", s)
	}
	if _, _, err := PortRange(ports); err != nil {
		return ContainerPort{}, err
	}
	return ContainerPort{proto, ports}, nil
}

// Volume is one entry of Volumes.
type Volume struct {
	Name, Path string
	Disk       string // empty: the router's own
	ReadOnly   bool
}

func ParseVolume(s string) (Volume, error) {
	f := strings.Split(s, ":")
	v := Volume{}
	switch {
	case len(f) == 3 && f[2] == "ro":
		v.ReadOnly = true
	case len(f) != 2:
		return v, fmt.Errorf("volume %q must look like name:/path, name:/path:ro or name@disk:/path", s)
	}
	v.Name, v.Path = f[0], f[1]
	name, disk, other := strings.Cut(v.Name, "@")
	if other && !DiskName(disk) {
		return v, fmt.Errorf("volume %q: %q is not the name of a disk", s, disk)
	}
	v.Name, v.Disk = name, disk
	if !volumeRe.MatchString(v.Name) {
		return v, fmt.Errorf("volume %q: the name may have lower case letters, digits and . _ -", s)
	}
	if !strings.HasPrefix(v.Path, "/") || v.Path == "/" || slices.Contains(strings.Split(v.Path, "/"), "..") || strings.ContainsAny(v.Path, ",\n\x00") {
		return v, fmt.Errorf("volume %q: the path inside the container must be absolute", s)
	}
	return v, nil
}

// Container finds one by name.
func (c *Config) Container(name string) *Container {
	for i := range c.Containers {
		if c.Containers[i].Name == name {
			return &c.Containers[i]
		}
	}
	return nil
}

func (c *Config) containerDefaults() {
	for i := range c.Containers {
		x := &c.Containers[i]
		if x.MemoryMB == 0 {
			x.MemoryMB = DefaultContainerMemory
		}
		if x.CPUs == 0 {
			x.CPUs = 1
		}
	}
}

// opens tells whether other networks may reach this port of the container.
func (x *Container) opens(protocol string, port int) bool {
	return slices.ContainsFunc(x.Ports, func(s string) bool {
		p, err := ParseContainerPort(s)
		lo, hi, _ := PortRange(p.Ports)
		return err == nil && p.Protocol == protocol && lo <= port && port <= hi
	})
}

// validateContainers checks the networks for containers and the containers in them.
func (c *Config) validateContainers(nets map[string]bool) []error {
	var errs []error
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf(f, a...)) }
	for _, n := range c.Networks {
		if n.Kind != "" && n.Kind != KindContainers {
			bad("network %s: unknown kind %q", n.Name, n.Kind)
		}
		if !n.Containers() {
			continue
		}
		// Its bridge is called ct-NAME, and interface names have 15 characters at most.
		if len(n.Name) > 12 {
			bad("network %s: a network for containers has a name of 12 characters at most", n.Name)
		}
		if n.DHCP != nil || n.IPv6 != nil || n.Management {
			bad("network %s: a network for containers has no DHCP, no IPv6, and may not manage the router", n.Name)
		}
	}
	if len(c.Containers) > 64 {
		bad("at most 64 containers")
	}
	names, addrs := map[string]bool{}, map[netip.Addr]string{}
	for i, x := range c.Containers {
		what := x.Name
		if !labelRe.MatchString(x.Name) || names[x.Name] {
			bad("container %d: the name %q is not valid, or used twice", i+1, x.Name)
			what = fmt.Sprintf("container %d", i+1)
		}
		names[x.Name] = true
		if !ImageName(x.Image) {
			bad("%s: the image %q needs its full name, with the registry, for example docker.io/library/nginx:1.27", what, x.Image)
		}
		n := c.Network(x.Network)
		if n == nil || !n.Containers() {
			bad("%s: %q is not a network for containers", what, x.Network)
		} else if !x.Address.Is4() || !n.Address.Contains(x.Address) || x.Address == n.Gateway() || x.Address == n.Address.Masked().Addr() || !n.Address.Contains(x.Address.Next()) {
			bad("%s: %s is not a free address in %s", what, x.Address, n.Address.Masked())
		} else if o, dup := addrs[x.Address]; dup {
			bad("%s and %s have the same address %s", o, what, x.Address)
		}
		addrs[x.Address] = what
		for _, p := range x.Ports {
			if _, err := ParseContainerPort(p); err != nil {
				bad("%s: %w", what, err)
			}
		}
		for _, f := range x.From {
			if !nets[f] || f == x.Network {
				bad("%s: may be reached from %q, which is not another one of your networks", what, f)
			}
		}
		if len(x.From) > 0 && len(x.Ports) == 0 {
			bad("%s: name the ports that the networks in from may reach", what)
		}
		for k, v := range x.Env {
			if !envRe.MatchString(k) || strings.ContainsRune(v, 0) {
				bad("%s: the variable %q is not valid", what, k)
			}
		}
		seen := map[string]bool{}
		for _, s := range x.Volumes {
			v, err := ParseVolume(s)
			if err != nil {
				bad("%s: %w", what, err)
			} else if seen[v.Path] {
				bad("%s: two volumes at %s", what, v.Path)
			} else if v.Disk != "" && c.Disk(v.Disk) == nil {
				bad("%s: there is no disk %q", what, v.Disk)
			}
			seen[v.Path] = true
		}
		for _, a := range x.Command {
			if strings.ContainsRune(a, 0) {
				bad("%s: the command is not valid", what)
			}
		}
		if x.MemoryMB < 16 || x.MemoryMB > 262144 {
			bad("%s: the memory must be between 16 and 262144 MB", what)
		}
		if x.ShmMB < 0 || x.ShmMB > x.MemoryMB {
			bad("%s: the shared memory must be between 1 MB and its memory, %d MB", what, x.MemoryMB)
		}
		if x.CPUs < 0.05 || x.CPUs > 256 {
			bad("%s: cpus must be between 0.05 and 256", what)
		}
	}
	return errs
}

// EnvFile is where a container's variables are while it runs, for root only.
func EnvFile(name string) string { return "/run/thermopylae/containers/" + name + ".env" }

// Variables splits a container's variables into a file for Podman and those that
// a line of such a file cannot hold: they are given to Podman as its own. That
// is not for all of them, because Podman would follow some, like PATH, itself.
func (x *Container) Variables() (file string, own []string) {
	keys := make([]string, 0, len(x.Env))
	for k := range x.Env {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		// Podman reads lines of up to 64 KiB, and takes a \r off their end.
		if v := x.Env[k]; strings.ContainsAny(v, "\r\n") || len(k)+len(v) > 60000 {
			own = append(own, k+"="+v)
		} else {
			file += k + "=" + v + "\n"
		}
	}
	return file, own
}

// PodmanArgs is what `podman run` gets for a container: in its own network,
// with its own user IDs, limits, and no port of the router.
func (c *Config) PodmanArgs(x *Container, cidfile string) []string {
	n := c.Network(x.Network)
	// Systemd starts programs as many users, up to nobody (65534), and Podman's
	// guess of how many there are is too low for that.
	users, stop := "auto", 10
	if x.Systemd || c.Tunnel != nil && c.Tunnel.Container == x.Name { // cloudflared runs as user 65532
		users = "auto:size=65536"
	}
	// Databases need longer to end well.
	if x.Systemd || slices.ContainsFunc(c.Controllers, func(k Controller) bool { return k.Container == x.Name }) {
		stop = 60
	}
	a := []string{"run", "--name", x.Name, "--replace", "--rm", "--detach",
		"--cidfile=" + cidfile, "--cgroups=split", "--sdnotify=conmon",
		"--network=" + n.PodmanNetwork() + ":ip=" + x.Address.String(),
		"--dns=" + n.Gateway().String(), "--hostname=" + x.Name,
		// Root in the container is nobody on the router.
		"--userns=" + users, "--stop-timeout=" + strconv.Itoa(stop),
		"--memory=" + strconv.Itoa(x.MemoryMB) + "m", "--memory-swap=" + strconv.Itoa(x.MemoryMB) + "m",
		"--cpus=" + strconv.FormatFloat(x.CPUs, 'f', -1, 64), "--pids-limit=2048",
		"--security-opt=seccomp=" + ContainerCalls,
		"--log-driver=journald", "--pull=missing", "--label=thermopylae=1",
	}
	if x.NoNewPrivs {
		a = append(a, "--security-opt=no-new-privileges")
	}
	// Never the values: every user of the router may read a command line.
	if file, own := x.Variables(); file != "" || len(own) > 0 {
		a = append(a, "--env-file="+EnvFile(x.Name))
		for _, kv := range own {
			k, _, _ := strings.Cut(kv, "=")
			a = append(a, "--env="+k) // Podman takes the value from its own variables
		}
	}
	if x.Systemd {
		// With its own part of the control groups, and no more rights than others.
		a = append(a, "--systemd=always")
	}
	if x.ShmMB > 0 {
		a = append(a, "--shm-size="+strconv.Itoa(x.ShmMB)+"m")
	}
	for _, s := range x.Volumes {
		v, _ := ParseVolume(s) // validated
		opt := "U"             // owned by the container's own root
		if v.Disk != "" || x.Systemd {
			// Large disks have millions of files, and U changes the owner of each at
			// every start. The kernel shows them with other owners instead. Behind
			// systemd are programs of many users, who would lose what is theirs.
			opt = "idmap"
		}
		if v.ReadOnly {
			opt += ",ro"
		}
		a = append(a, fmt.Sprintf("--volume=%s:%s:%s", x.VolumeDir(v), v.Path, opt))
	}
	// After "--" nothing is an option of Podman any more.
	return append(append(a, "--", x.Image), x.Command...)
}
