package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// /etc is an overlay: the image's version below, your changes in upperdir.
// See image/mkosi.extra/etc/fstab.
const (
	etcUpper = "/var/lib/thermopylae/etc/upper"
	// Paths to reset at the next start. image/initrd removes them from the
	// upper layer before /etc is put together: changing a layer while it is
	// mounted is undefined behaviour.
	etcResetList = "/var/lib/thermopylae/etc/reset"
)

func etc(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: thermo etc diff [PATH] | thermo etc reset PATH...")
	}
	switch args[0] {
	case "diff":
		if len(args) == 2 {
			return etcDiffFile(args[1])
		}
		if len(args) > 2 {
			return errors.New("usage: thermo etc diff [PATH]")
		}
		return etcDiff()
	case "reset":
		if len(args) < 2 {
			return errors.New("usage: thermo etc reset PATH...")
		}
		return etcReset(args[1:])
	}
	return fmt.Errorf("unknown: thermo etc %s", args[0])
}

// withImageEtc shows the image's /etc, without your changes, to f. A bind
// mount of / that leaves out the mounts on top of it, /etc included.
func withImageEtc(f func(image string) error) error {
	dir, err := os.MkdirTemp("/run", "thermo-etc-")
	if err != nil {
		return err
	}
	defer os.Remove(dir)
	if err := syscall.Mount("/", dir, "", syscall.MS_BIND, ""); err != nil {
		return fmt.Errorf("cannot look at the image's /etc (are you root?): %w", err)
	}
	defer syscall.Unmount(dir, syscall.MNT_DETACH)
	return f(filepath.Join(dir, "etc"))
}

// Change is one difference between /etc and the image's version of it.
type Change struct {
	Path string // /etc/...
	Kind string // added, changed, deleted, replaced
}

// etcChanges compares your layer with the image.
func etcChanges(upper, image string) ([]Change, error) {
	var out []Change
	err := filepath.WalkDir(upper, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == upper {
			return err
		}
		rel, _ := filepath.Rel(upper, p)
		path := "/etc/" + filepath.ToSlash(rel)
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		below, belowErr := os.Lstat(filepath.Join(image, rel))
		exists := belowErr == nil
		switch {
		case whiteout(info):
			if exists {
				out = append(out, Change{path, "deleted"})
			}
		case info.IsDir():
			if opaque(p) && exists {
				out = append(out, Change{path, "replaced"})
				return fs.SkipDir
			}
			if !exists {
				out = append(out, Change{path, "added"})
				return fs.SkipDir
			}
		case !exists:
			out = append(out, Change{path, "added"})
		case !same(p, info, filepath.Join(image, rel), below):
			out = append(out, Change{path, "changed"})
		}
		return nil
	})
	return out, err
}

// whiteout is how overlayfs marks a deleted file: a character device 0:0.
func whiteout(i fs.FileInfo) bool {
	st, ok := i.Sys().(*syscall.Stat_t)
	return ok && i.Mode()&fs.ModeCharDevice != 0 && st.Rdev == 0
}

// opaque is a directory that hides the image's version entirely.
func opaque(p string) bool {
	buf := make([]byte, 8)
	n, err := syscall.Getxattr(p, "trusted.overlay.opaque", buf)
	return err == nil && n > 0 && buf[0] == 'y'
}

// same tells whether a file was only copied up, for example for its time
// stamp, but is what the image has.
func same(a string, ai fs.FileInfo, b string, bi fs.FileInfo) bool {
	if ai.Mode() != bi.Mode() {
		return false
	}
	as, aok := ai.Sys().(*syscall.Stat_t)
	bs, bok := bi.Sys().(*syscall.Stat_t)
	if aok && bok && (as.Uid != bs.Uid || as.Gid != bs.Gid) {
		return false
	}
	switch {
	case ai.Mode()&fs.ModeSymlink != 0:
		x, _ := os.Readlink(a)
		y, _ := os.Readlink(b)
		return x == y
	case ai.Mode().IsRegular():
		x, err1 := os.ReadFile(a)
		y, err2 := os.ReadFile(b)
		return err1 == nil && err2 == nil && bytes.Equal(x, y)
	}
	return true
}

