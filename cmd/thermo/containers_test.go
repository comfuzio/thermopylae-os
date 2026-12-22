package main

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

const calls = `{"defaultAction": "SCMP_ACT_ERRNO", "defaultErrnoRet": 38, "syscalls": [
  {"names": ["io_submit", "ioctl", "ipc"], "action": "SCMP_ACT_ALLOW", "args": [], "includes": {}},
  {"names": ["clone"], "action": "SCMP_ACT_ALLOW", "args": [{"index": 0, "value": 2114060288, "valueTwo": 0, "op": "SCMP_CMP_MASKED_EQ"}]}]}`

// allowed does what the kernel does with the rules for ioctl.
func allowed(t *testing.T, list []byte, request uint64) bool {
	t.Helper()
	var p struct {
		Syscalls []struct {
			Names  []string
			Action string
			Args   []struct {
				Index           int
				Value, ValueTwo uint64
				Op              string
			}
		}
	}
	if err := json.Unmarshal(list, &p); err != nil {
		t.Fatal(err)
	}
	for _, r := range p.Syscalls {
		if !slices.Contains(r.Names, "ioctl") || r.Action != "SCMP_ACT_ALLOW" {
			continue
		}
		if len(r.Args) == 0 {
			return true
		}
		if a := r.Args[0]; a.Index == 1 && (a.Op == "SCMP_CMP_EQ" && request == a.Value || a.Op == "SCMP_CMP_MASKED_EQ" && request&a.Value == a.ValueTwo) {
			return true
		}
	}
	return false
}

func TestContainerCalls(t *testing.T) {
	list, err := containerCalls([]byte(calls))
	if err != nil {
		t.Fatal(err)
	}
	for name, x := range map[string]struct {
		request uint64
		want    bool
	}{
		"terminal size":                   {0x5413, true},
		"interface address":               {0x8915, true},
		"file flags":                      {0x80086601, true},
		"copy that shares":                {0x40049409, true},
		"subvolume":                       {0x5000940e, false},
		"subvolume, second form":          {0x50009418, false},
		"snapshot":                        {0x50009401, false},
		"snapshot, second form":           {0x50009417, false},
		"upper half, which Linux ignores": {0xffffffff50009418, false},
	} {
		if got := allowed(t, list, x.request); got != x.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	for _, s := range []string{`"io_submit"`, `"clone"`, `"defaultErrnoRet":38`, "2114060288"} {
		if !strings.Contains(string(list), s) {
			t.Errorf("%s is lost", s)
		}
	}
	for _, s := range []string{"{", "{}", strings.Replace(calls, `"ioctl", `, "", 1), strings.Replace(calls, `"args": [],`, `"args": [{"index": 1}],`, 1)} {
		if _, err := containerCalls([]byte(s)); err == nil {
			t.Errorf("accepted: %s", s)
		}
	}
}

func TestMemberOf(t *testing.T) {
	show := `Qgroupid    Referenced    Exclusive Parent   Path
--------    ----------    --------- ------   ----
0/5           32.93MiB     32.93MiB -        <toplevel>
0/256            0.00B        0.00B 1/1      lib/containers
0/257            0.00B        0.00B 1/2,1/1  lib/containers/x
1/1              0.00B        0.00B -        <0 member qgroups>`
	for id, want := range map[string]bool{"0/256": true, "0/257": true, "0/5": false, "0/25": false} {
		if memberOf(show, id, "1/1") != want {
			t.Errorf("%s: not %v", id, want)
		}
	}
}

// Downloads go into the storage, where the limit is.
func TestDownloadsCount(t *testing.T) {
	b, err := os.ReadFile("../../image/mkosi.extra/usr/share/containers/containers.conf.d/50-thermopylae.conf")
	if err != nil {
		t.Fatal(err)
	}
	if _, engine, _ := strings.Cut(string(b), "\n[engine]\n"); !strings.Contains(engine, "image_copy_tmp_dir = \""+containerDownloads+"\"") || !strings.HasPrefix(containerDownloads, containerStorage+"/") {
		t.Error("images are downloaded outside the storage")
	}
}
