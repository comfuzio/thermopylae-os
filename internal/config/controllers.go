package config

import (
	"fmt"
	"net/netip"
	"slices"
)

// Controller is a program in a container that manages access points and
// switches. The router tells their devices where it is, see compile.
type Controller struct {
	Kind      string `json:"kind"` // see ControllerKinds
	Container string `json:"container"`
	// Networks have the devices it manages.
	Networks []string `json:"networks"`
}

// ControllerKind is what the router knows about one of them.
type ControllerKind struct {
	Name, Title string
	// Port is where devices report, over TCP.
	Port int
	// Systemd: its image cannot run without it.
	Systemd bool
}

const (
	UniFi = "unifi"
	Omada = "omada"
)

// ControllerKinds has them all. The images and the other settings of their
// containers are in web/src/lib/controllers.ts.
var ControllerKinds = []ControllerKind{
	{Name: UniFi, Title: "UniFi", Port: 8080, Systemd: true},
	{Name: Omada, Title: "Omada", Port: 29814},
}

// Controller finds the one of a kind.
func (c *Config) Controller(kind string) *Controller {
	for i := range c.Controllers {
		if c.Controllers[i].Kind == kind {
			return &c.Controllers[i]
		}
	}
	return nil
}

func (c *Config) validateControllers() (errs []error) {
	seen := map[string]bool{}
	for _, k := range c.Controllers {
		bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf("controller "+k.Kind+": "+f, a...)) }
		i := slices.IndexFunc(ControllerKinds, func(x ControllerKind) bool { return x.Name == k.Kind })
		if i < 0 || seen[k.Kind] {
			errs = append(errs, fmt.Errorf("there is no kind of controller %q, or it is there twice", k.Kind))
			continue
		}
		seen[k.Kind] = true
		kind := ControllerKinds[i]
		if len(k.Networks) == 0 {
			bad("choose at least one network")
		}
		x := c.Container(k.Container)
		if x == nil {
			bad("there is no container %q", k.Container)
			continue
		}
		if !x.opens("tcp", kind.Port) {
			bad("the container %s must have port %d in ports: devices report there", x.Name, kind.Port)
		}
		if kind.Systemd && !x.Systemd {
			bad("the container %s needs systemd", x.Name)
		}
		// It tells its devices this address, and they would look for it in vain.
		if a, err := netip.ParseAddr(x.Env["UOS_SYSTEM_IP"]); k.Kind == UniFi && err == nil && a != x.Address {
			bad("the variable UOS_SYSTEM_IP is %s, but the container %s has the address %s", a, x.Name, x.Address)
		}
		for i, n := range k.Networks {
			net := c.Network(n)
			switch {
			case net == nil || slices.Contains(k.Networks[:i], n):
				bad("network %q does not exist, or is there twice", n)
			case net.Containers():
				bad("%s is a network for containers: no access points are there", n)
			case !slices.Contains(x.From, n):
				bad("the container %s cannot be reached from %s: add it to its from", x.Name, n)
			}
		}
	}
	return errs
}
