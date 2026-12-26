package netd

// Disks for the data of containers: which there are, making one ready, and
// mounting those of the configuration. SPDX-License-Identifier: AGPL-3.0-or-later

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/comfuzio/thermopylae-os/internal/config"
	"github.com/comfuzio/thermopylae-os/internal/rpc"
)

const (
	// DiskRun has a file with the UUID of each disk of the configuration.
	DiskRun     = runDir + "/disks"
	diskWish    = runDir + "/disk-prepare.json"
	diskResult  = runDir + "/disk-prepared"
	diskLabel   = "thermo-"
	prepareUnit = "thermo-disk-prepare.service"
	// smallestDisk leaves out card readers and the like.
	smallestDisk = 4 << 30
)

// DiskInfo is a disk in the router, whether it is used or not.
type DiskInfo struct {
	Path   string `json:"path"` // may change at a restart
	Size   int64  `json:"size"`
	Model  string `json:"model"`
	Serial string `json:"serial"`
	Bus    string `json:"bus"` // nvme, sata, usb ...
	Spins  bool   `json:"spins,omitempty"`
	// System: the router itself is on it, or something else uses it. Never touched.
	System bool `json:"system,omitempty"`
	// Name is what the configuration calls it, if it is one of its disks.
	Name string `json:"name,omitempty"`
	// Ready is the UUID of a disk that was made ready before, on this router or another.
	Ready string   `json:"ready,omitempty"`
	Label string   `json:"label,omitempty"` // the name it had then
	Holds []string `json:"holds"`           // the file systems on it, which would be lost
	Empty bool     `json:"empty"`           // no partition and no file system
	Parts []Part   `json:"parts,omitempty"`
	// Asks: it was found, and nobody said yet what to do with it.
	Asks bool `json:"asks,omitempty"`
	// Data: it looks empty, but something is written on it.
	Data bool `json:"data,omitempty"`
}

// Part is a partition.
type Part struct {
	Size  int64  `json:"size"`
	Holds string `json:"holds,omitempty"` // its file system and label
}

// DiskStatus is a disk of the configuration as it is now.
type DiskStatus struct {
	Name  string `json:"name"`
	State string `json:"state"` // ready, missing (not in the router), starting
	Size  int64  `json:"size"`
	Free  int64  `json:"free"`
}

// DiskWish asks for a disk to be erased and made ready. Serial and size must
// still be the same, so that a path that moved never hits another disk.
type DiskWish struct {
	Path   string `json:"path"`
	Serial string `json:"serial"`
	Size   int64  `json:"size"`
	Name   string `json:"name"`
	UUID   string `json:"uuid"`
	// Blank: only if nothing was ever written on it. Nobody was asked.
	Blank bool `json:"blank,omitempty"`
}

type block struct {
	Name, Path, Model, Serial, Tran, Type, FSType, UUID, Label string
	Size                                                       int64
	Rota, RO                                                   bool
	Mountpoints                                                []*string
	Children                                                   []block
}

// Disks lists the disks in the router. c may be nil.
func Disks(c *config.Config) ([]DiskInfo, error) {
	// systemd writes this where it runs in a container itself. There, the disks
	// are those of another computer, and nothing says that it uses them.
	if _, err := os.Stat("/run/systemd/container"); err == nil {
		return []DiskInfo{}, nil
	}
	out, err := exec.Command("lsblk", "--json", "--bytes", "--output", "NAME,PATH,SIZE,MODEL,SERIAL,TRAN,ROTA,RO,TYPE,FSTYPE,UUID,LABEL,MOUNTPOINTS").Output()
	if err != nil {
		return nil, fmt.Errorf("the disks cannot be read: %w", err)
	}
	return parseDisks(out, c)
}

