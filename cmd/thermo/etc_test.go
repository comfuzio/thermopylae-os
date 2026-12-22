package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func TestEtcPath(t *testing.T) {
	for in, want := range map[string]string{
		"/etc/ssh/sshd_config": "/etc/ssh/sshd_config",
		"ssh/sshd_config":      "/etc/ssh/sshd_config",
		"/etc/ssh/":            "/etc/ssh",
		"/etc":                 "",
		"/etc/../var/x":        "",
		"/var/lib/x":           "",
		"../var":               "",
		"/etc/./x":             "",
		"/etc//x":              "",
	} {
		got, err := etcPath(in)
		if (want == "") != (err != nil) || got != want {
			t.Errorf("%q: got %q %v, want %q", in, got, err, want)
		}
	}
}

func TestLineDiff(t *testing.T) {
	got := strings.Join(lineDiff([]string{"a", "b", "c"}, []string{"a", "x", "c", "d"}), "|")
	if got != " a|-b|+x| c|+d" {
		t.Error(got)
	}
}

func TestEtcChanges(t *testing.T) {
	upper, image := t.TempDir(), t.TempDir()
	write := func(dir, name, text string) {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(image, "hostname", "router\n")
	write(upper, "hostname", "router\n") // only copied up: not a change
	write(image, "ssh/sshd_config", "PermitRootLogin no\n")
	write(upper, "ssh/sshd_config", "PermitRootLogin yes\n")
	write(upper, "mine.conf", "x\n")
	write(upper, "newdir/a.conf", "x\n")
	write(image, "docker/daemon.json", "{}\n")
	write(image, "issue", "hello\n")
	write(image, "cron.d/a", "x\n")
	// A whiteout and an opaque directory, as overlayfs makes them, if allowed here.
	whiteouts := syscall.Mknod(filepath.Join(upper, "issue"), syscall.S_IFCHR, 0) == nil
	os.Mkdir(filepath.Join(upper, "cron.d"), 0o755)
	opaques := syscall.Setxattr(filepath.Join(upper, "cron.d"), "trusted.overlay.opaque", []byte("y"), 0) == nil
	changes, err := etcChanges(upper, image)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range changes {
		got = append(got, c.Kind+" "+c.Path)
	}
	want := []string{"added /etc/mine.conf", "added /etc/newdir", "changed /etc/ssh/sshd_config"}
	if whiteouts {
		want = append(want, "deleted /etc/issue")
	} else {
		t.Log("whiteouts are not tested: mknod is not allowed here")
	}
	if opaques {
		want = append(want, "replaced /etc/cron.d")
	} else {
		t.Log("opaque directories are not tested: trusted.* attributes need CAP_SYS_ADMIN")
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
}
