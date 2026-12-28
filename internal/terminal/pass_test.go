package terminal

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPass(t *testing.T) {
	d := t.TempDir()
	p := Passes{Key: filepath.Join(d, "key"), Shadow: filepath.Join(d, "shadow")}
	shadow := func(s string) {
		if err := os.WriteFile(p.Shadow, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	shadow("root:*:1::::::\nadmin:$y$one:1::::::\nother:$y$one:1::::::\n")
	if _, err := p.New("admin", time.Hour); err == nil {
		t.Error("a pass without a key")
	}
	if err := p.NewKey(); err != nil {
		t.Fatal(err)
	}
	pass, err := p.New("admin", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.NewKey(); err != nil { // netd starts again
		t.Fatal(err)
	}
	if err := p.Check("admin", pass); err != nil {
		t.Error(err)
	}
	if i, err := os.Stat(p.Key); err != nil || i.Mode().Perm() != 0o600 {
		t.Error("others can read the key", i.Mode(), err)
	}
	old, _ := p.New("admin", -time.Second)
	at, code, _ := strings.Cut(pass, ".")
	for name, c := range map[string][2]string{
		"somebody else": {"other", pass}, "nobody": {"nobody", pass}, "no name": {"", pass},
		"too old": {"admin", old}, "longer": {"admin", "9" + at + "." + code},
		"empty": {"admin", ""}, "no code": {"admin", at + "."}, "nonsense": {"admin", "x.y"}, "changed": {"admin", at + ".A" + code[1:] + "A"},
	} {
		if p.Check(c[0], c[1]) == nil {
			t.Errorf("%s: the pass is accepted", name)
		}
	}
	shadow("admin:$y$two:1::::::\n")
	if p.Check("admin", pass) == nil {
		t.Error("the pass is still good after a new password")
	}
	shadow("admin:$y$one:1::::::\n")
	os.Remove(p.Key)
	if err := p.NewKey(); err != nil {
		t.Fatal(err)
	}
	if p.Check("admin", pass) == nil {
		t.Error("the pass is still good after a restart of the router")
	}
	if _, err := p.New("nobody", time.Hour); err == nil {
		t.Error("a pass for somebody who does not exist")
	}
}
