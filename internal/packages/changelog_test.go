package packages

import (
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

func TestChangelog(t *testing.T) {
	all := Changelog("== 0.10.0 ==\nA big one.\nReally.\n\nNew:\n- It cooks,\n  and it cleans.\n- <b>It</b> sings.\n\nFixed:\n- The door.\n\n== 0.9.0 ==\n- Old: things.\n", "")
	want := []Release{
		{"0.10.0", "A big one.\nReally.", []Group{{"new", []string{"It cooks, and it cleans.", "<b>It</b> sings."}}, {"fixed", []string{"The door."}}}},
		{"0.9.0", "", []Group{{"", []string{"Old: things."}}}},
	}
	if !reflect.DeepEqual(all, want) {
		t.Errorf("got %+v", all)
	}
	if n := NewerThan(all, "0.9.0"); len(n) != 1 || n[0].Version != "0.10.0" {
		t.Errorf("newer than 0.9.0: %+v", n)
	}
	if n := NewerThan(all, "0.10.0"); n == nil || len(n) != 0 {
		t.Errorf("newer than itself: %+v", n)
	}
	// Notes as they were before, without the name of a version.
	if a := Changelog("- One.\n- Two.", "0.2.0"); len(a) != 1 || a[0].Version != "0.2.0" || len(a[0].Groups[0].Items) != 2 {
		t.Errorf("old notes: %+v", a)
	}
	if a := Changelog("", "0.2.0"); a == nil || len(a) != 0 {
		t.Errorf("no notes: %+v", a)
	}
}

// What the build writes is what the router reads.
func TestBuildChangelog(t *testing.T) {
	dir := t.TempDir()
	write := func(version, text string) {
		t.Helper()
		if out, err := exec.Command("bash", "-c", `printf %s "$2" > "$1"`, "-", dir+"/"+version+".txt", text).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	build := func(version string) (string, error) {
		c := exec.Command("bash", "-c", `cd ../../ && NOTES=$(realpath --relative-to=. "$1") build/changelog "$2"`, "-", dir, version)
		b, err := c.CombinedOutput()
		return string(b), err
	}
	versions := func(text string) (v []string) {
		for _, r := range Changelog(text, "") {
			v = append(v, r.Version)
		}
		return v
	}
	write("0.2.0", "- Two.")
	write("0.9.0", "New:\n- Nine.\n")
	write("0.10.0", "Fixed:\n- Ten.\n")
	for version, want := range map[string]string{"0.10.0": "0.10.0 0.9.0 0.2.0", "0.9.0": "0.9.0 0.2.0", "0.9.1": "0.9.1 0.9.0 0.2.0"} {
		if text, err := build(version); err != nil || strings.Join(versions(text), " ") != want {
			t.Errorf("%s: %v %s", version, err, text)
		}
	}
	write("0.11.0", "Bugfixes:\n- One.\n")
	if text, err := build("0.11.0"); err == nil || !strings.Contains(text, "not: Bugfixes:") {
		t.Errorf("an unknown heading: %v %s", err, text)
	}
	// The oldest go first when it is too long, and what is new must fit.
	write("0.9.0", "- "+strings.Repeat("x", 60<<10))
	write("0.8.0", "- "+strings.Repeat("y", 10<<10))
	if text, err := build("0.10.0"); err != nil || strings.Join(versions(text), " ") != "0.10.0 0.9.0" || len(text) > maxNotes {
		t.Errorf("too long: %v %v, %d bytes", err, versions(text), len(text))
	}
	write("0.12.0", "- "+strings.Repeat("x", 65<<10))
	if _, err := build("0.12.0"); err == nil {
		t.Error("notes over 64 KiB were taken")
	}
}
