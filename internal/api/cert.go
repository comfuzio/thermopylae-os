package api

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"log"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Browsers refuse certificates that are valid for longer than 825 days.
const (
	lifetime = 820 * 24 * time.Hour
	renewal  = 30 * 24 * time.Hour
)

// Certificates makes this router's own certificate when someone first
// connects, because only then its address is known for sure. It stays the same
// until shortly before it expires: each new one means a new browser warning.
type Certificates struct {
	Dir string

	mu   sync.Mutex
	cert *tls.Certificate
	self *tls.Certificate // for our own health check, never stored
	// The certificate in use, while it could not be stored.
	unsaved []byte
}

func (c *Certificates) Get(h *tls.ClientHelloInfo) (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, _ := h.Conn.LocalAddr().(*net.TCPAddr)
	if a == nil || a.IP.IsLoopback() {
		if c.self == nil {
			var err error
			if c.self, _, err = issue(net.IPv4(127, 0, 0, 1)); err != nil {
				return nil, err
			}
		}
		return c.self, nil
	}
	if c.cert == nil {
		if x, err := tls.LoadX509KeyPair(c.file(), c.file()); err == nil {
			c.cert = &x
		}
	}
	if c.cert == nil || time.Until(c.cert.Leaf.NotAfter) < renewal {
		x, data, err := issue(a.IP)
		if err != nil {
			return nil, err
		}
		c.cert, c.unsaved = x, data
		if err := c.save(); err != nil {
			log.Printf("the certificate is not stored yet, so a restart would change it: %v", err)
		}
	} else if c.unsaved != nil {
		c.save()
	}
	return c.cert, nil
}

// save stores a new certificate. On a full disk that fails: the interface must
// open all the same, as it is needed to repair the router, so the next
// connection tries again.
func (c *Certificates) save() error {
	tmp := c.file() + ".new"
	err := os.WriteFile(tmp, c.unsaved, 0o600)
	if err == nil {
		err = os.Rename(tmp, c.file())
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	c.unsaved = nil
	return nil
}

func (c *Certificates) file() string { return filepath.Join(c.Dir, "web.pem") }

func issue(ip net.IP) (*tls.Certificate, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, nil, err
	}
	name, err := os.Hostname()
	if err != nil {
		return nil, nil, err
	}
	now := time.Now()
	t := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: name, Organization: []string{"thermopylae-os"}},
		NotBefore:    now.Add(-24 * time.Hour), NotAfter: now.Add(lifetime),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames: []string{name}, IPAddresses: []net.IP{ip},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, t, t, key.Public(), key)
	if err != nil {
		return nil, nil, err
	}
	raw, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	p := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw})...)
	x, err := tls.X509KeyPair(p, p)
	return &x, p, err
}
