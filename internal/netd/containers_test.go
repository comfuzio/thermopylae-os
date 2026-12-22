package netd

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/config"
)

// An "ip" that writes down its words, one per line, shows what the real one would get.
func TestBridgeCommands(t *testing.T) {
	if os.PathSeparator != '/' {
		t.Skip("needs a shell")
	}
	dir := t.TempDir()
	said := filepath.Join(dir, "said")
	if err := os.WriteFile(filepath.Join(dir, "ip"), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" . >> "+said+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	c := &config.Config{Networks: []config.Network{{Name: "lan", VLAN: 10}, {Name: "apps", Kind: "containers"}, {Name: "there", Kind: "containers"}}}
	s := new(script)
	bridges(s, c, []link{{Name: "ct-there"}, {Name: "ct-old"}, {Name: "br0"}})
	if s.err != nil {
		t.Fatal(s.err)
	}
	b, _ := os.ReadFile(said)
	got := regexp.MustCompile(`02(:[0-9a-f]{2}){5}`).ReplaceAllString(string(b), "MAC")
	want := strings.ReplaceAll("link del ct-old . link add ct-apps address MAC type bridge . ", " ", "\n")
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// What a container runs with holds its variables, so only root may read it.
func TestSecretFiles(t *testing.T) {
	if os.PathSeparator != '/' {
		t.Skip("needs file modes")
	}
	path := filepath.Join(t.TempDir(), "db.json")
	mode := func() os.FileMode {
		i, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return i.Mode().Perm()
	}
	for i, x := range []struct {
		before  string
		data    string
		changed bool
	}{{"", "a", true}, {"a", "a", false}, {"a", "b", true}} { // new; from an older version; changed
		if x.before != "" {
			os.WriteFile(path, []byte(x.before), 0o644)
			os.Chmod(path, 0o644)
			os.WriteFile(path+".new", nil, 0o644)
		}
		changed, err := writeFileMode(path, []byte(x.data), 0o600)
		if err != nil || changed != x.changed || mode() != 0o600 {
			t.Errorf("%d: %v %v %o", i, changed, err, mode())
		}
	}
	src, _ := os.ReadFile("containers.go")
	if !strings.Contains(string(src), `writeFileMode(ContainerRun+"/"+x.Name+".json", spec, 0o600)`) {
		t.Error("a container's file is not written with mode 0600")
	}
}
