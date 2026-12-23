package capture

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// The files Read opens come from thermo-capture, a less trusted service. A pipe
// in place of a file must not make thermo-netd wait for good, a huge file must
// not take its memory, and a link must not reach another file.
func TestReadIsSafe(t *testing.T) {
	dir := t.TempDir()
	at := func(n string) string { return filepath.Join(dir, n) }
	var v map[string]any

	fifo := at("pipe.json")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip("no mkfifo: " + err.Error())
	}
	done := make(chan bool, 1)
	go func() { done <- Read(fifo, &v) }()
	select {
	case ok := <-done:
		if ok {
			t.Error("a pipe was accepted as a file")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Read hung on a pipe")
	}

	huge := at("huge.json")
	if f, err := os.Create(huge); err == nil {
		f.Truncate(8 << 20)
		f.Close()
	}
	if Read(huge, &v) {
		t.Error("a huge file was read")
	}

	os.WriteFile(at("real.json"), []byte(`{"id":"x"}`), 0o600)
	os.Symlink(at("real.json"), at("link.json"))
	if Read(at("link.json"), &v) {
		t.Error("a link was followed")
	}

	if !Read(at("real.json"), &v) || v["id"] != "x" {
		t.Error("a normal file was refused")
	}
}
