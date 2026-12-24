package main

// Containers: the commands, and what their services run.

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/compose"
	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/graphics"
	"github.com/comfuzio/thermopylae-os/internal/load"
	"github.com/comfuzio/thermopylae-os/internal/netd"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

const (
	containerStorage = "/var/lib/containers"
	// containerDownloads is image_copy_tmp_dir in Podman's settings. Podman does
	// not make this folder itself.
	containerDownloads = containerStorage + "/downloads"
	// containerGroup is the quota group of everything that belongs to containers.
	containerGroup = "1/1"
)

func serveContainers(d *netd.Daemon, op string, decode func(any) error) (any, error) {
	var name string
	switch op {
	case "container-restart", "container-update", "container-logs":
		if err := decode(&name); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unknown operation %q", op)
	}
	if op == "container-logs" {
		return d.ContainerLogs(name)
	}
	return nil, d.ContainerAction(strings.TrimPrefix(op, "container-"), name)
}

func containerCommand(args []string) error {
	if len(args) == 0 {
		var s netd.Status
		if err := rpc.Call(rpc.Netd, "status", nil, &s, 30*time.Second); err != nil {
			return rootHint(err)
		}
		if s.Containers == nil || len(s.Containers.List) == 0 {
			fmt.Println("No containers. Add them to \"containers\" in the configuration, or on the Containers page.")
			return nil
		}
		for _, c := range s.Containers.List {
			fmt.Printf("  %-16s %-9s %5d MB  restarted %d times", c.Name, c.State, c.Memory>>20, c.Restarts)
			if u := c.Update; u != nil {
				fmt.Printf("  image %s %s", u.Result, u.Time.Local().Format("2006-01-02 15:04"))
			}
			fmt.Println()
			if c.Problem != "" {
				fmt.Println("    " + c.Problem)
			}
		}
		if g := s.Containers.Graphics; g != nil {
			fmt.Printf("Graphics chip: %s", g.State)
			if g.MHz > 0 {
				fmt.Printf(", at most %d MHz", g.MHz)
			}
			if g.Temp != nil {
				fmt.Printf(", processor %.0f °C (slower from %.0f °C, stopped from %.0f °C)", *g.Temp, g.Slow, g.Stop)
			}
			fmt.Println()
			if g.Problem != "" {
				fmt.Println("    " + g.Problem)
			}
		}
		if l := s.Containers.StorageLimit; l > 0 {
			fmt.Printf("Images and volumes may use up to %.1f GB.\n", float64(l)/(1<<30))
		} else {
			fmt.Println("Images and volumes have no size limit. Why: journalctl -u thermo-container-setup")
		}
		return nil
	}
	if len(args) != 2 {
		return errors.New("usage: thermo container restart|update|logs NAME")
	}
	verb, name := args[0], args[1]
	switch verb {
	case "logs":
		var text string
		if err := rpc.Call(rpc.Netd, "container-logs", name, &text, 30*time.Second); err != nil {
			return rootHint(err)
		}
		fmt.Print(text)
		return nil
	case "restart":
		return rootHint(rpc.Call(rpc.Netd, "container-restart", name, nil, 30*time.Second))
	case "update":
		if err := rpc.Call(rpc.Netd, "container-update", name, nil, 30*time.Second); err != nil {
			return rootHint(err)
		}
		fmt.Println("Looking for a newer image ...")
		// Wait for the unit to finish, then say how it ended.
		out, err := exec.Command("systemctl", "start", "thermo-container-update@"+name+".service").CombinedOutput()
		if b, rerr := os.ReadFile(netd.ContainerRun + "/" + name + ".update"); rerr == nil {
			var u netd.ContainerUpdate
			if json.Unmarshal(b, &u) == nil {
				fmt.Println(u.Result + ": " + u.Text)
				if u.Result == "failed" {
					return errors.New("the update failed")
				}
				return nil
			}
		}
		if err != nil {
			return fmt.Errorf("%v: %s", err, out)
		}
		return nil
	}
	return errors.New("usage: thermo container restart|update|logs NAME")
}

func readSpec(name string) (*netd.ContainerSpec, error) {
	b, err := os.ReadFile(netd.ContainerRun + "/" + name + ".json")
	if err != nil {
		return nil, fmt.Errorf("container %s is not in the running configuration", name)
	}
	var s netd.ContainerSpec
	return &s, json.Unmarshal(b, &s)
}

