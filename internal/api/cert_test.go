package api

import (
	"bytes"
	"crypto/tls"
	"net"
	"os"
	"path/filepath"
	"testing"
)

type from struct{ net.Conn }

func (from) LocalAddr() net.Addr { return &net.TCPAddr{IP: net.IPv4(10, 0, 10, 1), Port: 443} }

// Without room for the certificate, as on a full disk, the interface opens all
// the same, and the certificate is stored as soon as that works.
func TestCertificateWithoutRoom(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "later")
	c := &Certificates{Dir: dir}
	get := func(c *Certificates) []byte {
		x, err := c.Get(&tls.ClientHelloInfo{Conn: from{}})
		if err != nil {
			t.Fatal(err)
		}
		return x.Certificate[0]
	}
	first := get(c)
	if !bytes.Equal(first, get(c)) {
		t.Error("another certificate for each connection")
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, get(c)) || c.unsaved != nil {
		t.Error("not stored when there was room again")
	}
	if !bytes.Equal(first, get(&Certificates{Dir: dir})) {
		t.Error("another certificate after a restart")
	}
}
