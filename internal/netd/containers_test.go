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
