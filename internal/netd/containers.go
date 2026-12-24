package netd

// Containers: thermo-netd gives each network for containers a bridge and a file
// that tells Podman about it, and starts one thermo-container@NAME.service for
// each container. The firewall treats the bridge like any of your networks.

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

const (
	// ContainerRun holds what each container runs with, and Podman's network
	// files (see /usr/share/containers/containers.conf.d/50-thermopylae.conf).
	ContainerRun = runDir + "/containers"
	podmanNets   = ContainerRun + "/networks"
)

// ContainerStatus is one container as it is now.
type ContainerStatus struct {
	Name     string `json:"name"`
	State    string `json:"state"` // running, starting, stopped, failed, off
	Memory   int64  `json:"memory"`
	Restarts int    `json:"restarts"`
	Since    string `json:"since,omitempty"`
	Updating bool   `json:"updating,omitempty"`
	Problem  string `json:"problem,omitempty"` // why it cannot start on this machine
	// Update says how the last look for a newer image ended.
	Update *ContainerUpdate `json:"update,omitempty"`
}

type ContainerUpdate struct {
	Time   time.Time `json:"time"`
	Result string    `json:"result"` // updated, newest, failed
	Text   string    `json:"text,omitempty"`
}

// ContainersStatus is what the Containers page shows besides the containers.
type ContainersStatus struct {
	List []ContainerStatus `json:"list"`
	// StorageLimit is the most that images and volumes may use, in bytes; 0 when
	// there is no limit.
	StorageLimit int64 `json:"storage_limit"`
	// Graphics is missing while no container may use the graphics chip.
	Graphics *GraphicsStatus `json:"graphics,omitempty"`
}

// ContainerSpec is what thermo-container@NAME.service runs.
type ContainerSpec struct {
	Image string   `json:"image"`
	Args  []string `json:"args"` // for podman
	// The variables, see config.Container.Variables.
	File string   `json:"file,omitempty"`
	Own  []string `json:"own,omitempty"`
	// Graphics adds the render node when it starts: before that, the driver may
	// not be loaded, and the number of the node not known.
	Graphics bool `json:"graphics,omitempty"`
}

// ProblemFile says why a container cannot start on this machine.
func ProblemFile(name string) string { return ContainerRun + "/" + name + ".problem" }

func unitOf(name string) string { return "thermo-container@" + name + ".service" }

// ctMAC is the bridge's own address: otherwise it takes one of its containers',
// and changes when that one stops.
func ctMAC(dev string) string {
	id, _ := os.ReadFile("/etc/machine-id")
	h := sha256.Sum256(append([]byte(dev+" "), id...))
	return fmt.Sprintf("02:%02x:%02x:%02x:%02x:%02x", h[0], h[1], h[2], h[3], h[4])
}

// bridges creates the bridge of each network for containers, and removes the others.
func bridges(s *script, c *config.Config, ls []link) {
	for _, l := range ls {
		if strings.HasPrefix(l.Name, "ct-") && !slices.ContainsFunc(c.Networks, func(n config.Network) bool { return n.Containers() && n.Dev() == l.Name }) {
			s.do("ip", "link del", l.Name)
		}
	}
	for _, n := range c.Networks {
		if n.Containers() && find(ls, n.Dev()) == nil {
			s.do("ip", "link add", n.Dev(), "address", ctMAC(n.Dev()), "type", "bridge")
		}
	}
}

// podmanNetwork is the file Podman reads for a network for containers. The
// bridge is ours, so netavark only plugs containers in ("unmanaged"), and sets
// no firewall rules (firewall_driver = "none").
func podmanNetwork(n *config.Network) []byte {
	id := sha256.Sum256([]byte(n.PodmanNetwork()))
	b, _ := json.MarshalIndent(map[string]any{
		"name": n.PodmanNetwork(), "id": fmt.Sprintf("%x", id), "driver": "bridge", "network_interface": n.Dev(),
		"created": "2026-01-01T00:00:00Z", "ipv6_enabled": false, "internal": false, "dns_enabled": false,
		"subnets":      []map[string]string{{"subnet": n.Address.Masked().String(), "gateway": n.Gateway().String()}},
		"options":      map[string]string{"mode": "unmanaged"},
		"ipam_options": map[string]string{"driver": "host-local"},
	}, "", "  ")
	return append(b, '\n')
}