func parseDisks(b []byte, c *config.Config) ([]DiskInfo, error) {
	var l struct{ Blockdevices []block }
	if err := json.Unmarshal(b, &l); err != nil {
		return nil, fmt.Errorf("the disks cannot be read: %w", err)
	}
	disks := []DiskInfo{}
	for _, d := range l.Blockdevices {
		if d.Type != "disk" || d.RO || d.Size < smallestDisk || strings.HasPrefix(d.Name, "zram") || strings.HasPrefix(d.Name, "nbd") {
			continue
		}
		x := DiskInfo{Path: d.Path, Size: d.Size, Model: strings.TrimSpace(d.Model), Serial: d.Serial, Bus: d.Tran, Spins: d.Rota, Holds: []string{},
			Empty: d.FSType == "" && len(d.Children) == 0}
		if name, ours := strings.CutPrefix(d.Label, diskLabel); ours && d.FSType == "btrfs" {
			x.Ready, x.Label = d.UUID, name
		}
		if c != nil && x.Ready != "" {
			for _, k := range c.Disks {
				if k.UUID == x.Ready {
					x.Name = k.Name
				}
			}
		}
		var look func(block, bool)
		look = func(b block, whole bool) {
			for _, m := range b.Mountpoints {
				if m != nil && *m != "" && !strings.HasPrefix(*m, config.DiskDir+"/") {
					x.System = true
				}
			}
			if !whole && b.Type != "part" {
				x.System = true // encryption, RAID, LVM or our own verified system on top of it
			}
			if b.FSType != "" {
				x.Holds = append(x.Holds, strings.TrimSpace(b.FSType+" "+b.Label))
			}
			if b.Type == "part" {
				x.Parts = append(x.Parts, Part{Size: b.Size, Holds: strings.TrimSpace(b.FSType + " " + b.Label)})
			}
			for _, k := range b.Children {
				look(k, false)
			}
		}
		look(d, true)
		disks = append(disks, x)
	}
	return disks, nil
}

// Disks is what the web interface chooses from.
func (d *Daemon) Disks() ([]DiskInfo, error) {
	d.mu.Lock()
	c := d.cfg
	d.mu.Unlock()
	all, err := Disks(c)
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := range all {
		if x := &all[i]; !x.System && x.Name == "" {
			s := d.seenDisk(x)
			x.Asks, x.Data = s.Asked && !s.Done, s.Data && x.Empty
		}
	}
	return all, err
}

// findDisk returns the disk of a wish, if nothing uses it.
func findDisk(all []DiskInfo, w DiskWish) (*DiskInfo, error) {
	i := slices.IndexFunc(all, func(x DiskInfo) bool { return x.Path == w.Path && x.Serial == w.Serial && x.Size == w.Size })
	switch {
	case i < 0:
		return nil, &rpc.Error{Text: "this disk is not there any more, or it is another one now", Code: 409}
	case all[i].System:
		return nil, &rpc.Error{Text: "the router uses this disk itself, so it cannot be erased", Code: 409}
	case all[i].Name != "":
		return nil, &rpc.Error{Text: fmt.Sprintf("this is your disk %s: remove it from the settings first", all[i].Name), Code: 409}
	}
	return &all[i], nil
}

// PrepareDisk erases a disk and makes it ready for the configuration, to which
// the caller adds the UUID it returns.
func (d *Daemon) PrepareDisk(w DiskWish) (*config.Disk, error) {
	if !config.DiskName(w.Name) {
		return nil, &rpc.Error{Text: "a disk's name has small letters, digits and _, and starts with a letter", Code: 400}
	}
	if !d.preparing.TryLock() {
		return nil, &rpc.Error{Text: "a disk is being erased, please wait", Code: 409}
	}
	defer d.preparing.Unlock()
	// Undoing or confirming a change could need the disk as it is.
	if p, err := d.Store.Pending(); err != nil || p != nil {
		return nil, &rpc.Error{Text: "a change is still waiting for confirmation, please confirm or undo it first", Code: 409}
	}
	all, err := d.Disks()
	if err != nil {
		return nil, err
	}
	if _, err := findDisk(all, w); err != nil {
		return nil, err
	}
	w.UUID = newUUID()
	b, _ := json.Marshal(w)
	os.Remove(diskResult)
	if _, err := writeFileMode(diskWish, b, 0o600); err != nil {
		return nil, err
	}
	defer os.Remove(diskWish)
	_, err = run("", "systemctl", "start", prepareUnit)
	if text, rerr := os.ReadFile(diskResult); rerr == nil && string(text) != w.UUID {
		return nil, errors.New(string(text))
	}
	if err != nil {
		return nil, err
	}
	if !w.Blank {
		d.news.add("info", "The disk %s was erased and is ready", w.Name)
	}
	return &config.Disk{Name: w.Name, UUID: w.UUID}, nil
}