// containerRun becomes Podman, for thermo-container@NAME.service.
func containerRun(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: thermo container-run NAME")
	}
	s, err := readSpec(args[0])
	if err != nil {
		return err
	}
	// The folders of its volumes must exist; Podman hands them to the container's own root.
	for _, a := range s.Args {
		if v, ok := strings.CutPrefix(a, "--volume="); ok {
			dir, _, _ := strings.Cut(v, ":")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
		}
	}
	// Written new, so that it has this mode from its first byte on.
	env := config.EnvFile(args[0])
	os.Remove(env)
	if err := os.WriteFile(env, []byte(s.File), 0o600); err != nil {
		return err
	}
	podman, err := exec.LookPath("podman")
	if err != nil {
		return err
	}
	os.Remove(netd.ProblemFile(args[0]))
	if s.Graphics {
		more, err := graphicsArgs()
		if err != nil {
			os.WriteFile(netd.ProblemFile(args[0]), []byte(err.Error()+"\n"), 0o644)
			return err
		}
		s.Args = slices.Insert(s.Args, 1, more...) // after "run"
	}
	return syscall.Exec(podman, append([]string{"podman"}, s.Args...), append(os.Environ(), s.Own...))
}

// graphicsArgs loads the driver of the graphics chip, which nothing else does,
// and gives a container its render node: no card, which controls the screen.
func graphicsArgs() ([]string, error) {
	if hot, err := os.ReadFile(netd.HotFile); err == nil {
		return nil, errors.New(strings.TrimSpace(string(hot)))
	}
	if load.Temperature("") == nil {
		return nil, graphics.ErrBlind
	}
	d := graphics.Supported("")
	node := graphics.Node("", d)
	if node == "" {
		if out, err := exec.Command("modprobe", d.Module).CombinedOutput(); err != nil {
			log.Printf("modprobe %s: %v: %s", d.Module, err, out)
			return nil, graphics.ErrNone
		}
		// udev gives the node to its group.
		exec.Command("udevadm", "settle", "--timeout=10").Run()
		if node = graphics.Node("", d); node == "" {
			exec.Command("modprobe", "-r", d.Module).Run() // no use without a chip
			return nil, graphics.ErrNone
		}
	}
	fi, err := os.Stat(node)
	if err != nil {
		return nil, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st.Gid == 0 || fi.Mode().Perm() != 0o660 {
		return nil, fmt.Errorf("%s is not for the group render alone", node)
	}
	// Never at full speed, not even until the guard looks for the first time.
	if _, err := graphics.SetSpeed("", d, d.Limits.MHz); err != nil {
		return nil, err
	}
	// The group is for programs that are not root in their container.
	return []string{"--device=" + node, "--group-add=" + strconv.Itoa(int(st.Gid))}, nil
}

// containerUpdateRun downloads the image again and, if it changed, restarts the
// container with it. For thermo-container-update@NAME.service.
func containerUpdateRun(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: thermo container-update-run NAME")
	}
	name := args[0]
	result := func(r, text string) error {
		b, _ := json.Marshal(netd.ContainerUpdate{Time: time.Now().UTC().Truncate(time.Second), Result: r, Text: text})
		os.WriteFile(netd.ContainerRun+"/"+name+".update", b, 0o644)
		log.Printf("%s: %s", r, text)
		if r == "failed" {
			return errors.New(text)
		}
		return nil
	}
	s, err := readSpec(name)
	if err != nil {
		return result("failed", err.Error())
	}
	if out, err := exec.Command("podman", "pull", "--quiet", "--", s.Image).CombinedOutput(); err != nil {
		// An image that was loaded by hand has no registry to ask.
		if !strings.HasPrefix(s.Image, "localhost/") {
			return result("failed", "the registry did not give "+s.Image+": "+lastLine(string(out)))
		}
	}
	have, _ := exec.Command("podman", "container", "inspect", "--format", "{{.Image}}", "--", name).Output()
	now, err := exec.Command("podman", "image", "inspect", "--format", "{{.Id}}", "--", s.Image).Output()
	if err != nil {
		return result("failed", "the image "+s.Image+" is not here")
	}
	if strings.TrimSpace(string(have)) == strings.TrimSpace(string(now)) {
		return result("newest", s.Image+" is the newest")
	}
	if out, err := exec.Command("systemctl", "restart", "--no-block", "thermo-container@"+name+".service").CombinedOutput(); err != nil {
		return result("failed", string(out))
	}
	// The old image is not needed any more, once nothing uses it.
	go exec.Command("podman", "image", "prune", "--force").Run()
	time.Sleep(time.Second)
	return result("updated", fmt.Sprintf("%s, now %.12s", s.Image, strings.TrimPrefix(strings.TrimSpace(string(now)), "sha256:")))
}