// containers starts what the configuration wants, restarts what changed, and
// stops the rest. It never waits: an image may take minutes to download.
func containers(c *config.Config) {
	want := map[string]bool{}
	for i := range c.Networks {
		if n := &c.Networks[i]; n.Containers() {
			path := podmanNets + "/" + n.PodmanNetwork() + ".json"
			want[path] = true
			if _, err := writeFile(path, podmanNetwork(n)); err != nil {
				log.Print(err)
			}
		}
	}
	files, _ := filepath.Glob(podmanNets + "/*.json")
	for _, f := range files {
		if !want[f] {
			os.Remove(f)
		}
	}
	running := map[string]bool{}
	for i := range c.Containers {
		x := &c.Containers[i]
		if x.Stopped {
			continue
		}
		running[x.Name] = true
		file, own := x.Variables()
		spec, _ := json.Marshal(ContainerSpec{Image: x.Image, Args: c.PodmanArgs(x, ContainerRun+"/"+x.Name+".cid"), File: file, Own: own, Graphics: x.Graphics})
		// Its variables may hold passwords.
		changed, err := writeFileMode(ContainerRun+"/"+x.Name+".json", spec, 0o600)
		if err != nil {
			log.Print(err)
			continue
		}
		if x.Graphics && tooHot() != "" {
			// The guard starts it when it is cool again.
			if err := service("stop", unitOf(x.Name)); err != nil {
				log.Print(err)
			}
			continue
		}
		if err := service(map[bool]string{true: "restart", false: "start"}[changed], unitOf(x.Name)); err != nil {
			log.Print(err)
		}
	}
	files, _ = filepath.Glob(ContainerRun + "/*.json")
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".json")
		if !running[name] {
			// Stopped before the file goes: its stop command needs nothing from it,
			// but a restart in between would find nothing to run.
			if err := service("stop", unitOf(name)); err != nil {
				log.Print(err)
			}
			os.Remove(f)
			os.Remove(config.EnvFile(name))
			os.Remove(ProblemFile(name))
		}
	}
}

// unitProperties asks systemd about units, by name.
func unitProperties(units []string) map[string]map[string]string {
	out, _ := run("", "systemctl", append([]string{"show", "--property=Id,ActiveState,SubState,NRestarts,ActiveEnterTimestamp", "--timestamp=utc"}, units...)...)
	return parseProperties(string(out))
}

func parseProperties(out string) map[string]map[string]string {
	props := map[string]map[string]string{}
	for _, block := range strings.Split(out, "\n\n") {
		p := map[string]string{}
		for _, line := range strings.Split(block, "\n") {
			if k, v, ok := strings.Cut(line, "="); ok {
				p[k] = v
			}
		}
		props[p["Id"]] = p
	}
	return props
}

// containerStatus asks systemd about every container in the configuration.
func containerStatus(c *config.Config) *ContainersStatus {
	s := &ContainersStatus{List: []ContainerStatus{}}
	if b, err := os.ReadFile(ContainerRun + "/storage-limit"); err == nil {
		s.StorageLimit, _ = strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	}
	if c == nil || len(c.Containers) == 0 {
		return s
	}
	var units []string
	for _, x := range c.Containers {
		units = append(units, unitOf(x.Name), "thermo-container-update@"+x.Name+".service")
	}
	props := unitProperties(units)
	for _, x := range c.Containers {
		p := props[unitOf(x.Name)]
		st := ContainerStatus{Name: x.Name, State: "stopped"}
		st.Restarts, _ = strconv.Atoi(p["NRestarts"])
		switch p["ActiveState"] {
		case "active":
			st.State = "running"
			if t, err := time.Parse("Mon 2006-01-02 15:04:05 MST", p["ActiveEnterTimestamp"]); err == nil {
				st.Since = t.UTC().Format(time.RFC3339)
			}
		case "activating", "reloading":
			st.State = "starting" // also while its image downloads
		case "failed":
			st.State = "failed"
		case "deactivating":
			st.State = "stopping"
		default:
			if p["SubState"] == "auto-restart" {
				st.State = "failed"
			}
		}
		if b, err := os.ReadFile(ProblemFile(x.Name)); err == nil && st.State != "running" {
			st.State, st.Problem = "failed", strings.TrimSpace(string(b))
		}
		if hot := tooHot(); hot != "" && x.Graphics && st.State != "running" {
			st.State, st.Problem = "stopped", hot
		}
		if x.Stopped {
			st.State, st.Problem = "off", ""
		}
		if b, err := os.ReadFile("/sys/fs/cgroup/containers.slice/" + unitOf(x.Name) + "/memory.current"); err == nil {
			st.Memory, _ = strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
		}
		u := props["thermo-container-update@"+x.Name+".service"]
		st.Updating = u["ActiveState"] == "activating" || u["ActiveState"] == "active"
		if b, err := os.ReadFile(ContainerRun + "/" + x.Name + ".update"); err == nil {
			var r ContainerUpdate
			if json.Unmarshal(b, &r) == nil {
				st.Update = &r
			}
		}
		s.List = append(s.List, st)
	}
	return s
}

// ContainerAction restarts a container or looks for a newer image of it.
func (d *Daemon) ContainerAction(op, name string) error {
	d.mu.Lock()
	c := d.cfg
	d.mu.Unlock()
	x := (*config.Container)(nil)
	if c != nil {
		x = c.Container(name)
	}
	if x == nil {
		return fmt.Errorf("there is no container %q", name)
	}
	if x.Stopped {
		return fmt.Errorf("container %s is turned off", name)
	}
	if hot := tooHot(); hot != "" && x.Graphics {
		return errors.New(hot)
	}
	switch op {
	case "restart":
		return service("restart", unitOf(name))
	case "update":
		return service("start", "thermo-container-update@"+name+".service")
	}
	return fmt.Errorf("unknown operation %q", op)
}

// ContainerLogs returns the last lines a container wrote.
func (d *Daemon) ContainerLogs(name string) (string, error) {
	d.mu.Lock()
	c := d.cfg
	d.mu.Unlock()
	if c == nil || c.Container(name) == nil {
		return "", fmt.Errorf("there is no container %q", name)
	}
	out, err := run("", "journalctl", "--unit="+unitOf(name), "--lines=200", "--output=short-iso", "--no-pager", "--quiet")
	return string(out), err
}
