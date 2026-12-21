package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Made for this test with ssh-keygen; the private half is gone.
const (
	testKey   = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMtsJPvqUnBaQcy2/0g3nH0FNgqiW9SS2mbzJwwL63Ua"
	testPrint = "SHA256:90f0PO51Oqhf0Z1p9wbXYdQGxbfVVlqsP5uhjbAgMwQ"
)

func TestFingerprint(t *testing.T) {
	if f, err := fingerprint(testKey + " me@pc"); err != nil || f != testPrint {
		t.Error(f, err)
	}
	for _, k := range []string{"", "hello", "ssh-ed25519", testKey[:40], strings.Replace(testKey, "ssh-ed25519", "ssh-rsa", 1),
		testKey + " a\nssh-ed25519 b", `command="x" ` + testKey, "ssh-ed25519 AAAA"} {
		if _, err := fingerprint(k); err == nil {
			t.Errorf("accepted: %q", k)
		}
	}
}

func TestFindKeys(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/me.keys":
			w.Write([]byte(testKey + "\r\nnot a key\ncommand=\"x\" " + testKey + "\n"))
		case "/empty.keys":
		case "/broken.keys":
			w.WriteHeader(500)
		default:
			w.WriteHeader(404)
		}
	}))
	defer s.Close()
	defer func(old string) { keyHosts["github"] = old }(keyHosts["github"])
	keyHosts["github"] = s.URL
	if k, err := findKeys("github:me"); err != nil || len(k) != 1 || k[0] != testKey+" github:me" {
		t.Error(k, err)
	}
	if k, err := findKeys(testKey); err != nil || len(k) != 1 {
		t.Error(k, err)
	}
	for in, want := range map[string]string{"github:empty": "no SSH key", "github:nobody": "knows nobody", "github:broken": "500",
		"me": "type github:NAME", "gitlab:me": "type github:NAME", "github:../x": "type github:NAME", "github:": "type github:NAME", "a b": "not an SSH"} {
		if _, err := findKeys(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", in, err)
		}
	}
	s.Close()
	if _, err := findKeys("github:me"); err == nil || !strings.Contains(err.Error(), "Is the router online?") {
		t.Error(err)
	}
}