func newUUID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// RunPrepare erases the disk that thermo-netd wrote down, for prepareUnit. It
// looks at the disk again itself.
func RunPrepare() error {
	uuid, err := prepare()
	text := uuid
	if err != nil {
		text = err.Error()
	}
	if _, werr := writeFile(diskResult, []byte(text)); werr != nil {
		return werr
	}
	return err
}

func prepare() (string, error) {
	b, err := os.ReadFile(diskWish)
	if err != nil {
		return "", err
	}
	var w DiskWish
	if err := json.Unmarshal(b, &w); err != nil {
		return "", err
	}
	all, err := Disks(nil)
	if err != nil {
		return "", err
	}
	x, err := findDisk(all, w)
	if err != nil {
		return "", err
	}
	if !config.DiskName(w.Name) || !strings.HasPrefix(x.Path, "/dev/") {
		return "", errors.New("the name of the disk is not valid")
	}
	if w.Blank {
		if new, err := blank(x.Path); err != nil || !new || !x.Empty {
			return "", fmt.Errorf("%s is not blank: %v", x.Path, err)
		}
	}
	log.Printf("erasing %s, %s %s, %d bytes", x.Path, x.Model, x.Serial, x.Size)
	parts, _ := filepath.Glob(x.Path + "*")
	slices.Reverse(parts) // partitions first, then the table
	for _, args := range [][]string{append([]string{"wipefs", "--all", "--quiet"}, ofDisk(x.Path, parts)...),
		{"mkfs.btrfs", "--quiet", "--force", "--label", diskLabel + w.Name, "--uuid", w.UUID, x.Path},
		{"udevadm", "settle", "--timeout=20"}} {
		if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
			return "", fmt.Errorf("%s: %v: %s", args[0], err, strings.TrimSpace(string(out)))
		}
	}
	return w.UUID, nil
}

// ofDisk keeps a disk and its partitions: /dev/sda, /dev/sda1, but not /dev/sdaa.
func ofDisk(disk string, paths []string) (out []string) {
	for _, p := range paths {
		rest := strings.TrimPrefix(p, disk)
		if last := disk[len(disk)-1]; last >= '0' && last <= '9' && rest != "" {
			if rest[0] != 'p' { // /dev/nvme0n1p1
				continue
			}
			rest = rest[1:]
		}
		if rest == "" && p != disk || strings.Trim(rest, "0123456789") != "" {
			continue
		}
		out = append(out, p)
	}
	return out
}

func diskUnit(name string) string { return "thermo-disk@" + name + ".service" }

// disks mounts what the configuration has. A disk that is missing is never a
// reason to undo it: only the containers that need it wait.
func disks(c *config.Config) {
	want := map[string]bool{}
	for _, k := range c.Disks {
		want[k.Name] = true
		changed, err := writeFile(DiskRun+"/"+k.Name, []byte(k.UUID))
		if err == nil {
			err = service(map[bool]string{true: "restart", false: "start"}[changed], diskUnit(k.Name))
		}
		if err != nil {
			log.Print(err)
		}
	}
	files, _ := filepath.Glob(DiskRun + "/*")
	for _, f := range files {
		if name := filepath.Base(f); !want[name] {
			if err := service("stop", diskUnit(name)); err != nil {
				log.Print(err)
			}
			os.Remove(f)
		}
	}
}

func byUUID(uuid string) string { return "/dev/disk/by-uuid/" + uuid }

// DiskMounted tells whether something is mounted for a disk. Without that, its
// folder would be in the router's memory.
func DiskMounted(name string) bool {
	var on, parent syscall.Stat_t
	return syscall.Stat(config.DiskDir+"/"+name, &on) == nil && syscall.Stat(config.DiskDir, &parent) == nil && on.Dev != parent.Dev
}

