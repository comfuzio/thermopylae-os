package speed

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestServe(t *testing.T) {
	dir := t.TempDir()
	runs, program := filepath.Join(dir, "runs"), filepath.Join(dir, "iperf3")
	// The first one fails, the second one stays.
	os.WriteFile(program, []byte("#!/bin/sh\necho \"$@\" >> "+runs+"\n[ $(wc -l < "+runs+") -ge 2 ] && exec sleep 60\nexit 1\n"), 0o755)
	ctx, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	start := time.Now()
	if err := serve(ctx, program, time.Millisecond); err != nil {
		t.Error(err)
	}
	if d := time.Since(start); d < time.Second || d > 20*time.Second {
		t.Errorf("it ended after %v", d)
	}
	if b, _ := os.ReadFile(runs); strings.Count(string(b), "-s -p 5201\n") != 2 {
		t.Errorf("%q", b)
	}
	if err := serve(context.Background(), filepath.Join(dir, "missing"), 0); err == nil {
		t.Error("there is no such program")
	}
	if w := Read(filepath.Join(dir, "missing")); !w.Until.IsZero() || w.On != nil {
		t.Error(w)
	}
}
