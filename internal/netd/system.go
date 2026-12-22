package netd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// run executes a program and returns its output. Errors carry what it printed.
func run(stdin, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return out.Bytes(), fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(errOut.String()))
	}
	return out.Bytes(), nil
}

// script runs commands in order and stops at the first failure.
type script struct{ err error }

func (s *script) do(name string, args string, more ...string) {
	if s.err == nil {
		_, s.err = run("", name, append(strings.Fields(args), more...)...)
	}
}

type link struct {
	Name    string `json:"ifname"`
	Type    string `json:"link_type"`
	Address string `json:"address"`
	Perm    string `json:"permaddr"`
	Master  string `json:"master"`
	State   string `json:"operstate"`
	Info    struct {
		Kind string `json:"info_kind"`
	} `json:"linkinfo"`
}

// nic tells whether a link can be a port: real hardware, or the veth pairs tests use.
func (l link) nic() bool { return l.Type == "ether" && (l.Info.Kind == "" || l.Info.Kind == "veth") }

func (l link) mac() string {
	if l.Perm != "" {
		return l.Perm
	}
	return l.Address
}

func links() ([]link, error) {
	out, err := run("", "ip", "-d", "-j", "link")
	if err != nil {
		return nil, err
	}
	var l []link
	return l, json.Unmarshal(out, &l)
}

func find(ls []link, name string) *link {
	i := slices.IndexFunc(ls, func(l link) bool { return l.Name == name })
	if i < 0 {
		return nil
	}
	return &ls[i]
}

func addresses(dev string) ([]netip.Prefix, error) {
	out, err := run("", "ip", "-4", "-j", "addr", "show", "dev", dev)
	if err != nil {
		return nil, err
	}
	var l []struct {
		Info []struct {
			Local string `json:"local"`
			Bits  int    `json:"prefixlen"`
		} `json:"addr_info"`
	}
	if err := json.Unmarshal(out, &l); err != nil {
		return nil, err
	}
	var p []netip.Prefix
	for _, x := range l {
		for _, a := range x.Info {
			if ip, err := netip.ParseAddr(a.Local); err == nil {
				p = append(p, netip.PrefixFrom(ip, a.Bits))
			}
		}
	}
	return p, nil
}

func nft(rules string) error {
	_, err := run(rules, "nft", "-f", "-")
	return err
}

// service starts, restarts or stops a unit without waiting, since we may
// ourselves be part of the boot that systemd is working on.
func service(verb, unit string) error {
	_, err := run("", "systemctl", "--no-block", verb, unit)
	return err
}

// writeFile replaces a file in /run and tells whether its content changed.
func writeFile(path string, data []byte) (bool, error) { return writeFileMode(path, data, 0o644) }

// writeFileMode is writeFile for a file that not everybody may read.
func writeFileMode(path string, data []byte, mode os.FileMode) (bool, error) {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return false, os.Chmod(path, mode)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	tmp := path + ".new"
	os.Remove(tmp) // a file that is there would keep its mode
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return false, err
	}
	return true, os.Rename(tmp, path)
}
