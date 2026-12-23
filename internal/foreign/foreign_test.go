package foreign

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestReadJSON(t *testing.T) {
	dir := t.TempDir()
	at := func(n string) string { return filepath.Join(dir, n) }
	os.WriteFile(at("good"), []byte(`{"a":1}`), 0o600)
	os.Symlink(at("good"), at("link"))
	os.WriteFile(at("huge"), []byte(`{"a":2}`), 0o600)
	os.Truncate(at("huge"), 3<<30) // costs no disk
	syscall.Mkfifo(at("pipe"), 0o600)
	os.Mkdir(at("dir"), 0o700)

	done := make(chan bool)
	go func() {
		defer close(done)
		var v struct{ A int }
		if !ReadJSON(at("good"), &v) || v.A != 1 {
			t.Error("a normal file", v)
		}
		for _, n := range []string{"link", "huge", "pipe", "dir", "missing"} {
			if ReadJSON(at(n), &v) || v.A != 1 {
				t.Errorf("%s was read: %+v", n, v)
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the reader hangs")
	}
}