// DiskThere tells whether a disk is mounted and still in the router: not
// unplugged, and not another copy of it that was plugged in again.
func DiskThere(k *config.Disk) bool {
	if k == nil || !DiskMounted(k.Name) {
		return false
	}
	dev, err := filepath.EvalSymlinks(byUUID(k.UUID))
	b, merr := os.ReadFile("/proc/self/mountinfo")
	return err == nil && merr == nil && mountSource(string(b), config.DiskDir+"/"+k.Name) == dev
}

// mountSource is the device that is mounted on dir, "" if there is none.
func mountSource(mountinfo, dir string) (source string) {
	for l := range strings.Lines(mountinfo) {
		front, back, _ := strings.Cut(l, " - ")
		if f, b := strings.Fields(front), strings.Fields(back); len(f) > 4 && len(b) > 1 && f[4] == dir {
			source = b[1] // the last one is on top
		}
	}
	return source
}

// WatchDisks notices a disk that was unplugged while it was in use. Its
// containers stop, so that it can be mounted again when it is back.
func (d *Daemon) WatchDisks() {
	d.mu.Lock()
	c := d.cfg
	d.mu.Unlock()
	if c == nil {
		return
	}
	for i := range c.Disks {
		k := &c.Disks[i]
		if !DiskMounted(k.Name) || DiskThere(k) {
			continue
		}
		d.news.add("warning", "The disk %s is gone. The containers that need it stop until it is back", k.Name)
		var units []string
		for j := range c.Containers {
			if x := &c.Containers[j]; !x.Stopped && slices.Contains(x.DisksOf(), k.Name) {
				units = append(units, unitOf(x.Name))
			}
		}
		if len(units) > 0 {
			if _, err := run("", "systemctl", append([]string{"stop"}, units...)...); err != nil {
				log.Print(err)
			}
		}
		// It keeps trying to mount the disk, and the containers to start.
		if _, err := run("", "systemctl", append([]string{"restart", "--no-block", diskUnit(k.Name)}, units...)...); err != nil {
			log.Print(err)
		}
	}
}

// MountDisk is thermo-disk@NAME.service.
func MountDisk(name string) error {
	b, err := os.ReadFile(DiskRun + "/" + filepath.Base(name))
	if err != nil {
		return fmt.Errorf("disk %s is not in the running configuration", name)
	}
	if DiskMounted(name) {
		return nil
	}
	dir, dev := config.DiskDir+"/"+name, byUUID(string(b))
	if _, err := os.Stat(dev); err != nil {
		return fmt.Errorf("disk %s is not in this router", name)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if out, err := exec.Command("mount", "-t", "btrfs", "-o", "noatime,nosuid,nodev", dev, dir).CombinedOutput(); err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// UnmountDisk waits until its containers have stopped.
func UnmountDisk(name string) error {
	dir := config.DiskDir + "/" + filepath.Base(name)
	for i := 0; DiskMounted(name); i++ {
		args := []string{dir}
		if i >= 40 {
			args = []string{"--lazy", dir} // out of sight now, and really gone when the last file is closed
		}
		if out, err := exec.Command("umount", args...).CombinedOutput(); err != nil && i > 40 {
			return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
		} else if err != nil {
			time.Sleep(time.Second)
		}
	}
	os.Remove(dir)
	return nil
}

// diskStatus is each disk of the configuration.
func diskStatus(c *config.Config) []DiskStatus {
	var out []DiskStatus
	for i := range c.Disks {
		k := &c.Disks[i]
		x := DiskStatus{Name: k.Name, State: "ready"}
		if _, err := os.Stat(byUUID(k.UUID)); err != nil {
			x.State = "missing"
		} else if !DiskMounted(k.Name) {
			x.State = "starting"
		} else {
			var st syscall.Statfs_t
			if syscall.Statfs(config.DiskDir+"/"+k.Name, &st) == nil {
				x.Size, x.Free = int64(st.Blocks)*st.Bsize, int64(st.Bavail)*st.Bsize
			}
		}
		out = append(out, x)
	}
	return out
}