func etcDiff() error {
	pending := pendingResets()
	return withImageEtc(func(image string) error {
		changes, err := etcChanges(etcUpper, image)
		if err != nil {
			return err
		}
		if len(changes) == 0 && len(pending) == 0 {
			fmt.Println("/etc is as the image has it.")
			return nil
		}
		for _, c := range changes {
			note := ""
			if slices.Contains(pending, c.Path) {
				note = "  (reset at the next start)"
			}
			fmt.Printf("%-9s %s%s\n", c.Kind, c.Path, note)
		}
		return nil
	})
}

// etcDiffFile shows how a file differs from the image's version.
func etcDiffFile(arg string) error {
	path, err := etcPath(arg)
	if err != nil {
		return err
	}
	return withImageEtc(func(image string) error {
		old, errOld := os.ReadFile(filepath.Join(image, strings.TrimPrefix(path, "/etc/")))
		now, errNow := os.ReadFile(path)
		switch {
		case errOld != nil && errNow != nil:
			return fmt.Errorf("%s is neither in /etc nor in the image", path)
		case errOld != nil:
			fmt.Printf("%s is not in the image: you added it.\n", path)
		case errNow != nil:
			fmt.Printf("%s is in the image, but you deleted it.\n", path)
		case bytes.Equal(old, now):
			fmt.Printf("%s has the image's content.\n", path)
		default:
			fmt.Printf("--- %s (image)\n+++ %s\n", path, path)
			for _, l := range lineDiff(lines(old), lines(now)) {
				fmt.Println(l)
			}
		}
		return nil
	})
}

func lines(b []byte) []string {
	s := strings.TrimSuffix(string(b), "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// lineDiff marks lines that only one side has, by their longest common
// subsequence: enough for configuration files, and the image may have no diff.
func lineDiff(a, b []string) []string {
	n, m := len(a), len(b)
	lcs := make([][]int, n+1)
	for i := range lcs {
		lcs[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var out []string
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && a[i] == b[j]:
			out = append(out, " "+a[i])
			i, j = i+1, j+1
		case i < n && (j == m || lcs[i+1][j] >= lcs[i][j+1]):
			out = append(out, "-"+a[i])
			i++
		default:
			out = append(out, "+"+b[j])
			j++
		}
	}
	return out
}

// etcPath accepts only a path inside /etc, as written or relative to it.
func etcPath(arg string) (string, error) {
	p := arg
	if !strings.HasPrefix(p, "/") {
		p = "/etc/" + p
	}
	clean := filepath.Clean(p)
	if clean != strings.TrimSuffix(p, "/") || !strings.HasPrefix(clean, "/etc/") {
		return "", fmt.Errorf("%s is not a path inside /etc", arg)
	}
	return clean, nil
}

func pendingResets() []string {
	b, _ := os.ReadFile(etcResetList)
	return lines(b)
}

// etcReset asks for files or directories to be reset at the next start.
func etcReset(args []string) error {
	pending := pendingResets()
	var add []string
	for _, a := range args {
		p, err := etcPath(a)
		if err != nil {
			return err
		}
		if _, err := os.Lstat(filepath.Join(etcUpper, strings.TrimPrefix(p, "/etc/"))); err != nil {
			return fmt.Errorf("%s is as the image has it: nothing to reset", p)
		}
		if !slices.Contains(pending, p) && !slices.Contains(add, p) {
			add = append(add, p)
		}
	}
	if len(add) > 0 {
		f, err := os.OpenFile(etcResetList, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		for _, p := range add {
			fmt.Fprintln(f, p)
		}
		if err := f.Close(); err != nil {
			return err
		}
	}
	for _, p := range args {
		q, _ := etcPath(p)
		fmt.Printf("%s will have the image's version after the next start.\n", q)
	}
	fmt.Println("Restart the router to do it now: systemctl reboot")
	return nil
}
