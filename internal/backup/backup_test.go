package backup

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestSealAndOpen(t *testing.T) {
	config := []byte(`{"version": 1, "wans": [{"password": "secret"}]}`)
	h := Header{Made: time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC), Router: "gate", System: "0.1.1", Gen: 7}
	f, err := Seal(config, "correct-horse-42", h)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(f, []byte("secret")) {
		t.Fatal("the secrets are in the file as they are")
	}
	got, h2, err := Open(f, "correct-horse-42")
	if err != nil || !bytes.Equal(got, config) || h2.Router != "gate" || h2.Gen != 7 || h2.System != "0.1.1" {
		t.Fatalf("%s %+v %v", got, h2, err)
	}
	if _, _, err := Open(f, "correct-horse-43"); !errors.Is(err, ErrPassword) {
		t.Errorf("wrong password: %v", err)
	}
	// What the file says about itself cannot be changed.
	var m map[string]any
	json.Unmarshal(f, &m)
	m["router"] = "other"
	changed, _ := json.Marshal(m)
	if _, _, err := Open(changed, "correct-horse-42"); !errors.Is(err, ErrPassword) {
		t.Errorf("a changed header: %v", err)
	}
	m["router"], m["iterations"] = "gate", 1000
	weak, _ := json.Marshal(m)
	if _, _, err := Open(weak, "correct-horse-42"); !errors.Is(err, ErrFormat) {
		t.Errorf("too few iterations must be refused: %v", err)
	}
	if _, err := Seal(config, "short", h); err == nil || !strings.Contains(err.Error(), "at least 10") {
		t.Errorf("short password: %v", err)
	}
	for _, x := range []string{"", "{}", `{"kind": "something"}`, "not json"} {
		if _, err := Read([]byte(x)); !errors.Is(err, ErrFormat) {
			t.Errorf("%q: %v", x, err)
		}
	}
	m["iterations"], m["version"] = 600000, 2
	newer, _ := json.Marshal(m)
	if _, err := Read(newer); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Errorf("a newer file: %v", err)
	}
	a, _ := Seal(config, "correct-horse-42", h)
	if bytes.Equal(a, f) {
		t.Error("every file needs its own salt and nonce")
	}
}
