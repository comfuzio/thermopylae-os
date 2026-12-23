package rpc

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

// JSON inside a message arrives byte for byte, in both directions.
func TestAsWritten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.sock")
	l, err := Listen(path)
	if err != nil {
		t.Skip("no Unix sockets here: ", err)
	}
	defer l.Close()
	var got json.RawMessage
	go Serve(l, func(_ string, decode func(any) error) (any, error) {
		err := decode(&got)
		return got, err
	})
	const want = `{"address":"<hidden:wan1-address>","name":"a & b"}`
	var back json.RawMessage
	if err := Call(path, "x", json.RawMessage(want), &back, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if string(got) != want || string(back) != want {
		t.Errorf("sent %s\nthere %s\nback %s", want, got, back)
	}
}