func lastLine(s string) string {
	l := strings.Split(strings.TrimSpace(s), "\n")
	return l[len(l)-1]
}

// containerSetup prepares the router for containers: user IDs for them, and a
// size limit for their storage. Runs at every boot, also without containers:
// the limit needs an empty folder, and somebody may use Podman by hand before
// the first container is configured. Changes nothing that is already right.
func containerSetup([]string) error {
	// Root in a container is one of these IDs on the router (--userns=auto).
	for _, f := range []string{"/etc/subuid", "/etc/subgid"} {
		if err := ensureLine(f, "containers:", "containers:2147483647:2147483648"); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(netd.ContainerRun, 0o755); err != nil {
		return err
	}
	// Podman's own list of system calls, with less of ioctl.
	b, err := os.ReadFile("/usr/share/containers/seccomp.json")
	if err != nil {
		return err
	}
	if b, err = containerCalls(b); err != nil {
		return err
	}
	if err := os.WriteFile(config.ContainerCalls, b, 0o644); err != nil {
		return err
	}
	// A download that a power cut ended stays, and would count towards the limit.
	left, _ := filepath.Glob(containerDownloads + "/container_images_*")
	for _, f := range left {
		os.RemoveAll(f)
	}
	limit, why := storageLimit()
	if why != "" {
		log.Print("no size limit for containers: " + why)
	}
	os.WriteFile(netd.ContainerRun+"/storage-limit", []byte(strconv.FormatInt(limit, 10)), 0o644)
	// Podman also mounts there, as the user of the container, who must get through.
	if err := os.MkdirAll(containerDownloads, 0o711); err != nil {
		return err
	}
	return os.MkdirAll(config.ContainerDir, 0o755)
}

// containerCalls takes btrfs's own requests away from ioctl in a list of system
// calls for Podman. Anybody may make a btrfs subvolume in a folder they own, and
// may ask for it to be in no quota group; a container could then fill /var.
func containerCalls(list []byte) ([]byte, error) {
	var p map[string]any
	d := json.NewDecoder(strings.NewReader(string(list)))
	d.UseNumber()
	if err := d.Decode(&p); err != nil {
		return nil, fmt.Errorf("Podman's list of system calls: %w", err)
	}
	found := false
	rules, _ := p["syscalls"].([]any)
	for _, r := range rules {
		m, _ := r.(map[string]any)
		names, _ := m["names"].([]any)
		if i := slices.Index(names, any("ioctl")); i >= 0 {
			if args, _ := m["args"].([]any); m["action"] != "SCMP_ACT_ALLOW" || len(args) > 0 {
				return nil, errors.New("Podman's list of system calls has a rule for ioctl that is not known here")
			}
			m["names"], found = slices.Delete(names, i, i+1), true
		}
	}
	if !found {
		return nil, errors.New("Podman's list of system calls does not allow ioctl")
	}
	allow := func(op string, value, two uint64) {
		rules = append(rules, map[string]any{"names": []string{"ioctl"}, "action": "SCMP_ACT_ALLOW",
			"args": []any{map[string]any{"index": 1, "value": value, "valueTwo": two, "op": op}}})
	}
	// Bits 8 to 15 of a request say whose it is; btrfs has 0x94. "Not 0x94" is
	// written as: at least one of the eight bits is different.
	for bit := uint64(1 << 8); bit < 1<<16; bit <<= 1 {
		allow("SCMP_CMP_MASKED_EQ", bit, ^uint64(0x9400)&bit)
	}
	// These three have the same number and work on other file systems too: copies
	// that share their data (FICLONE, FICLONERANGE, FIDEDUPERANGE).
	for _, r := range []uint64{0x40049409, 0x4020940d, 0xc0189436} {
		allow("SCMP_CMP_EQ", r, 0)
	}
	p["syscalls"] = rules
	return json.Marshal(p)
}

func ensureLine(path, prefix, line string) error {
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	sc := bufio.NewScanner(strings.NewReader(string(b)))
	for sc.Scan() {
		if strings.HasPrefix(sc.Text(), prefix) {
			return nil
		}
	}
	if len(b) > 0 && b[len(b)-1] != '\n' {
		b = append(b, '\n')
	}
	return os.WriteFile(path, append(b, line+"\n"...), 0o644)
}

// storageLimit makes /var/lib/containers a btrfs subvolume with a quota of half
// of /var, so that images and volumes cannot fill the disk under the
// configuration. The limit is on a group, which the kernel also puts every new
// subvolume inside this one into. It returns the limit, or why there is none.
func storageLimit() (int64, string) {
	var st syscall.Statfs_t
	if err := syscall.Statfs("/var", &st); err != nil {
		return 0, err.Error()
	}
	if st.Type != 0x9123683e { // BTRFS_SUPER_MAGIC
		return 0, "/var is not btrfs"
	}
	half := int64(st.Blocks) * st.Bsize / 2
	ask := func(a ...string) (string, error) {
		out, err := exec.Command("btrfs", a...).CombinedOutput()
		s := strings.TrimSpace(string(out))
		if err != nil {
			err = fmt.Errorf("btrfs %s: %v: %s", strings.Join(a, " "), err, s)
		}
		return s, err
	}
	btrfs := func(a ...string) error { _, err := ask(a...); return err }
	// Simple quotas count only what is written after they are on, and cost
	// almost nothing; so they come first, before the subvolume.
	if btrfs("qgroup", "show", "/var") != nil {
		if err := btrfs("quota", "enable", "--simple", "/var"); err != nil {
			return 0, err.Error()
		}
	}
	if btrfs("subvolume", "show", containerStorage) != nil {
		if !emptyTree(containerStorage) {
			return 0, containerStorage + " already holds data, from before"
		}
		os.RemoveAll(containerStorage)
		if err := btrfs("subvolume", "create", containerStorage); err != nil {
			return 0, err.Error()
		}
	}
	id, err := ask("inspect-internal", "rootid", containerStorage)
	if err != nil {
		return 0, err.Error()
	}
	// Both fail when they are done already, so look at the result instead.
	btrfs("qgroup", "create", containerGroup, "/var")
	btrfs("qgroup", "assign", "0/"+id, containerGroup, "/var")
	if err := btrfs("qgroup", "limit", strconv.FormatInt(half, 10), containerGroup, "/var"); err != nil {
		return 0, err.Error()
	}
	groups, err := ask("qgroup", "show", "-p", "/var")
	if err != nil {
		return 0, err.Error()
	}
	if !memberOf(groups, "0/"+id, containerGroup) {
		return 0, containerStorage + " is not in its quota group"
	}
	return half, ""
}

// memberOf reads the output of btrfs qgroup show -p, with the group first and
// its parents in the column "Parent".
func memberOf(show, id, parent string) bool {
	for _, line := range strings.Split(show, "\n") {
		if f := strings.Fields(line); len(f) > 3 && f[0] == id {
			return slices.Contains(strings.Split(f[3], ","), parent)
		}
	}
	return false
}

// emptyTree is true for a missing folder, or one with nothing but empty folders.
func emptyTree(dir string) bool {
	empty := true
	filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			empty = false
			return filepath.SkipAll
		}
		return nil
	})
	return empty
}

// composeCommand prints what a compose file becomes, to put into "containers".
func composeCommand(args []string) error {
	f := flag.NewFlagSet("compose", flag.ContinueOnError)
	network := f.String("network", "", "the network for containers to use")
	if err := f.Parse(args); err != nil || f.NArg() != 1 {
		return errors.New("usage: thermo compose [-network NAME] FILE")
	}
	src, err := os.ReadFile(f.Arg(0))
	if err != nil {
		return err
	}
	n := disk.Confirmed()
	if p, _ := disk.Pending(); p != nil {
		n = p.To
	}
	c, _, err := disk.Load(n)
	if err != nil {
		return rootHint(err)
	}
	r, err := compose.Convert(src, c, *network)
	if err != nil {
		return err
	}
	for _, s := range r.Notes {
		fmt.Fprintln(os.Stderr, "note: "+s)
	}
	b, _ := json.MarshalIndent(r.Containers, "", "  ")
	fmt.Printf("%s\n", b)
	fmt.Fprintln(os.Stderr, "Add these to \"containers\" with: thermo show > c.json, then edit it and run thermo apply c.json")
	return nil
}
