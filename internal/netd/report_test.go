package netd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeviceNames(t *testing.T) {
	f := filepath.Join(t.TempDir(), "leases.csv")
	if n, err := deviceNames(f); err != nil || len(n) != 0 {
		t.Error("no leases yet:", n, err)
	}
	os.WriteFile(f, []byte("address,hwaddr,hostname,state\n10.0.10.5,02:00:00:00:00:01,anns-phone.,0\n10.0.10.6,02:00:00:00:00:02,a&#x2cb,0\n10.0"), 0o600)
	os.WriteFile(f+".2", []byte("address,hwaddr,hostname,state\n10.0.10.7,02:00:00:00:00:03,old-tv,1\n"), 0o600)
	if n, err := deviceNames(f); err != nil || strings.Join(n, "|") != "anns-phone|a,b|old-tv" {
		t.Error(n, err)
	}
	os.Remove(f)
	os.Mkdir(f, 0o700) // cannot be read, also not by root
	if _, err := deviceNames(f); err == nil {
		t.Error("names that cannot be read must stop the report")
	}
}

func TestJoinLog(t *testing.T) {
	for _, x := range [][3]string{
		{"a\nb\n", "a\nb\n", "a\nb\n"},
		{"a\nb\nc\n", "b\nc\nd\n", "a\nb\nc\nd\n"},
		{"a\nb\n", "x\ny\n", "a\nb\n(lines are left out here)\nx\ny\n"},
		{"", "x\n", "x\n"},
	} {
		if got := joinLog(x[0], x[1]); got != x[2] {
			t.Errorf("%q + %q gave %q", x[0], x[1], got)
		}
	}
}
